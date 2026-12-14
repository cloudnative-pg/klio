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

package tier2

import (
	"context"

	"github.com/spf13/afero"

	"github.com/cloudnative-pg/klio/core/pkg/config"
)

const (
	// baseDirectory is the directory of the tier 2 storage holding the Kopia
	// repository.
	baseDirectory = "base"

	// walDirectory is the directory of the tier 2 storage holding the WAL
	// repository.
	walDirectory = "wals"
)

// ConnectBase creates an FS abstraction to look into the file system where
// we allocated the Kopia tier 2 storage.
func ConnectBase(ctx context.Context, cfg *config.Tier2Config) (afero.Fs, error) {
	return connect(ctx, cfg, baseDirectory)
}

// ConnectWAL creates an FS abstraction to store WAL files over a tier 2 configuration.
func ConnectWAL(ctx context.Context, cfg *config.Tier2Config) (afero.Fs, error) {
	return connect(ctx, cfg, walDirectory)
}

// connect creates an FS abstraction over the given directory of the tier 2
// storage, using the backend selected by the configuration.
func connect(ctx context.Context, cfg *config.Tier2Config, directory string) (afero.Fs, error) {
	backend, err := NewBackend(cfg)
	if err != nil {
		return nil, err
	}

	return backend.Connect(ctx, directory)
}
