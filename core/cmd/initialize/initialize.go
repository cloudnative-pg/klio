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
	"fmt"

	"github.com/spf13/afero"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/cloudnative-pg/klio/core/internal/repository"
	"github.com/cloudnative-pg/klio/core/internal/server/kopiaconfig"
	"github.com/cloudnative-pg/klio/core/internal/server/kopiaserver"
	"github.com/cloudnative-pg/klio/core/pkg/config"
)

// KopiaOptions contains all the options needed to initialize and verify a Kopia repository.
type KopiaOptions struct {
	// The Kopia FS
	FS afero.Fs

	// The Kopia encryption password
	EncryptionPassword string

	// InitializeRepo is called to create the Kopia repository
	InitializeRepo func(ctx context.Context) error

	// VerifyRepo is called to verify the Kopia repository password
	VerifyRepo func(ctx context.Context) error
}

// Options are the options needed to initialize a new
// pair of repositories.
type Options struct {
	// The WAL FS
	WalFS afero.Fs

	// The encryption password to be used for the WALs
	WalEncryptionPassword string

	// Kopia contains all the options for the Kopia repository
	Kopia *KopiaOptions

	// ReadOnly prevents removing the leftovers of an interrupted
	// initialization. A read-only server still initializes an empty
	// repository.
	ReadOnly bool
}

// NewTier1Options creates Options for Tier1 initialization.
func NewTier1Options(fs afero.Fs, cfg *config.Tier1Config) Options {
	walDirectory := cfg.Wal.WALPath
	kopiaDirectory := cfg.Base.RepositoryDirectory

	return Options{
		WalFS:                 afero.NewBasePathFs(fs, walDirectory),
		WalEncryptionPassword: cfg.EncryptionKey,
		Kopia: &KopiaOptions{
			FS:                 afero.NewBasePathFs(fs, kopiaDirectory),
			EncryptionPassword: cfg.EncryptionKey,
			InitializeRepo: func(ctx context.Context) error {
				return kopiaserver.InitializeTier1(ctx, cfg)
			},
			VerifyRepo: func(ctx context.Context) error {
				return kopiaconfig.VerifyTier1KopiaRepository(ctx, cfg)
			},
		},
	}
}

// NewTier2Options creates Options for Tier2 initialization.
func NewTier2Options(cfg *config.Tier2Config, walFS, kopiaFS afero.Fs) Options {
	return Options{
		WalFS:                 walFS,
		WalEncryptionPassword: cfg.EncryptionKey,
		Kopia: &KopiaOptions{
			FS:                 kopiaFS,
			EncryptionPassword: cfg.EncryptionKey,
			InitializeRepo: func(ctx context.Context) error {
				return kopiaserver.InitializeTier2(ctx, cfg)
			},
			VerifyRepo: func(ctx context.Context) error {
				return kopiaconfig.VerifyTier2KopiaRepository(ctx, cfg)
			},
		},
	}
}

// repoStates holds the inspected state of both repositories.
type repoStates struct {
	wal            repoState
	walLeftovers   []string
	kopia          repoState
	kopiaLeftovers []string
}

// inspectRepositories inspects both repository directories and fails if
// either holds data that is not a Klio or Kopia repository.
func inspectRepositories(opts Options) (repoStates, error) {
	var (
		states repoStates
		err    error
	)

	states.wal, states.walLeftovers, err = inspectRepoDirectory(opts.WalFS, walLayout())
	if err != nil {
		return states, fmt.Errorf("while checking if the Klio WAL FS is safe to use: %w", err)
	}
	if states.wal == repoUnknown {
		return states, fmt.Errorf("while checking the Klio WAL FS: %w", ErrUnknownRepositoryContent)
	}
	if states.wal == repoPartial && opts.ReadOnly {
		return states, fmt.Errorf("while checking the Klio WAL FS: %w", ErrReadOnlyInterruptedInitialization)
	}

	states.kopia, states.kopiaLeftovers, err = inspectRepoDirectory(opts.Kopia.FS, kopiaLayout())
	if err != nil {
		return states, fmt.Errorf("while checking if the Kopia repository is safe to use: %w", err)
	}
	if states.kopia == repoUnknown {
		return states, fmt.Errorf("while checking the Kopia repository: %w", ErrUnknownRepositoryContent)
	}
	if states.kopia == repoPartial && opts.ReadOnly {
		return states, fmt.Errorf("while checking the Kopia repository: %w", ErrReadOnlyInterruptedInitialization)
	}

	return states, nil
}

// verifyExistingRepositories verifies passwords for any existing repositories.
func verifyExistingRepositories(ctx context.Context, opts Options, states repoStates) error {
	contextLogger := log.FromContext(ctx)

	if states.wal == repoInitialized {
		contextLogger.Info("WAL repository exists, verifying password")
		walConn, err := repository.Open(repository.Options{
			FS:       opts.WalFS,
			Password: opts.WalEncryptionPassword,
		})
		if err != nil {
			return fmt.Errorf("WAL repository exists but password verification failed: %w", err)
		}
		walConn.Close()
		contextLogger.Info("WAL repository password verified successfully")
	}

	if states.kopia == repoInitialized {
		contextLogger.Info("Kopia repository exists, verifying password")
		if err := opts.Kopia.VerifyRepo(ctx); err != nil {
			return fmt.Errorf("kopia repository exists but password verification failed: %w", err)
		}
		contextLogger.Info("Kopia repository password verified successfully")
	}

	return nil
}

// initializeMissingRepositories creates any missing repositories.
func initializeMissingRepositories(ctx context.Context, opts Options, states repoStates) error {
	if err := ensureRepository(ctx, "WAL", opts.WalFS, states.wal, states.walLeftovers,
		func(context.Context) error {
			return repository.Initialize(repository.Options{
				FS:       opts.WalFS,
				Password: opts.WalEncryptionPassword,
			})
		}); err != nil {
		return err
	}

	if err := ensureRepository(ctx, "Kopia", opts.Kopia.FS, states.kopia, states.kopiaLeftovers,
		opts.Kopia.InitializeRepo); err != nil {
		return err
	}

	if states.wal == repoInitialized && states.kopia == repoInitialized {
		log.FromContext(ctx).Info("Both repositories already exist and passwords verified, nothing to initialize")
	}

	return nil
}

// ensureRepository initializes a repository that is not initialized yet,
// removing the leftovers of an interrupted initialization first.
func ensureRepository(
	ctx context.Context,
	kind string,
	fs afero.Fs,
	state repoState,
	leftovers []string,
	initialize func(context.Context) error,
) error {
	contextLogger := log.FromContext(ctx).WithValues("repository", kind)

	if state == repoInitialized {
		return nil
	}

	if state == repoPartial {
		contextLogger.Info("Repository initialization was interrupted, removing leftovers", "files", leftovers)
		if err := removeLeftovers(fs, leftovers); err != nil {
			return fmt.Errorf("while cleaning up the %s repository directory: %w", kind, err)
		}
	}

	contextLogger.Info("Repository does not exist, initializing")
	if err := initialize(ctx); err != nil {
		return fmt.Errorf("while initializing the %s repository directory, %w", kind, err)
	}
	contextLogger.Info("Repository initialized successfully")

	return nil
}

// Run initializes the Klio WAL and the Kopia repository specified by the
// options.
func Run(ctx context.Context, opts Options) error {
	states, err := inspectRepositories(opts)
	if err != nil {
		return err
	}

	// Phase 1: Verify existing components
	if err := verifyExistingRepositories(ctx, opts, states); err != nil {
		return err
	}

	// Phase 2: Create missing components
	return initializeMissingRepositories(ctx, opts, states)
}
