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
	"os"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInspectRepoDirectory(t *testing.T) {
	tests := []struct {
		name          string
		files         []string
		layout        repoLayout
		wantState     repoState
		wantLeftovers []string
	}{
		{name: "missing", layout: kopiaLayout(), wantState: repoEmpty},
		{name: "empty", files: []string{}, layout: kopiaLayout(), wantState: repoEmpty},
		{
			name:      "kopia filesystem initialized",
			files:     []string{".shards", "kopia.blobcfg.f", "kopia.repository.f"},
			layout:    kopiaLayout(),
			wantState: repoInitialized,
		},
		{
			name:      "kopia s3 initialized",
			files:     []string{"kopia.blobcfg", "kopia.repository", "p0123"},
			layout:    kopiaLayout(),
			wantState: repoInitialized,
		},
		{
			name:          "kopia interrupted after storage connect",
			files:         []string{".shards"},
			layout:        kopiaLayout(),
			wantState:     repoPartial,
			wantLeftovers: []string{".shards"},
		},
		{
			name:          "kopia interrupted after blobcfg",
			files:         []string{".shards", "kopia.blobcfg.f", "kopia.repository.f.tmp.1a2b"},
			layout:        kopiaLayout(),
			wantState:     repoPartial,
			wantLeftovers: []string{".shards", "kopia.blobcfg.f", "kopia.repository.f.tmp.1a2b"},
		},
		{
			name:      "kopia unknown data",
			files:     []string{".shards", "kopia.blobcfg.f", "user-data.txt"},
			layout:    kopiaLayout(),
			wantState: repoUnknown,
		},
		{
			name:          "kopia s3 interrupted after blobcfg",
			files:         []string{"kopia.blobcfg"},
			layout:        kopiaLayout(),
			wantState:     repoPartial,
			wantLeftovers: []string{"kopia.blobcfg"},
		},
		{
			name:      "kopia s3 unknown data",
			files:     []string{"kopia.blobcfg", "user-data.txt"},
			layout:    kopiaLayout(),
			wantState: repoUnknown,
		},
		{
			name:      "kopia s3 data without format blob",
			files:     []string{"kopia.blobcfg", "p0123", "xn0_abc"},
			layout:    kopiaLayout(),
			wantState: repoUnknown,
		},
		{
			name:      "wal initialized",
			files:     []string{"repository.config", "data/000000010000000000000001"},
			layout:    walLayout(),
			wantState: repoInitialized,
		},
		{
			name:          "wal interrupted",
			files:         []string{"repository.config.tmp"},
			layout:        walLayout(),
			wantState:     repoPartial,
			wantLeftovers: []string{"repository.config.tmp"},
		},
		{
			name:      "wal unknown data",
			files:     []string{"data/000000010000000000000001"},
			layout:    walLayout(),
			wantState: repoUnknown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			memFs := afero.NewMemMapFs()
			if tt.files != nil {
				require.NoError(t, memFs.MkdirAll("/repo", 0o750))
			}
			for _, name := range tt.files {
				require.NoError(t, afero.WriteFile(memFs, "/repo/"+name, []byte("x"), 0o600))
			}

			state, leftovers, err := inspectRepoDirectory(afero.NewBasePathFs(memFs, "/repo"), tt.layout)
			require.NoError(t, err)
			assert.Equal(t, tt.wantState, state)
			assert.ElementsMatch(t, tt.wantLeftovers, leftovers)
		})
	}
}

func TestInspectRepoDirectoryNotADirectory(t *testing.T) {
	memFs := afero.NewMemMapFs()
	require.NoError(t, afero.WriteFile(memFs, "/file", []byte("x"), 0o600))

	_, _, err := inspectRepoDirectory(afero.NewBasePathFs(memFs, "/file"), kopiaLayout())
	require.Error(t, err)
}

// noListFs fails any directory listing, to prove the markers are found
// without one.
type noListFs struct {
	afero.Fs
}

func (fs noListFs) Open(name string) (afero.File, error) { //nolint:ireturn
	if name == "." || name == "" {
		return nil, assert.AnError
	}

	return fs.Fs.Open(name)
}

func TestInspectRepoDirectoryMarkerWithoutListing(t *testing.T) {
	for _, marker := range []string{"kopia.repository.f", "kopia.repository"} {
		t.Run(marker, func(t *testing.T) {
			memFs := afero.NewMemMapFs()
			require.NoError(t, afero.WriteFile(memFs, "/repo/"+marker, []byte("x"), 0o600))
			require.NoError(t, afero.WriteFile(memFs, "/repo/p0123", []byte("x"), 0o600))

			state, _, err := inspectRepoDirectory(noListFs{afero.NewBasePathFs(memFs, "/repo")}, kopiaLayout())
			require.NoError(t, err)
			assert.Equal(t, repoInitialized, state)
		})
	}
}

func TestInspectRepoDirectoryMarkerIsADirectory(t *testing.T) {
	memFs := afero.NewMemMapFs()
	require.NoError(t, memFs.MkdirAll("/repo/kopia.repository.f", 0o750))

	state, _, err := inspectRepoDirectory(afero.NewBasePathFs(memFs, "/repo"), kopiaLayout())
	require.NoError(t, err)
	assert.Equal(t, repoUnknown, state)
}

// statErrorFs fails every Stat with an error other than "not exist".
type statErrorFs struct {
	afero.Fs
}

func (statErrorFs) Stat(string) (os.FileInfo, error) {
	return nil, assert.AnError
}

func TestInspectRepoDirectoryStatError(t *testing.T) {
	_, _, err := inspectRepoDirectory(statErrorFs{afero.NewMemMapFs()}, walLayout())
	require.ErrorIs(t, err, assert.AnError)
}

func TestRemoveLeftoversIgnoresMissingFiles(t *testing.T) {
	memFs := afero.NewMemMapFs()
	require.NoError(t, afero.WriteFile(memFs, ".shards", []byte("x"), 0o600))

	require.NoError(t, removeLeftovers(memFs, []string{".shards", "kopia.blobcfg.f"}))

	exists, err := afero.Exists(memFs, ".shards")
	require.NoError(t, err)
	assert.False(t, exists)
}
