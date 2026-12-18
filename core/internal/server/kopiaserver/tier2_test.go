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

package kopiaserver

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/afero"

	"github.com/cloudnative-pg/klio/core/internal/kopia"
	"github.com/cloudnative-pg/klio/core/pkg/config"
)

// recordingBackend records the options of the Kopia repository creation.
type recordingBackend struct {
	opts *kopia.CommonRepoOpts
}

func (r *recordingBackend) InitializeKopiaRepository(_ context.Context, opts kopia.CommonRepoOpts) error {
	r.opts = &opts
	return nil
}

func (r *recordingBackend) ConnectKopiaRepository(context.Context, string, kopia.CommonRepoOpts) error {
	return nil
}

func (r *recordingBackend) Connect(context.Context, string) (afero.Fs, error) {
	return afero.NewMemMapFs(), nil
}

func TestInitializeTier2PassesOptions(t *testing.T) {
	binDir := t.TempDir()
	binary := filepath.Join(binDir, kopia.Binary)
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec
		t.Fatalf("while writing fake kopia: %v", err)
	}
	t.Setenv("PATH", binDir)

	cacheDir := filepath.Join(t.TempDir(), "cache")
	if err := os.MkdirAll(cacheDir, 0o750); err != nil {
		t.Fatalf("while creating the cache directory: %v", err)
	}
	staleFile := filepath.Join(cacheDir, "stale")
	if err := os.WriteFile(staleFile, nil, 0o600); err != nil {
		t.Fatalf("while writing a stale cache file: %v", err)
	}

	backend := &recordingBackend{}
	cfg := &config.Tier2Config{EncryptionKey: "key", CacheDirectory: cacheDir}
	if err := InitializeTier2(context.Background(), cfg, backend); err != nil {
		t.Fatalf("InitializeTier2() error = %v, want nil", err)
	}

	want := kopia.CommonRepoOpts{
		KopiaBinary:        binary,
		EncryptionPassword: "key",
		PersistCredentials: false,
		CacheDirectory:     cacheDir,
	}
	if backend.opts == nil || *backend.opts != want {
		t.Errorf("InitializeKopiaRepository() got %+v, want %+v", backend.opts, want)
	}

	if _, err := os.Stat(staleFile); !os.IsNotExist(err) {
		t.Errorf("expected the cache directory to be cleaned, stat error = %v", err)
	}
}
