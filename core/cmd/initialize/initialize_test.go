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
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudnative-pg/klio/core/internal/repository"
)

const testPassword = "testpassword"

type fakeKopia struct {
	fs          afero.Fs
	initialized int
	verified    int
}

func newTestOptions(t *testing.T) (Options, *fakeKopia) {
	t.Helper()

	memFs := afero.NewMemMapFs()
	fk := &fakeKopia{fs: afero.NewBasePathFs(memFs, "/kopia")}
	opts := Options{
		WalFS:                 afero.NewBasePathFs(memFs, "/wal"),
		WalEncryptionPassword: testPassword,
		Kopia: &KopiaOptions{
			FS:                 fk.fs,
			EncryptionPassword: testPassword,
			InitializeRepo: func(context.Context) error {
				fk.initialized++
				entries, err := afero.ReadDir(fk.fs, ".")
				if err == nil && len(entries) > 0 {
					return assert.AnError
				}

				return afero.WriteFile(fk.fs, "kopia.repository.f", []byte("x"), 0o600)
			},
			VerifyRepo: func(context.Context) error {
				fk.verified++
				return nil
			},
		},
	}

	return opts, fk
}

func writeFiles(t *testing.T, fs afero.Fs, names ...string) {
	t.Helper()
	for _, name := range names {
		require.NoError(t, afero.WriteFile(fs, name, []byte("x"), 0o600))
	}
}

func TestRunFreshDirectories(t *testing.T) {
	opts, fk := newTestOptions(t)

	require.NoError(t, Run(t.Context(), opts))
	assert.Equal(t, 1, fk.initialized)
	assert.Equal(t, 0, fk.verified)

	exists, err := repository.FileExists(opts.WalFS, repository.ConfigFileName)
	require.NoError(t, err)
	assert.True(t, exists)
}

func TestRunExistingRepositories(t *testing.T) {
	opts, fk := newTestOptions(t)
	require.NoError(t, Run(t.Context(), opts))

	require.NoError(t, Run(t.Context(), opts))
	assert.Equal(t, 1, fk.initialized)
	assert.Equal(t, 1, fk.verified)
}

func TestRunInterruptedKopiaInitialization(t *testing.T) {
	opts, fk := newTestOptions(t)
	require.NoError(t, repository.Initialize(repository.Options{FS: opts.WalFS, Password: testPassword}))
	writeFiles(t, fk.fs, ".shards", "kopia.blobcfg.f")

	require.NoError(t, Run(t.Context(), opts))
	assert.Equal(t, 1, fk.initialized)
	assert.Equal(t, 0, fk.verified)

	for _, name := range []string{".shards", "kopia.blobcfg.f"} {
		exists, err := repository.FileExists(fk.fs, name)
		require.NoError(t, err)
		assert.False(t, exists, "leftover %s should be removed", name)
	}
}

func TestRunInterruptedWALInitialization(t *testing.T) {
	opts, _ := newTestOptions(t)
	writeFiles(t, opts.WalFS, repository.ConfigTempFileName)

	require.NoError(t, Run(t.Context(), opts))

	conn, err := repository.Open(repository.Options{FS: opts.WalFS, Password: testPassword})
	require.NoError(t, err)
	conn.Close()
}

func TestRunUnknownKopiaContent(t *testing.T) {
	opts, fk := newTestOptions(t)
	writeFiles(t, fk.fs, ".shards", "user-data.txt")

	err := Run(t.Context(), opts)
	require.ErrorIs(t, err, ErrUnknownRepositoryContent)
	assert.Equal(t, 0, fk.initialized)

	exists, err := repository.FileExists(fk.fs, "user-data.txt")
	require.NoError(t, err)
	assert.True(t, exists, "unknown data must not be removed")

	exists, err = repository.FileExists(opts.WalFS, repository.ConfigFileName)
	require.NoError(t, err)
	assert.False(t, exists, "nothing should be initialized when a directory is unusable")
}

