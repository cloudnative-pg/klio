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
	"path"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
)

type retentionTestEnv struct {
	fs     afero.Fs
	prefix string
}

func newRetentionTestEnv(fs afero.Fs) *retentionTestEnv {
	return &retentionTestEnv{
		fs:     fs,
		prefix: "/var/lib/klio/wals/cluster-example",
	}
}

func (env *retentionTestEnv) createFile(t *testing.T, name string) {
	t.Helper()
	err := afero.WriteFile(env.fs, path.Join(env.prefix, name), []byte{}, 0o644)
	require.NoError(t, err)
}

func (env *retentionTestEnv) requireExist(t *testing.T, name string) {
	t.Helper()
	result, err := afero.Exists(env.fs, path.Join(env.prefix, name))
	if err != nil {
		t.Fatalf("Exists failed: %v", err)
	}
	require.True(t, result, "%s exists", name)
}

func (env *retentionTestEnv) requireNotExist(t *testing.T, name string) {
	t.Helper()
	result, err := afero.Exists(env.fs, path.Join(env.prefix, name))
	if err != nil {
		t.Fatalf("Exists failed: %v", err)
	}
	require.False(t, result, "%s not exists", name)
}

func (env *retentionTestEnv) applyRetentionPolicy(t *testing.T, firstWal string) {
	t.Helper()

	conn := &Connection{
		fs: env.fs,
	}
	err := conn.SetFirstRequiredOnCluster(
		context.Background(),
		env.prefix, firstWal)
	if err != nil {
		t.Fatalf("SetFirstRequiredOnCluster failed: %v", err)
	}
}

func TestRetentionPolicyEnforcement(t *testing.T) {
	for _, filesystem := range testFilesystems() {
		t.Run(filesystem.name, func(t *testing.T) {
			env := newRetentionTestEnv(filesystem.create(t))
			env.createFile(t, "0000000100000000/000000010000000000000002")
			env.createFile(t, "0000000100000000/000000010000000000000001")
			env.createFile(t, "0000000100000000/000000010000000000000003")
			env.createFile(t, "0000000100000000/000000010000000000000004")
			env.createFile(t, "0000000100000000/000000010000000000000005")
			env.createFile(t, "0000000100000000/000000010000000000000006")
			env.createFile(t, "0000000100000000/000000010000000000000007")
			env.createFile(t, "0000000100000000/000000010000000000000008")
			env.createFile(t, "0000000100000000/000000010000000000000009")
			env.createFile(t, "0000000100000000/00000001000000000000000A")
			env.createFile(t, "0000000100000001/000000010000000100000001")
			env.createFile(t, "0000000100000001/000000010000000100000002")
			env.createFile(t, "0000000100000001/000000010000000100000003")
			env.createFile(t, "0000000100000001/000000010000000100000004")
			env.createFile(t, "0000000100000001/000000010000000100000005")
			env.createFile(t, "0000000100000001/000000010000000100000006")
			env.createFile(t, "0000000100000001/000000010000000100000007")
			env.createFile(t, "0000000100000001/000000010000000100000008")
			env.createFile(t, "0000000100000001/000000010000000100000009")
			env.createFile(t, "0000000100000001/00000001000000010000000A")
			env.createFile(t, "0000000100000001/00000001000000010000000B")
			env.createFile(t, "0000000100000001/00000001000000010000000C")
			env.createFile(t, "0000000100000001/00000001000000010000000D")
			env.createFile(t, "0000000100000001/00000001000000010000000E")
			env.createFile(t, "0000000100000001/00000001000000010000000F")
			env.createFile(t, "0000000100000001/000000010000000100000010")
			env.createFile(t, "0000000100000002/000000010000000200000001")
			env.createFile(t, "0000000100000002/000000010000000200000002")
			env.createFile(t, "0000000100000002/000000010000000200000003")
			env.createFile(t, "0000000100000002/000000010000000200000004")
			env.createFile(t, "0000000100000002/000000010000000200000005")

			env.applyRetentionPolicy(t, "000000010000000100000007")

			env.requireNotExist(t, "0000000100000000")
			env.requireNotExist(t, "0000000100000001/000000010000000100000001")
			env.requireNotExist(t, "0000000100000001/000000010000000100000002")
			env.requireNotExist(t, "0000000100000001/000000010000000100000003")
			env.requireNotExist(t, "0000000100000001/000000010000000100000004")
			env.requireNotExist(t, "0000000100000001/000000010000000100000005")
			env.requireNotExist(t, "0000000100000001/000000010000000100000006")
			env.requireExist(t, "0000000100000001/000000010000000100000007")
			env.requireExist(t, "0000000100000001/000000010000000100000008")
			env.requireExist(t, "0000000100000001/000000010000000100000009")
			env.requireExist(t, "0000000100000001/00000001000000010000000A")
			env.requireExist(t, "0000000100000001/00000001000000010000000B")
			env.requireExist(t, "0000000100000001/00000001000000010000000C")
			env.requireExist(t, "0000000100000001/00000001000000010000000D")
			env.requireExist(t, "0000000100000001/00000001000000010000000E")
			env.requireExist(t, "0000000100000001/00000001000000010000000F")
			env.requireExist(t, "0000000100000001/000000010000000100000010")
		})
	}
}

