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
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cloud.google.com/go/storage"
	"github.com/fsouza/fake-gcs-server/fakestorage"
	"github.com/googleapis/gax-go/v2"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"

	"github.com/cloudnative-pg/klio/core/internal/kopia"
	"github.com/cloudnative-pg/klio/core/pkg/config"
)

const (
	gcsTestBucket = "klio"

	// gcsEmulatorHostEnv is the variable the Google client reads to reach
	// an emulator instead of the service.
	gcsEmulatorHostEnv = "STORAGE_EMULATOR_HOST"
)

// newGCSEmulator starts a GCS emulator with one bucket, listening on a local
// port, and points the Google client to it.
func newGCSEmulator(t *testing.T) *fakestorage.Server {
	t.Helper()

	server, err := fakestorage.NewServerWithOptions(fakestorage.Options{
		Scheme:     "http",
		Host:       "127.0.0.1",
		PublicHost: "127.0.0.1",
	})
	require.NoError(t, err)
	t.Cleanup(server.Stop)

	server.CreateBucketWithOpts(fakestorage.CreateBucketOpts{Name: gcsTestBucket})
	t.Setenv(gcsEmulatorHostEnv, server.URL())

	return server
}

// gcsObjectNames lists the names of the objects stored in the test bucket.
func gcsObjectNames(t *testing.T, client *storage.Client) []string {
	t.Helper()

	var names []string

	objects := client.Bucket(gcsTestBucket).Objects(context.Background(), nil)
	for {
		attrs, err := objects.Next()
		if errors.Is(err, iterator.Done) {
			return names
		}
		require.NoError(t, err)

		names = append(names, attrs.Name)
	}
}

func TestNewBackendSelectsGCS(t *testing.T) {
	cfg := &config.Tier2Config{
		// A configured but disabled S3 section does not win over GCS
		S3:  config.S3Configuration{BucketName: "s3-bucket"},
		GCS: config.GCSConfiguration{Enabled: true, BucketName: gcsTestBucket, Prefix: "prefix"},
	}

	backend, err := NewBackend(cfg)
	require.NoError(t, err)

	gcs, ok := backend.(*gcsBackend)
	require.True(t, ok, "NewBackend() = %T, want *gcsBackend", backend)
	require.Equal(t, cfg.GCS, gcs.cfg)
	require.Nil(t, gcs.key)
}

func TestNewBackendRejectsMultipleBackends(t *testing.T) {
	cfg := &config.Tier2Config{
		S3:  config.S3Configuration{Enabled: true, BucketName: "s3-bucket"},
		GCS: config.GCSConfiguration{Enabled: true, BucketName: gcsTestBucket},
	}

	backend, err := NewBackend(cfg)
	require.ErrorIs(t, err, config.ErrMultipleTier2Backends)
	require.Nil(t, backend)
}

func TestGCSBackendReadsTheKeyFileOnce(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "key.json")
	require.NoError(t, os.WriteFile(keyFile, []byte("the first key"), 0o600))

	backend, err := NewBackend(&config.Tier2Config{
		GCS: config.GCSConfiguration{Enabled: true, BucketName: gcsTestBucket, KeyFile: keyFile},
	})
	require.NoError(t, err)

	gcs, ok := backend.(*gcsBackend)
	require.True(t, ok, "NewBackend() = %T, want *gcsBackend", backend)
	require.Equal(t, "the first key", string(gcs.key))

	// The key is the one that was there when the server started
	require.NoError(t, os.WriteFile(keyFile, []byte("the second key"), 0o600))
	require.Equal(t, "the first key", string(gcs.key))
}

func TestGCSBackendFailsOnAMissingKeyFile(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "missing.json")

	backend, err := NewBackend(&config.Tier2Config{
		GCS: config.GCSConfiguration{Enabled: true, BucketName: gcsTestBucket, KeyFile: keyFile},
	})
	require.ErrorIs(t, err, os.ErrNotExist)
	require.ErrorContains(t, err, keyFile)
	require.Nil(t, backend)
}

