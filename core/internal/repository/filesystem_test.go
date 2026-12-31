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

package repository

import (
	"context"
	"testing"

	"github.com/fsouza/fake-gcs-server/fakestorage"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"

	"github.com/cloudnative-pg/klio/core/internal/tier2/gcsfs"
)

// testFilesystem is a kind of filesystem that can hold a WAL repository.
type testFilesystem struct {
	name string

	// create returns a new, empty filesystem.
	create func(t *testing.T) afero.Fs
}

// testFilesystems returns the kinds of filesystem the WAL repository is
// tested on: a local one, as in tier 1, and the object stores of tier 2 that
// can be emulated in memory.
func testFilesystems() []testFilesystem {
	return []testFilesystem{
		{name: "local", create: newLocalTestFs},
		{name: "gcs", create: newGCSTestFs},
	}
}

// newLocalTestFs creates a filesystem working in memory, behaving as a local
// one.
func newLocalTestFs(*testing.T) afero.Fs {
	return afero.NewMemMapFs()
}

// newGCSTestFs creates the filesystem of a WAL repository stored in the bucket
// of a GCS emulator, which works in memory.
func newGCSTestFs(t *testing.T) afero.Fs {
	t.Helper()

	const bucket = "klio"

	server, err := fakestorage.NewServerWithOptions(fakestorage.Options{NoListener: true})
	require.NoError(t, err)
	t.Cleanup(server.Stop)

	server.CreateBucketWithOpts(fakestorage.CreateBucketOpts{Name: bucket})

	return afero.NewBasePathFs(
		gcsfs.New(context.Background(), server.Client().Bucket(bucket)),
		"prefix/wals",
	)
}