func TestRunUnknownWALContent(t *testing.T) {
	opts, fk := newTestOptions(t)
	writeFiles(t, opts.WalFS, "something")

	err := Run(t.Context(), opts)
	require.ErrorIs(t, err, ErrUnknownRepositoryContent)
	assert.Equal(t, 0, fk.initialized)
}

func TestRunWrongWALPassword(t *testing.T) {
	opts, fk := newTestOptions(t)
	require.NoError(t, repository.Initialize(repository.Options{FS: opts.WalFS, Password: "otherpassword"}))

	err := Run(t.Context(), opts)
	require.ErrorIs(t, err, repository.ErrInvalidPassword)
	assert.Equal(t, 0, fk.initialized, "nothing should be initialized when verification fails")
}

func TestRunKopiaVerificationFailure(t *testing.T) {
	opts, fk := newTestOptions(t)
	writeFiles(t, fk.fs, "kopia.repository.f")
	opts.Kopia.VerifyRepo = func(context.Context) error { return assert.AnError }

	err := Run(t.Context(), opts)
	require.ErrorIs(t, err, assert.AnError)
	assert.Equal(t, 0, fk.initialized)

	exists, err := repository.FileExists(opts.WalFS, repository.ConfigFileName)
	require.NoError(t, err)
	assert.False(t, exists, "the WAL repository should not be created when verification fails")
}

func TestRunKopiaInitializationFailure(t *testing.T) {
	opts, _ := newTestOptions(t)
	opts.Kopia.InitializeRepo = func(context.Context) error { return assert.AnError }

	require.ErrorIs(t, Run(t.Context(), opts), assert.AnError)
}

func TestRunLeftoverRemovalFailure(t *testing.T) {
	opts, fk := newTestOptions(t)
	writeFiles(t, fk.fs, ".shards")
	opts.Kopia.FS = afero.NewReadOnlyFs(fk.fs)

	err := Run(t.Context(), opts)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "while cleaning up the Kopia repository directory")
	assert.Equal(t, 0, fk.initialized, "init must not run on top of leftovers")
}

func TestRunReadOnlyKeepsKopiaLeftovers(t *testing.T) {
	opts, fk := newTestOptions(t)
	opts.ReadOnly = true
	writeFiles(t, fk.fs, "kopia.blobcfg")

	require.ErrorIs(t, Run(t.Context(), opts), ErrReadOnlyInterruptedInitialization)
	assert.Equal(t, 0, fk.initialized)

	exists, err := repository.FileExists(fk.fs, "kopia.blobcfg")
	require.NoError(t, err)
	assert.True(t, exists, "a read-only server must not remove leftovers")

	exists, err = repository.FileExists(opts.WalFS, repository.ConfigFileName)
	require.NoError(t, err)
	assert.False(t, exists, "nothing should be initialized")
}

func TestRunReadOnlyKeepsWALLeftovers(t *testing.T) {
	opts, fk := newTestOptions(t)
	opts.ReadOnly = true
	writeFiles(t, opts.WalFS, repository.ConfigTempFileName)

	require.ErrorIs(t, Run(t.Context(), opts), ErrReadOnlyInterruptedInitialization)
	assert.Equal(t, 0, fk.initialized)

	exists, err := repository.FileExists(opts.WalFS, repository.ConfigTempFileName)
	require.NoError(t, err)
	assert.True(t, exists, "a read-only server must not remove leftovers")
}

func TestRunReadOnlyEmptyAndExisting(t *testing.T) {
	opts, fk := newTestOptions(t)
	opts.ReadOnly = true

	// An empty location is initialized, as before.
	require.NoError(t, Run(t.Context(), opts))
	assert.Equal(t, 1, fk.initialized)

	// An existing repository is only verified.
	require.NoError(t, Run(t.Context(), opts))
	assert.Equal(t, 1, fk.initialized)
	assert.Equal(t, 1, fk.verified)
}
