/*
Copyright © contributors to CloudNativePG, established as
CloudNativePG a Series of LF Projects, LLC.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.

SPDX-License-Identifier: Apache-2.0
*/

package tier2

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"

	"github.com/cloudnative-pg/klio/core/pkg/config"
)

const testWAL = "cluster/0000000100000001/000000010000000100000007"

// fakeS3 is a minimal S3 server recording the requests it receives.
type fakeS3 struct {
	mu       sync.Mutex
	requests []string
	objects  map[string][]byte
	parts    map[int][]byte

	// failUploads makes every upload fail.
	failUploads bool

	// parallelParts, when set, holds each part until this number of parts
	// has been received, then completes them in reverse order.
	parallelParts int
	allReceived   chan struct{}
}

func newFakeS3(t *testing.T, fake *fakeS3) afero.Fs {
	t.Helper()

	fake.objects = map[string][]byte{}
	fake.parts = map[int][]byte{}
	fake.allReceived = make(chan struct{})

	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	backend := &s3Backend{cfg: config.S3Configuration{
		BucketName:      "bucket",
		Prefix:          "prefix",
		Endpoint:        server.URL,
		Region:          "us-east-1",
		AccessKeyID:     "test",
		SecretAccessKey: "test",
	}}
	fs, err := backend.Connect(t.Context(), walDirectory)
	require.NoError(t, err)

	return fs
}

//nolint:cyclop // Test helper dispatching every S3 operation
func (s *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	query := r.URL.Query()
	operation := r.Method
	switch {
	case query.Has("uploads"):
		operation = "CREATE"
	case query.Has("partNumber"):
		operation = "PART"
	case query.Has("uploadId") && r.Method == http.MethodPost:
		operation = "COMPLETE"
	case query.Has("uploadId"):
		operation = "ABORT"
	}

	s.mu.Lock()
	s.requests = append(s.requests, operation+" "+r.URL.Path)
	s.mu.Unlock()

	if s.failUploads && operation != "ABORT" {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	switch operation {
	case http.MethodPut:
		s.mu.Lock()
		s.objects[r.URL.Path] = body
		s.mu.Unlock()
	case "CREATE":
		_, _ = fmt.Fprint(w, "<InitiateMultipartUploadResult><UploadId>id</UploadId></InitiateMultipartUploadResult>")
	case "PART":
		s.receivePart(w, query.Get("partNumber"), body)
	case "COMPLETE":
		s.completeUpload(w, r.URL.Path, body)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *fakeS3) receivePart(w http.ResponseWriter, partNumber string, body []byte) {
	number, err := strconv.Atoi(partNumber)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	s.parts[number] = body
	if len(s.parts) == s.parallelParts {
		close(s.allReceived)
	}
	s.mu.Unlock()

	if s.parallelParts > 0 {
		select {
		case <-s.allReceived:
		case <-time.After(10 * time.Second):
			w.WriteHeader(http.StatusForbidden)
			return
		}
		time.Sleep(time.Duration(s.parallelParts-number) * 20 * time.Millisecond)
	}

	w.Header().Set("ETag", strconv.Itoa(number))
}

func (s *fakeS3) completeUpload(w http.ResponseWriter, key string, body []byte) {
	var request struct {
		Parts []struct {
			PartNumber int `xml:"PartNumber"`
		} `xml:"Part"`
	}
	if err := xml.Unmarshal(body, &request); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var object []byte
	for _, part := range request.Parts {
		object = append(object, s.parts[part.PartNumber]...)
	}
	s.objects[key] = object

	_, _ = fmt.Fprint(w, "<CompleteMultipartUploadResult></CompleteMultipartUploadResult>")
}

func randomBytes(size int) []byte {
	data := make([]byte, size)
	source := rand.NewChaCha8([32]byte{})
	_, _ = source.Read(data)

	return data
}

func writeFile(fs afero.Fs, name string, data []byte) error {
	file, err := fs.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}

	_, writeErr := io.Copy(file, bytes.NewReader(data))
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}

	return closeErr
}

func TestS3FsMkdirSendsNoRequest(t *testing.T) {
	fake := &fakeS3{}
	fs := newFakeS3(t, fake)

	require.NoError(t, fs.MkdirAll("cluster/0000000100000001", 0o750))
	require.NoError(t, fs.Mkdir("cluster", 0o750))
	require.Empty(t, fake.requests)
}

func TestS3FsRemove(t *testing.T) {
	const base = "/bucket/prefix/wals/"

	tests := map[string]string{
		testWAL:                    base + testWAL,
		testWAL + ".partial":       base + testWAL + ".partial",
		"cluster/00000002.history": base + "cluster/00000002.history",
		"cluster/0000000100000001": base + "cluster/0000000100000001/",
	}
	for name, key := range tests {
		t.Run(name, func(t *testing.T) {
			fake := &fakeS3{}
			fs := newFakeS3(t, fake)

			require.NoError(t, fs.Remove(name))
			require.Equal(t, []string{"DELETE " + key}, fake.requests)
		})
	}
}

func TestS3FsSmallFileUsesSinglePut(t *testing.T) {
	fake := &fakeS3{}
	fs := newFakeS3(t, fake)
	data := randomBytes(uploadPartSize - 1)

	require.NoError(t, writeFile(fs, testWAL, data))

	key := "/bucket/prefix/wals/" + testWAL
	require.Equal(t, []string{"PUT " + key}, fake.requests)
	require.True(t, bytes.Equal(data, fake.objects[key]), "stored object differs")
}

func TestS3FsLargeFileUploadsPartsInParallel(t *testing.T) {
	fake := &fakeS3{parallelParts: uploadConcurrency}
	fs := newFakeS3(t, fake)
	data := randomBytes(uploadConcurrency*uploadPartSize - 1)

	require.NoError(t, writeFile(fs, testWAL, data))

	key := "/bucket/prefix/wals/" + testWAL
	require.Len(t, fake.parts, uploadConcurrency)
	require.True(t, bytes.Equal(data, fake.objects[key]), "stored object differs")
}

func TestS3FsUploadErrorIsReported(t *testing.T) {
	for name, size := range map[string]int{
		"on close": 1024,
		"on write": 10 * uploadPartSize,
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeS3{failUploads: true}
			fs := newFakeS3(t, fake)

			err := writeFile(fs, testWAL, randomBytes(size))
			require.ErrorContains(t, err, "403")
			require.Empty(t, fake.objects)
		})
	}
}

func TestS3FsRejectsUnsupportedFlags(t *testing.T) {
	fs := newFakeS3(t, &fakeS3{})

	for _, flag := range []int{os.O_RDWR, os.O_WRONLY | os.O_APPEND} {
		_, err := fs.OpenFile(testWAL, flag, 0o600)
		require.Error(t, err)
	}
}
