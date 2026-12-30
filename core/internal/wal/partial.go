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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// compareChunkSize is how many bytes partialIsAhead compares at a time.
const compareChunkSize = 1024 * 1024

// KeepPartialIfAhead removes the partial WAL file just downloaded to
// partialPath unless it reaches a later LSN than the local copy of walName in
// the same directory, and reports whether it kept the partial. The first size
// bytes of the partial were received from the server, and the rest is padding.
// The partial is also removed when the comparison fails.
//
// PostgreSQL replaces its local copy with the file returned by
// restore_command. If the partial is not ahead, that can only move a standby
// back to an LSN before the one it has already flushed.
func KeepPartialIfAhead(partialPath string, size int64, walName string) (bool, error) {
	localPath := filepath.Join(filepath.Dir(partialPath), walName)

	ahead, err := partialIsAhead(partialPath, size, localPath)
	if err != nil {
		_ = os.Remove(partialPath)

		return false, fmt.Errorf("comparing the partial of WAL file %q with the local copy: %w", walName, err)
	}

	if !ahead {
		if err := os.Remove(partialPath); err != nil {
			return false, fmt.Errorf("removing the partial of WAL file %q: %w", walName, err)
		}
	}

	return ahead, nil
}

// partialIsAhead reports whether the partial WAL file at partialPath reaches
// a later LSN than the local copy of the same WAL file at localPath. The
// first size bytes of the partial were received from the server, and the rest
// is padding.
//
// Every copy of a WAL file has the same bytes up to the last LSN it reaches,
// followed by zeros or by the stale content of a recycled file. So the
// partial is ahead exactly when the local copy does not start with the bytes
// received, and there is no need to read the WAL records.
//
// A missing local copy has nothing to lose, so the partial counts as ahead.
// The same goes when both paths are the same file, which is then the partial
// just downloaded, not an older copy. This happens with pg_rewind: it restores
// straight to the WAL file's own name in pg_wal, and only when that file is
// missing.
func partialIsAhead(partialPath string, size int64, localPath string) (bool, error) {
	local, err := os.Open(localPath) //nolint:gosec
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("opening local WAL file: %w", err)
	}
	defer local.Close() //nolint:errcheck

	partial, err := os.Open(partialPath) //nolint:gosec
	if err != nil {
		return false, fmt.Errorf("opening partial WAL file: %w", err)
	}
	defer partial.Close() //nolint:errcheck

	same, err := sameFile(local, partial)
	if err != nil {
		return false, err
	}
	if same {
		return true, nil
	}

	reached, err := startsWith(local, partial, size)
	if err != nil {
		return false, err
	}

	return !reached, nil
}

// sameFile reports whether local and partial are the same file.
func sameFile(local, partial *os.File) (bool, error) {
	localInfo, err := local.Stat()
	if err != nil {
		return false, fmt.Errorf("reading local WAL file: %w", err)
	}

	partialInfo, err := partial.Stat()
	if err != nil {
		return false, fmt.Errorf("reading partial WAL file: %w", err)
	}

	return os.SameFile(localInfo, partialInfo), nil
}

// startsWith reports whether local starts with the first size bytes of
// partial.
func startsWith(local, partial io.Reader, size int64) (bool, error) {
	want := make([]byte, compareChunkSize)
	got := make([]byte, compareChunkSize)

	for size > 0 {
		n := min(size, compareChunkSize)

		if _, err := io.ReadFull(partial, want[:n]); err != nil {
			return false, fmt.Errorf("reading partial WAL file: %w", err)
		}

		// A local copy shorter than size cannot start with those bytes.
		read, err := io.ReadFull(local, got[:n])
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return false, fmt.Errorf("reading local WAL file: %w", err)
		}

		if !bytes.Equal(got[:read], want[:n]) {
			return false, nil
		}

		size -= n
	}

	return true, nil
}
