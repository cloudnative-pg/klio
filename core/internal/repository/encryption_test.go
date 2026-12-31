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
	"errors"
	"os"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInitialize(t *testing.T) {
	for _, filesystem := range testFilesystems() {
		t.Run(filesystem.name, func(t *testing.T) {
			fs := filesystem.create(t)

			err := Initialize(Options{
				FS:       fs,
				Password: "testpassword",
			})
			require.NoError(t, err)

			exists, err := FileExists(fs, repositoryConfigFileName)
			require.NoError(t, err)
			assert.True(t, exists)
		})
	}
}

// closeFailingFs fails to close the files it opens for writing, as an object
// store does when the upload of a file fails.
type closeFailingFs struct {
	afero.Fs
}

type closeFailingFile struct {
	afero.File
}

var errTestUploadFailed = errors.New("upload failed")

//nolint:ireturn // the interface is the one of afero.Fs.
func (fs closeFailingFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	file, err := fs.Fs.OpenFile(name, flag, perm)
	if err != nil || flag&os.O_WRONLY == 0 {
		return file, err
	}

	return closeFailingFile{File: file}, nil
}

func (f closeFailingFile) Close() error {
	_ = f.File.Close()

	return errTestUploadFailed
}

// TestInitializeReportsFailedUpload verifies that Initialize fails when the
// configuration file cannot be stored: on object storage this is known only
// when the file is closed.
func TestInitializeReportsFailedUpload(t *testing.T) {
	err := Initialize(Options{
		FS:       closeFailingFs{Fs: afero.NewMemMapFs()},
		Password: "testpassword",
	})
	require.ErrorIs(t, err, errTestUploadFailed)
	require.ErrorContains(t, err, repositoryConfigFileName)
}

func TestPasswordRecovery(t *testing.T) {
	cfg, err := createNewRepositoryConfiguration("testpassword")
	require.NoError(t, err)
	assert.NotNil(t, cfg)

	masterKey, err := cfg.RecoverMasterKey("testpassword")
	require.NoError(t, err)
	assert.NotNil(t, masterKey)
	assert.Len(t, masterKey, masterKeyLen)

	wrongPwd, err := cfg.RecoverMasterKey("wrongpassword")
	require.ErrorIs(t, err, ErrInvalidPassword)
	assert.Nil(t, wrongPwd)
}

func BenchmarkCreateRepo(b *testing.B) {
	for b.Loop() {
		_, err := createNewRepositoryConfiguration("random-pwd")
		require.NoError(b, err)
	}
}

func BenchmarkCreateMasterKey(b *testing.B) {
	for b.Loop() {
		_, err := createNewMasterKey("random-pwd")
		require.NoError(b, err)
	}
}
