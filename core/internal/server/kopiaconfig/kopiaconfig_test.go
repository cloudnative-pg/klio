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

package kopiaconfig

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/afero"

	"github.com/cloudnative-pg/klio/core/internal/kopia"
	"github.com/cloudnative-pg/klio/core/pkg/config"
)

// recordingBackend records the options of the Kopia repository connection.
type recordingBackend struct {
	configFile string
	opts       kopia.CommonRepoOpts
}

func (r *recordingBackend) InitializeKopiaRepository(context.Context, kopia.CommonRepoOpts) error {
	return nil
}

func (r *recordingBackend) ConnectKopiaRepository(
	_ context.Context,
	configFile string,
	opts kopia.CommonRepoOpts,
) error {
	r.configFile = configFile
	r.opts = opts
	return nil
}

func (r *recordingBackend) Connect(context.Context, string) (afero.Fs, error) {
	return afero.NewMemMapFs(), nil
}

// fakeKopiaOnPath puts an empty kopia executable first on PATH.
func fakeKopiaOnPath(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	binary := filepath.Join(dir, kopia.Binary)
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec
		t.Fatalf("while writing fake kopia: %v", err)
	}
	t.Setenv("PATH", dir)

	return binary
}

func TestCreateTier2KopiaConfigFilePassesOptions(t *testing.T) {
	binary := fakeKopiaOnPath(t)
	cfg := &config.Tier2Config{EncryptionKey: "key", CacheDirectory: "/cache"}

	for _, readOnly := range []bool{false, true} {
		backend := &recordingBackend{}
		if err := CreateTier2KopiaConfigFile(context.Background(), "/config", cfg, backend, readOnly); err != nil {
			t.Fatalf("CreateTier2KopiaConfigFile(readOnly=%v) error = %v, want nil", readOnly, err)
		}

		want := kopia.CommonRepoOpts{
			KopiaBinary:        binary,
			EncryptionPassword: "key",
			PersistCredentials: true,
			CacheDirectory:     "/cache",
			ReadOnly:           readOnly,
		}
		if backend.configFile != "/config" || backend.opts != want {
			t.Errorf("readOnly=%v: got (%q, %+v), want (%q, %+v)",
				readOnly, backend.configFile, backend.opts, "/config", want)
		}
	}
}
