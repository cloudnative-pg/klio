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
	"fmt"

	"github.com/spf13/afero"

	"github.com/cloudnative-pg/klio/core/internal/kopia"
	"github.com/cloudnative-pg/klio/core/pkg/config"
)

// Backend is a tier 2 storage backend. It groups everything that depends on
// where tier 2 is stored. Supporting a new storage means adding one implementation
// and registering it in NewBackend.
type Backend interface {
	// InitializeKopiaRepository creates the Kopia repository holding the
	// base backups.
	InitializeKopiaRepository(ctx context.Context, opts kopia.CommonRepoOpts) error

	// ConnectKopiaRepository writes a Kopia config file connected to the
	// Kopia repository holding the base backups.
	ConnectKopiaRepository(ctx context.Context, configFileName string, opts kopia.CommonRepoOpts) error

	// Connect creates an FS abstraction over the given directory of the
	// tier 2 storage.
	Connect(ctx context.Context, directory string) (afero.Fs, error)
}

// NewBackend returns the storage backend configured for the tier 2.
//
//nolint:ireturn // the backend is chosen at runtime from the configuration.
func NewBackend(cfg *config.Tier2Config) (Backend, error) {
	// The repositories are initialized before the configuration is
	// validated, so a configuration with more than one backend is refused
	// here too.
	backend, err := cfg.Backend()
	if err != nil {
		return nil, err
	}

	switch backend {
	case config.Tier2BackendS3:
		return &s3Backend{cfg: cfg.S3}, nil
	case config.Tier2BackendGCS:
		return newGCSBackend(cfg.GCS)
	default:
		return nil, fmt.Errorf("%w: %q", config.ErrUnsupportedTier2Backend, backend)
	}
}
