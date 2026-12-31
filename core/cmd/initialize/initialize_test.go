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

package initialize

import (
	"context"
	"os"
	"testing"

	"cloud.google.com/go/storage"
	"github.com/fsouza/fake-gcs-server/fakestorage"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudnative-pg/klio/core/internal/repository"
	"github.com/cloudnative-pg/klio/core/internal/tier2/gcsfs"
)

const (
	gcsTestBucket = "klio"

	// The directories of the two repositories of tier 2 in the bucket.
	gcsTestWALDirectory  = "prefix/wals"
	gcsTestBaseDirectory = "prefix/base"

	// kopiaRepositoryFile stands for the objects Kopia stores when it
	// creates its repository.
	kopiaRepositoryFile = "kopia.repository"
)

// newGCSTestBucket returns the bucket of a GCS emulator, which works in
// memory.
func newGCSTestBucket(t *testing.T) *storage.BucketHandle {
	t.Helper()

	server, err := fakestorage.NewServerWithOptions(fakestorage.Options{NoListener: true})
	require.NoError(t, err)
	t.Cleanup(server.Stop)

	server.CreateBucketWithOpts(fakestorage.CreateBucketOpts{Name: gcsTestBucket})

	return server.Client().Bucket(gcsTestBucket)
}

// gcsTestOptions are the options to initialize the repositories of tier 2 in
// a bucket, counting the calls to Kopia instead of running it.
type gcsTestOptions struct {
	Options

	initialized int
	verified    int
}

func newGCSTestOptions(bucket *storage.BucketHandle, password string) *gcsTestOptions {
	fs := gcsfs.New(context.Background(), bucket)

	result := &gcsTestOptions{}
	result.Options = Options{
		WalFS:                 afero.NewBasePathFs(fs, gcsTestWALDirectory),
		WalEncryptionPassword: password,
		Kopia: &KopiaOptions{
			FS:                 afero.NewBasePathFs(fs, gcsTestBaseDirectory),
			EncryptionPassword: password,
			InitializeRepo: func(context.Context) error {
				result.initialized++

				return afero.WriteFile(result.Kopia.FS, kopiaRepositoryFile, []byte("kopia"), 0o600)
			},
			VerifyRepo: func(context.Context) error {
				result.verified++

				return nil
			},
		},
	}

	return result
}

func TestCanInitRepoDirectoryOnGCS(t *testing.T) {
	bucket := newGCSTestBucket(t)
	ctx := context.Background()
	fs := gcsfs.New(ctx, bucket)
	walFS := afero.NewBasePathFs(fs, gcsTestWALDirectory)

	v, err := canInitRepoDirectory(walFS)
	require.NoError(t, err)
	assert.True(t, v, "should be able to init a prefix that was never written")

	// Some tools store an empty object to make a directory visible
	writer := bucket.Object(gcsTestWALDirectory + "/").NewWriter(ctx)
	require.NoError(t, writer.Close())

	v, err = canInitRepoDirectory(walFS)
	require.NoError(t, err)
	assert.True(t, v, "should be able to init a prefix holding only its own empty object")

	// The other repository of tier 2 lives in the same bucket
	require.NoError(t, afero.WriteFile(fs, gcsTestBaseDirectory+"/"+kopiaRepositoryFile, []byte("kopia"), 0o600))

	v, err = canInitRepoDirectory(walFS)
	require.NoError(t, err)
	assert.True(t, v, "should be able to init next to another repository")

	require.NoError(t, afero.WriteFile(walFS, "cluster/00000002.history", []byte("history"), 0o600))

	v, err = canInitRepoDirectory(walFS)
	require.NoError(t, err)
	assert.False(t, v, "should not be able to init a prefix holding files")
}

// A bucket that cannot be read must stop the server, not look like a place
// where new repositories can be created.
func TestCanInitRepoDirectoryOnMissingGCSBucket(t *testing.T) {
	server, err := fakestorage.NewServerWithOptions(fakestorage.Options{NoListener: true})
	require.NoError(t, err)
	t.Cleanup(server.Stop)

	fs := gcsfs.New(context.Background(), server.Client().Bucket("missing-bucket"))

	v, err := canInitRepoDirectory(afero.NewBasePathFs(fs, gcsTestWALDirectory))
	require.Error(t, err)
	require.NotErrorIs(t, err, os.ErrNotExist)
	assert.False(t, v)
}

func TestRunOnGCS(t *testing.T) {
	bucket := newGCSTestBucket(t)
	ctx := context.Background()

	// The first run creates both repositories
	opts := newGCSTestOptions(bucket, "the-password")
	require.NoError(t, Run(ctx, opts.Options))
	assert.Equal(t, 1, opts.initialized)
	assert.Zero(t, opts.verified)

	config, err := afero.ReadFile(opts.WalFS, "repository.config")
	require.NoError(t, err)
	require.NotEmpty(t, config)

	conn, err := repository.Open(repository.Options{FS: opts.WalFS, Password: "the-password"})
	require.NoError(t, err)
	conn.Close()

	// The second run verifies them and changes nothing
	opts = newGCSTestOptions(bucket, "the-password")
	require.NoError(t, Run(ctx, opts.Options))
	assert.Zero(t, opts.initialized)
	assert.Equal(t, 1, opts.verified)

	unchanged, err := afero.ReadFile(opts.WalFS, "repository.config")
	require.NoError(t, err)
	assert.Equal(t, config, unchanged)

	// A wrong encryption key is refused before anything is created
	opts = newGCSTestOptions(bucket, "another-password")
	err = Run(ctx, opts.Options)
	require.ErrorIs(t, err, repository.ErrInvalidPassword)
	assert.Zero(t, opts.initialized)
	assert.Zero(t, opts.verified)
}