func TestGCSBackendKopiaOpts(t *testing.T) {
	common := kopia.CommonRepoOpts{
		KopiaBinary:        "/usr/bin/kopia",
		EncryptionPassword: "encryption-password",
		PersistCredentials: true,
		CacheDirectory:     "/cache",
		ReadOnly:           true,
	}

	backend := &gcsBackend{
		cfg: config.GCSConfiguration{
			Enabled:    true,
			BucketName: gcsTestBucket,
			Prefix:     "test-prefix",
			KeyFile:    "/keys/key.json",
		},
	}

	want := kopia.GCSRepoOpts{
		CommonRepoOpts: common,
		BucketName:     gcsTestBucket,
		Prefix:         "test-prefix",
		KeyFile:        "/keys/key.json",
	}

	require.Equal(t, want, backend.kopiaOpts(common))
}

func TestGCSBackendDirectoryLayout(t *testing.T) {
	tests := []struct {
		name       string
		prefix     string
		connect    func(context.Context, Backend) (afero.Fs, error)
		wantObject string
	}{
		{"Base with prefix", "test-prefix", ConnectBase, "test-prefix/base/a/b"},
		{"WAL with prefix", "test-prefix", ConnectWAL, "test-prefix/wals/a/b"},
		{"Base without prefix", "", ConnectBase, "base/a/b"},
		{"WAL without prefix", "", ConnectWAL, "wals/a/b"},
		{"WAL with a nested prefix", "one/two/", ConnectWAL, "one/two/wals/a/b"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newGCSEmulator(t)
			backend := &gcsBackend{cfg: config.GCSConfiguration{
				Enabled:    true,
				BucketName: gcsTestBucket,
				Prefix:     tt.prefix,
			}}

			fs, err := tt.connect(context.Background(), backend)
			require.NoError(t, err)

			require.NoError(t, afero.WriteFile(fs, "a/b", []byte("content"), 0o600))
			require.Equal(t, []string{tt.wantObject}, gcsObjectNames(t, server.Client()))

			got, err := afero.ReadFile(fs, "a/b")
			require.NoError(t, err)
			require.Equal(t, "content", string(got))

			entries, err := afero.ReadDir(fs, ".")
			require.NoError(t, err)
			require.Len(t, entries, 1)
			require.Equal(t, "a", entries[0].Name())
			require.True(t, entries[0].IsDir())
		})
	}
}

// The filesystem is used by the services for as long as the server runs,
// well after the call that created it returned.
func TestGCSBackendFilesystemOutlivesTheConnectContext(t *testing.T) {
	newGCSEmulator(t)
	backend := &gcsBackend{cfg: config.GCSConfiguration{Enabled: true, BucketName: gcsTestBucket}}

	ctx, cancel := context.WithCancel(context.Background())
	fs, err := ConnectWAL(ctx, backend)
	require.NoError(t, err)
	cancel()

	require.NoError(t, afero.WriteFile(fs, "file", []byte("content"), 0o600))
	exists, err := afero.Exists(fs, "file")
	require.NoError(t, err)
	require.True(t, exists)
}

func TestGCSBackendReportsAMissingBucket(t *testing.T) {
	newGCSEmulator(t)
	backend := &gcsBackend{cfg: config.GCSConfiguration{Enabled: true, BucketName: "missing-bucket"}}

	fs, err := ConnectWAL(context.Background(), backend)
	require.NoError(t, err)

	// A missing bucket is not an empty repository directory
	_, err = afero.ReadDir(fs, ".")
	require.Error(t, err)
	require.NotErrorIs(t, err, os.ErrNotExist)
}

