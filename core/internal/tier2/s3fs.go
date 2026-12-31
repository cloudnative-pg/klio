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
	"fmt"
	"os"
	"path"
	"regexp"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	aferoS3 "github.com/fclairamb/afero-s3"
)

const (
	// uploadPartSize is the size of the parts of a multipart upload. A file
	// smaller than this is sent with a single PutObject.
	uploadPartSize = 8 * 1024 * 1024

	// uploadConcurrency is the number of parts of a file sent in parallel.
	// Each one holds a buffer of uploadPartSize bytes, plus one being filled.
	uploadConcurrency = 4
)

// walDirectoryRegex matches the name of a directory holding WAL files. No file
// in the WAL repository has such a name.
var walDirectoryRegex = regexp.MustCompile(`^[0-9A-F]{16}$`)

// s3Fs adapts afero-s3 to the needs of the tier 2: it doesn't create objects
// to represent directories and it deletes a file with a single request.
type s3Fs struct {
	*aferoS3.Fs

	bucket string
	client *s3.Client
}

// newS3Fs creates an FS abstraction over a bucket.
func newS3Fs(bucket string, client *s3.Client) *s3Fs {
	fs := aferoS3.NewFsFromClient(bucket, client)
	fs.UploadPartSize = uploadPartSize
	fs.UploadConcurrency = uploadConcurrency

	return &s3Fs{
		Fs:     fs,
		bucket: bucket,
		client: client,
	}
}

// Mkdir implements afero.Fs. It does nothing, see MkdirAll.
func (*s3Fs) Mkdir(string, os.FileMode) error {
	return nil
}

// MkdirAll implements afero.Fs. It does nothing: S3 derives the directories
// from the object keys, and creating one would cost a request for each WAL.
// Unlike on a filesystem, a directory doesn't exist until it holds a file.
func (*s3Fs) MkdirAll(string, os.FileMode) error {
	return nil
}

// Remove implements afero.Fs. Removing a missing file is not an error, as S3
// deletions are idempotent.
//
// Older versions created an empty object, whose key ends with a slash, for
// each WAL directory. Removing a WAL directory deletes that object.
func (f *s3Fs) Remove(name string) error {
	key := path.Clean(name)
	if walDirectoryRegex.MatchString(path.Base(key)) {
		key += "/"
	}

	if _, err := f.client.DeleteObject(context.Background(), &s3.DeleteObjectInput{
		Bucket: aws.String(f.bucket),
		Key:    aws.String(key),
	}); err != nil {
		return fmt.Errorf("while deleting S3 object %q: %w", key, err)
	}

	return nil
}
