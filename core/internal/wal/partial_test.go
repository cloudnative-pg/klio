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

package wal

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPartialIsAhead(t *testing.T) {
	const (
		segSize = 3 * compareChunkSize
		// Past the end of the first chunk compared.
		long = 2*compareChunkSize + 100
	)

	// The content of the WAL file, and the stale content of the file recycled
	// to store it. They differ at every offset, and have no zeros.
	walContent := bytes.Repeat([]byte("0123456789abcdef"), segSize/16)
	staleContent := bytes.Repeat([]byte("fedcba9876543210"), segSize/16)

	dir := t.TempDir()
	write := func(name string, content []byte) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, content, 0o600))

		return path
	}

	// A WAL file written up to offset n, then zeros, like a padded partial or
	// a new file.
	padded := func(n int) string {
		content := make([]byte, segSize)
		copy(content, walContent[:n])

		return write(fmt.Sprintf("padded-%d", n), content)
	}

	// A recycled WAL file written up to offset n, then stale content.
	recycled := func(n int) string {
		content := append([]byte{}, walContent[:n]...)

		return write(fmt.Sprintf("recycled-%d", n), append(content, staleContent[n:]...))
	}

	tests := []struct {
		name    string
		partial string
		size    int64
		local   string
		ahead   bool
	}{
		{"local copy reaches a later LSN", padded(1000), 1000, recycled(2000), false},
		{"local copy reaches the same LSN", padded(2000), 2000, recycled(2000), false},
		{"local copy reaches an earlier LSN, then zeros", padded(2000), 2000, padded(1000), true},
		{"local copy reaches an earlier LSN, then stale content", padded(2000), 2000, recycled(1000), true},
		{"local copy reaches a later LSN, past the first chunk", padded(long), long, recycled(segSize), false},
		{"local copy reaches an earlier LSN, past the first chunk", padded(long), long, padded(long - 1), true},
		{"local copy is shorter than the partial", padded(2000), 2000, write("short", walContent[:1000]), true},
		{"no local copy", padded(1000), 1000, filepath.Join(dir, "missing"), true},
		{"local copy is the partial", padded(1000), 1000, padded(1000), true},
		{"partial is empty", padded(0), 0, padded(1000), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ahead, err := partialIsAhead(tt.partial, tt.size, tt.local)
			require.NoError(t, err)
			assert.Equal(t, tt.ahead, ahead)
		})
	}

	t.Run("partial shorter than its size", func(t *testing.T) {
		_, err := partialIsAhead(write("truncated", walContent[:1000]), 2000, recycled(2000))
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	})
}

func TestKeepPartialIfAhead(t *testing.T) {
	const walName = "000000010000000000000001"

	tests := []struct {
		name string
		// local is the copy next to the partial, missing when empty.
		local   string
		size    int64
		kept    bool
		wantErr error
	}{
		{name: "no local copy", size: 4, kept: true},
		{name: "partial is ahead", local: "ab\x00\x00\x00\x00", size: 4, kept: true},
		{name: "partial is not ahead", local: "abcdef", size: 4},
		{name: "comparison fails", local: "abcd\x00\x00ef", size: 8, wantErr: io.ErrUnexpectedEOF},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			partialPath := filepath.Join(dir, "RECOVERYXLOG")
			require.NoError(t, os.WriteFile(partialPath, []byte("abcd\x00\x00"), 0o600))

			localPath := filepath.Join(dir, walName)
			if tt.local != "" {
				require.NoError(t, os.WriteFile(localPath, []byte(tt.local), 0o600))
			}

			kept, err := KeepPartialIfAhead(partialPath, tt.size, walName)
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.kept, kept)

			if tt.kept {
				assert.FileExists(t, partialPath)
			} else {
				assert.NoFileExists(t, partialPath)
			}

			if tt.local != "" {
				local, err := os.ReadFile(localPath) //nolint:gosec
				require.NoError(t, err)
				assert.Equal(t, tt.local, string(local))
			}
		})
	}
}