// newUnavailableGCSBackend returns a backend whose service answers every
// request with an error, and the count of the requests it receives. The
// attempts at a request do not wait between them.
func newUnavailableGCSBackend(t *testing.T) (*gcsBackend, *atomic.Int32) {
	t.Helper()

	requests := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, "the service is unavailable", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)

	return &gcsBackend{
		cfg: config.GCSConfiguration{Enabled: true, BucketName: gcsTestBucket},
		clientOptions: []option.ClientOption{
			option.WithEndpoint(server.URL + "/storage/v1/"),
			option.WithoutAuthentication(),
		},
		retryOptions: []storage.RetryOption{
			storage.WithBackoff(gax.Backoff{Initial: time.Millisecond, Max: time.Millisecond}),
		},
	}, requests
}

// An outage of the service must fail the operations, which are tried again
// later, instead of hanging them for as long as it lasts.
func TestGCSBackendGivesUpOnAnUnavailableService(t *testing.T) {
	backend, requests := newUnavailableGCSBackend(t)

	fs, err := ConnectWAL(context.Background(), backend)
	require.NoError(t, err)

	_, err = fs.Stat("file")
	require.Error(t, err)
	require.NotErrorIs(t, err, os.ErrNotExist)
	require.Equal(t, int32(gcsMaxAttempts), requests.Load())
}

// writeGCSFile returns an operation that creates a file with the passed flags.
func writeGCSFile(flag int) func(afero.Fs) error {
	return func(fs afero.Fs) error {
		file, err := fs.OpenFile("file", flag, 0o600)
		if err != nil {
			return err
		}

		if _, err := file.WriteString("content"); err != nil {
			_ = file.Close()

			return err
		}

		return file.Close()
	}
}

// The Google client repeats a failed request only when repeating it is safe:
// a download always; an upload or a copy only when it carries a precondition,
// as os.O_EXCL does; a delete only when it names the generation of the object.
// Replacing a file, renaming it and removing it are therefore tried once, and
// their failure is left to the caller: for the relay of the WAL files, the
// redelivery of the task by the queue.
//
// This test records that policy. When it changes, review who relies on it.
func TestGCSBackendRetriesOnlyWhatIsSafeToRepeat(t *testing.T) {
	tests := []struct {
		name     string
		run      func(afero.Fs) error
		attempts int32
	}{
		{
			name: "reading a file",
			run: func(fs afero.Fs) error {
				_, err := fs.Stat("file")

				return err
			},
			attempts: gcsMaxAttempts,
		},
		{
			name:     "creating a file that must not exist",
			run:      writeGCSFile(os.O_CREATE | os.O_WRONLY | os.O_EXCL),
			attempts: gcsMaxAttempts,
		},
		{
			name:     "replacing a file",
			run:      writeGCSFile(os.O_CREATE | os.O_WRONLY | os.O_TRUNC),
			attempts: 1,
		},
		{
			name:     "removing a file",
			run:      func(fs afero.Fs) error { return fs.Remove("file") },
			attempts: 1,
		},
		{
			name:     "renaming a file",
			run:      func(fs afero.Fs) error { return fs.Rename("file", "other") },
			attempts: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			backend, requests := newUnavailableGCSBackend(t)

			fs, err := ConnectWAL(context.Background(), backend)
			require.NoError(t, err)

			err = tt.run(fs)
			require.Error(t, err)
			require.NotErrorIs(t, err, os.ErrNotExist)
			require.Equal(t, tt.attempts, requests.Load())
		})
	}
}

// gcsRecorder is a GCS emulator recording the credentials it receives.
type gcsRecorder struct {
	handler http.Handler

	mu             sync.Mutex
	authorizations []string
}

func (r *gcsRecorder) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	r.mu.Lock()
	r.authorizations = append(r.authorizations, request.Header.Get("Authorization"))
	r.mu.Unlock()

	r.handler.ServeHTTP(w, request)
}

// requireAuthorizations checks that every request carried the passed token.
func (r *gcsRecorder) requireAuthorizations(t *testing.T, token string) {
	t.Helper()

	r.mu.Lock()
	defer r.mu.Unlock()

	require.NotEmpty(t, r.authorizations)
	for _, authorization := range r.authorizations {
		require.Equal(t, "Bearer "+token, authorization)
	}
}

