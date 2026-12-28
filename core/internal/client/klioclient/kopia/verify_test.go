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

package kopia

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	kopiaClient "github.com/cloudnative-pg/klio/core/internal/kopia"
)

func TestBackupVerificationError(t *testing.T) {
	t.Run("Error includes error count", func(t *testing.T) {
		underlyingErr := errors.New("verification failed")
		err := &BackupVerificationError{
			Result: kopiaClient.VerifyResult{
				ErrorCount:   3,
				ErrorStrings: []string{"error1", "error2", "error3"},
			},
			Err: underlyingErr,
		}

		errMsg := err.Error()
		assert.Contains(t, errMsg, "3")
		assert.Contains(t, errMsg, "verification failed")
	})

	t.Run("Error with single error count", func(t *testing.T) {
		err := &BackupVerificationError{
			Result: kopiaClient.VerifyResult{
				ErrorCount:   1,
				ErrorStrings: []string{"corrupt object"},
			},
			Err: errors.New("kopia error"),
		}

		errMsg := err.Error()
		assert.Contains(t, errMsg, "1")
	})

	t.Run("Unwrap returns underlying error", func(t *testing.T) {
		underlyingErr := errors.New("original error")
		err := &BackupVerificationError{
			Result: kopiaClient.VerifyResult{ErrorCount: 1},
			Err:    underlyingErr,
		}

		assert.Equal(t, underlyingErr, err.Unwrap())
		assert.ErrorIs(t, err, underlyingErr)
	})
}

func TestClassifyVerifyError(t *testing.T) {
	ctx := context.Background()

	t.Run("corruption detected", func(t *testing.T) {
		verifyErr := errors.New("corrupt object detected")
		result := kopiaClient.VerifyResult{
			ErrorCount:   2,
			ErrorStrings: []string{"bad object 1", "bad object 2"},
		}

		err := classifyVerifyError(ctx, result, verifyErr)

		var backupErr *BackupVerificationError
		require.ErrorAs(t, err, &backupErr)
		require.Equal(t, result, backupErr.Result)
		require.ErrorIs(t, err, verifyErr)
	})

	t.Run("infrastructure error does not return BackupVerificationError", func(t *testing.T) {
		infraErr := errors.New("connection refused")
		result := kopiaClient.VerifyResult{ErrorCount: 0}

		err := classifyVerifyError(ctx, result, infraErr)

		var backupErr *BackupVerificationError
		require.ErrorIs(t, err, infraErr)
		require.NotErrorAs(t, err, &backupErr)
	})

	// A missing object or blob is real data loss and must stay fatal, even
	// though Kopia reports it with wording that also contains "not found".
	t.Run("missing blob is still corruption", func(t *testing.T) {
		verifyErr := errors.New("while verifying Kopia snapshots: command failed: exit status 1")
		result := kopiaClient.VerifyResult{
			ErrorCount: 1,
			ErrorStrings: []string{
				"object 8f848427a18ebe0fbc2f063b4616e362 is backed by missing blob " +
					"p79f56bafb33cd7823558352ea947c830-s59fd9cbc252f04f7143",
			},
		}

		err := classifyVerifyError(ctx, result, verifyErr)

		var backupErr *BackupVerificationError
		require.ErrorAs(t, err, &backupErr)
	})

	t.Run("missing object referenced by a directory id is still corruption", func(t *testing.T) {
		verifyErr := errors.New("while verifying Kopia snapshots: command failed: exit status 1")
		result := kopiaClient.VerifyResult{
			ErrorCount: 1,
			ErrorStrings: []string{
				"error reading directory: unable to open object: kdeadbeef: " +
					"content kdeadbeef not found: object not found",
			},
		}

		err := classifyVerifyError(ctx, result, verifyErr)

		var backupErr *BackupVerificationError
		require.ErrorAs(t, err, &backupErr)
	})
}

// newVerifyConnection returns a connection whose Kopia binary is a script that
// lists the given snapshots and records the arguments of each verification, and
// a function returning the recorded verifications.
func newVerifyConnection(t *testing.T, snapshots string) (*Connection, func() []string) {
	t.Helper()

	dir := t.TempDir()
	list := filepath.Join(dir, "list.json")
	calls := filepath.Join(dir, "calls")
	binary := filepath.Join(dir, "kopia")
	script := "#!/bin/sh\n" +
		"case \"$2\" in\n" +
		"list) cat '" + list + "' ;;\n" +
		"verify) echo \"$*\" >> '" + calls + "'; echo '{\"errorCount\":0}' ;;\n" +
		"*) exit 1 ;;\n" +
		"esac\n"
	require.NoError(t, os.WriteFile(list, []byte(snapshots), 0o600))
	require.NoError(t, os.WriteFile(binary, []byte(script), 0o700)) //nolint:gosec // the script must be executable

	conn := &Connection{kopia: &kopiaClient.Client{KopiaBinary: binary, ConfigFile: "config"}}

	return conn, func() []string {
		content, err := os.ReadFile(calls) //nolint:gosec // path built by the test
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		require.NoError(t, err)

		return strings.Split(strings.TrimSpace(string(content)), "\n")
	}
}

// TestVerifyAllBackupsOnlyReadsItsCluster checks that verifying all the backups
// of a cluster does not read the snapshots of the others.
func TestVerifyAllBackupsOnlyReadsItsCluster(t *testing.T) {
	const snapshots = `[
		{"id": "1", "source": {"host": "cluster-a"}, "rootEntry": {"obj": "kaaa"}},
		{"id": "2", "source": {"host": "cluster-b"}, "rootEntry": {"obj": "kbbb"}},
		{"id": "3", "source": {"host": "cluster-a"}, "rootEntry": {"obj": "kccc"}},
		{"id": "4", "source": {"host": "cluster-a"}}
	]`

	t.Run("passes the root object IDs of the cluster", func(t *testing.T) {
		conn, verifications := newVerifyConnection(t, snapshots)
		require.NoError(t, conn.VerifyBackups(t.Context(), VerifyOpts{Hostname: "cluster-a", All: true}))

		calls := verifications()
		require.Len(t, calls, 1)
		assert.Contains(t, calls[0], "--file-id=kaaa --file-id=kccc")
		assert.NotContains(t, calls[0], "kbbb")
	})

	// Without IDs Kopia would verify the whole repository.
	t.Run("runs no verification without backups", func(t *testing.T) {
		conn, verifications := newVerifyConnection(t, snapshots)
		require.NoError(t, conn.VerifyBackups(t.Context(), VerifyOpts{Hostname: "cluster-c", All: true}))
		assert.Empty(t, verifications())
	})
}
