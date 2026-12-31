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
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpen(t *testing.T) {
	for _, filesystem := range testFilesystems() {
		t.Run(filesystem.name, func(t *testing.T) {
			t.Run("should fail on non-existent repository", func(t *testing.T) {
				opts := Options{
					FS:       filesystem.create(t),
					Password: "test-password",
				}

				conn, err := Open(opts)
				assert.Nil(t, conn)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "while opening configuration file")
			})

			t.Run("should open initialized repository", func(t *testing.T) {
				opts := Options{
					FS:       filesystem.create(t),
					Password: "test-password",
				}

				err := Initialize(opts)
				require.NoError(t, err)

				conn, err := Open(opts)
				require.NoError(t, err)
				require.NotNil(t, conn)
				assert.NotNil(t, conn.config)
				assert.NotNil(t, conn.masterKey)
				assert.NotNil(t, conn.fs)

				conn.Close()
			})

			t.Run("should fail with wrong password", func(t *testing.T) {
				opts := Options{
					FS:       filesystem.create(t),
					Password: "correct-password",
				}

				err := Initialize(opts)
				require.NoError(t, err)

				// Try to open with wrong password
				wrongOpts := Options{
					FS:       opts.FS,
					Password: "wrong-password",
				}

				conn, err := Open(wrongOpts)
				assert.Nil(t, conn)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "while recovering the master key")
			})

			t.Run("should open with empty password", func(t *testing.T) {
				opts := Options{
					FS:       filesystem.create(t),
					Password: "", // Empty password
				}

				err := Initialize(opts)
				require.NoError(t, err)

				conn, err := Open(opts)
				require.NoError(t, err)
				require.NotNil(t, conn)
				assert.NotNil(t, conn.config)
				assert.NotNil(t, conn.masterKey)
				assert.NotNil(t, conn.fs)

				conn.Close()
			})

			t.Run("should fail if config file is corrupted", func(t *testing.T) {
				opts := Options{
					FS:       filesystem.create(t),
					Password: "test-password",
				}

				err := Initialize(opts)
				require.NoError(t, err)

				// Corrupt the config file by overwriting it with invalid data
				err = afero.WriteFile(opts.FS, repositoryConfigFileName, []byte("this is not valid data"), 0o644)
				require.NoError(t, err)

				conn, err := Open(opts)
				assert.Nil(t, conn)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "while decoding JSON from configuration file")
			})
		})
	}
}

func TestFileExists(t *testing.T) {
	for _, filesystem := range testFilesystems() {
		t.Run(filesystem.name, func(t *testing.T) {
			fs := filesystem.create(t)

			t.Run("should return false for non-existent file", func(t *testing.T) {
				exists, err := FileExists(fs, "non-existent-file")
				require.NoError(t, err)
				assert.False(t, exists)
			})

			t.Run("should return true for existing file", func(t *testing.T) {
				// Create a file
				file, err := fs.Create("test-file")
				require.NoError(t, err)
				err = file.Close()
				require.NoError(t, err)

				exists, err := FileExists(fs, "test-file")
				require.NoError(t, err)
				assert.True(t, exists)
			})
		})
	}
}