// newGCSRecorder starts a GCS emulator, with one bucket, recording the
// credentials of its requests. It returns the client options to reach it.
func newGCSRecorder(t *testing.T) (*gcsRecorder, []option.ClientOption) {
	t.Helper()

	emulator, err := fakestorage.NewServerWithOptions(fakestorage.Options{
		NoListener: true,
		PublicHost: "127.0.0.1",
	})
	require.NoError(t, err)
	t.Cleanup(emulator.Stop)
	emulator.CreateBucketWithOpts(fakestorage.CreateBucketOpts{Name: gcsTestBucket})

	recorder := &gcsRecorder{handler: emulator.HTTPHandler()}
	server := httptest.NewServer(recorder)
	t.Cleanup(server.Close)

	return recorder, []option.ClientOption{option.WithEndpoint(server.URL + "/storage/v1/")}
}

// writeGCSKeyFile writes a service account key file whose tokens are issued
// by a local server, which hands out the passed token.
func writeGCSKeyFile(t *testing.T, token string) string {
	t.Helper()

	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": token,
			"token_type":   "Bearer",
			"expires_in":   3600,
		})
	}))
	t.Cleanup(tokenServer.Close)

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	encodedKey, err := x509.MarshalPKCS8PrivateKey(privateKey)
	require.NoError(t, err)

	key, err := json.Marshal(map[string]string{
		"type":           "service_account",
		"project_id":     "klio-test",
		"private_key_id": "klio-test-key",
		"private_key":    string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encodedKey})),
		"client_email":   "klio@klio-test.iam.gserviceaccount.com",
		"client_id":      "1",
		"token_uri":      tokenServer.URL,
	})
	require.NoError(t, err)

	keyFile := filepath.Join(t.TempDir(), "key.json")
	require.NoError(t, os.WriteFile(keyFile, key, 0o600))

	return keyFile
}

func TestGCSBackendCredentials(t *testing.T) {
	t.Run("from the key file", func(t *testing.T) {
		recorder, clientOptions := newGCSRecorder(t)

		// The default credentials must not be used when a key file is given
		t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", writeGCSKeyFile(t, "default-token"))

		backend, err := newGCSBackend(config.GCSConfiguration{
			Enabled:    true,
			BucketName: gcsTestBucket,
			KeyFile:    writeGCSKeyFile(t, "key-file-token"),
		})
		require.NoError(t, err)
		backend.clientOptions = clientOptions

		fs, err := ConnectWAL(context.Background(), backend)
		require.NoError(t, err)
		require.NoError(t, afero.WriteFile(fs, "file", []byte("content"), 0o600))

		recorder.requireAuthorizations(t, "key-file-token")
	})

	t.Run("from the default credentials without a key file", func(t *testing.T) {
		recorder, clientOptions := newGCSRecorder(t)

		// The identity attached to the pod is one of the default
		// credentials, as is the file named by this variable
		t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", writeGCSKeyFile(t, "default-token"))

		backend, err := newGCSBackend(config.GCSConfiguration{Enabled: true, BucketName: gcsTestBucket})
		require.NoError(t, err)
		backend.clientOptions = clientOptions

		fs, err := ConnectWAL(context.Background(), backend)
		require.NoError(t, err)
		require.NoError(t, afero.WriteFile(fs, "file", []byte("content"), 0o600))

		recorder.requireAuthorizations(t, "default-token")
	})

	t.Run("an invalid key file is refused", func(t *testing.T) {
		_, clientOptions := newGCSRecorder(t)

		keyFile := filepath.Join(t.TempDir(), "key.json")
		require.NoError(t, os.WriteFile(keyFile, []byte("this is not a key"), 0o600))

		backend, err := newGCSBackend(config.GCSConfiguration{
			Enabled:    true,
			BucketName: gcsTestBucket,
			KeyFile:    keyFile,
		})
		require.NoError(t, err)
		backend.clientOptions = clientOptions

		_, err = ConnectWAL(context.Background(), backend)
		require.Error(t, err)
	})
}