func TestRetentionPolicyEnforcementUnknownFiles(t *testing.T) {
	for _, filesystem := range testFilesystems() {
		t.Run(filesystem.name, func(t *testing.T) {
			env := newRetentionTestEnv(filesystem.create(t))

			env.createFile(t, "0000000100000001/000000010000000100000001")
			env.createFile(t, "0000000100000001/000000010000000100000002")
			env.createFile(t, "0000000100000001/000000010000000100000003")
			// A .partial file behind firstWAL is dead: either an interrupted
			// upload that was never resumed, or (if still somehow in progress)
			// for a WAL that is no longer required by any current backup. See
			// TestRetentionPolicyEnforcementPartialFiles for the full behavior.
			env.createFile(t, "0000000100000001/000000010000000100000004.partial")
			env.createFile(t, "0000000100000001/00000boh")
			env.createFile(t, "0000000100000001/000000010000000100000005")
			env.createFile(t, "0000000100000001/000000010000000100000006")
			env.createFile(t, "0000000100000001/000000010000000100000007")
			env.createFile(t, "0000000100000001/000000010000000100000008")
			env.createFile(t, "0000000100000001/000000010000000100000009")
			env.createFile(t, "0000000100000001/00000001000000010000000A")
			env.createFile(t, "0000000100000001/00000001000000010000000B")
			env.createFile(t, "0000000100000001/00000001000000010000000C")
			env.createFile(t, "0000000100000001/00000001000000010000000D")
			env.createFile(t, "0000000100000001/00000001000000010000000E")

			env.applyRetentionPolicy(t, "000000010000000100000007")

			env.requireNotExist(t, "0000000100000001/000000010000000100000001")
			env.requireNotExist(t, "0000000100000001/000000010000000100000002")
			env.requireNotExist(t, "0000000100000001/000000010000000100000003")
			env.requireNotExist(t, "0000000100000001/000000010000000100000004.partial")
			env.requireExist(t, "0000000100000001/00000boh")
			env.requireNotExist(t, "0000000100000001/000000010000000100000005")
			env.requireNotExist(t, "0000000100000001/000000010000000100000006")
			env.requireExist(t, "0000000100000001/000000010000000100000007")
			env.requireExist(t, "0000000100000001/000000010000000100000008")
			env.requireExist(t, "0000000100000001/000000010000000100000009")
			env.requireExist(t, "0000000100000001/00000001000000010000000A")
			env.requireExist(t, "0000000100000001/00000001000000010000000B")
			env.requireExist(t, "0000000100000001/00000001000000010000000C")
			env.requireExist(t, "0000000100000001/00000001000000010000000D")
			env.requireExist(t, "0000000100000001/00000001000000010000000E")
		})
	}
}

func TestRetentionPolicyEnforcementPartialFiles(t *testing.T) {
	for _, filesystem := range testFilesystems() {
		t.Run(filesystem.name, func(t *testing.T) {
			env := newRetentionTestEnv(filesystem.create(t))

			// Stale partial, well behind firstWAL: must be swept.
			env.createFile(t, "0000000100000001/000000010000000100000002.partial")
			// Partial exactly at firstWAL: retained, indistinguishable from an
			// upload in progress for the oldest still-required WAL.
			env.createFile(t, "0000000100000001/000000010000000100000007.partial")
			// Partial ahead of firstWAL: retained, as an ordinary future WAL would
			// be.
			env.createFile(t, "0000000100000001/000000010000000100000009.partial")
			// A .backup label and a .history file behind firstWAL: retained
			// unconditionally, same as before this fix.
			env.createFile(t, "0000000100000001/0000000100000001000000A0.00000028.backup")
			env.createFile(t, "0000000100000001/00000001.history")

			env.applyRetentionPolicy(t, "000000010000000100000007")

			env.requireNotExist(t, "0000000100000001/000000010000000100000002.partial")
			env.requireExist(t, "0000000100000001/000000010000000100000007.partial")
			env.requireExist(t, "0000000100000001/000000010000000100000009.partial")
			env.requireExist(t, "0000000100000001/0000000100000001000000A0.00000028.backup")
			env.requireExist(t, "0000000100000001/00000001.history")
		})
	}
}

// TestRetentionOfDirectoryLosingItsLastFile verifies that emptying a WAL
// directory is not an error. A local directory is left empty and is then
// removed, while on object storage it is gone with its last file.
func TestRetentionOfDirectoryLosingItsLastFile(t *testing.T) {
	for _, filesystem := range testFilesystems() {
		t.Run(filesystem.name, func(t *testing.T) {
			env := newRetentionTestEnv(filesystem.create(t))
			env.createFile(t, "0000000100000000/000000010000000000000001")
			env.createFile(t, "0000000100000000/000000010000000000000002.partial")
			env.createFile(t, "0000000100000001/000000010000000100000001")

			err := setFirstRequiredOnDirectory(
				context.Background(),
				env.fs,
				path.Join(env.prefix, "0000000100000000"),
				"000000010000000100000001",
			)
			require.NoError(t, err)

			env.requireNotExist(t, "0000000100000000")
			env.requireExist(t, "0000000100000001/000000010000000100000001")
		})
	}
}
