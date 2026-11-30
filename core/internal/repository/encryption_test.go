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

func TestInitialize(t *testing.T) {
	fs := afero.NewMemMapFs()

	err := Initialize(Options{
		FS:       fs,
		Password: "testpassword",
	})
	require.NoError(t, err)

	exists, err := FileExists(fs, ConfigFileName)
	require.NoError(t, err)
	assert.True(t, exists)

	exists, err = FileExists(fs, ConfigTempFileName)
	require.NoError(t, err)
	assert.False(t, exists, "temporary config file should be renamed")
}

func TestInitializeOverwritesStaleTempConfig(t *testing.T) {
	fs := afero.NewMemMapFs()
	require.NoError(t, afero.WriteFile(fs, ConfigTempFileName, []byte("truncated garbage that is longer"), 0o600))

	require.NoError(t, Initialize(Options{FS: fs, Password: "testpassword"}))

	conn, err := Open(Options{FS: fs, Password: "testpassword"})
	require.NoError(t, err)
	conn.Close()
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

func TestInitializeKeepsExistingConfig(t *testing.T) {
	fs := afero.NewMemMapFs()
	require.NoError(t, Initialize(Options{FS: fs, Password: "testpassword"}))
	before, err := afero.ReadFile(fs, ConfigFileName)
	require.NoError(t, err)

	require.NoError(t, Initialize(Options{FS: fs, Password: "otherpassword"}))
	after, err := afero.ReadFile(fs, ConfigFileName)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

// renameErrorFs fails every Rename.
type renameErrorFs struct {
	afero.Fs
}

func (renameErrorFs) Rename(string, string) error {
	return assert.AnError
}

func TestInitializeRenameFailureLeavesNoConfig(t *testing.T) {
	fs := renameErrorFs{afero.NewMemMapFs()}

	err := Initialize(Options{FS: fs, Password: "testpassword"})
	require.ErrorIs(t, err, assert.AnError)

	exists, err := FileExists(fs, ConfigFileName)
	require.NoError(t, err)
	assert.False(t, exists, "a failed write must not leave a config file behind")
}
