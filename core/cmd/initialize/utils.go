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
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/afero"

	"github.com/cloudnative-pg/klio/core/internal/repository"
)

// ErrUnknownRepositoryContent is returned when a repository directory holds
// data but no completed repository.
var ErrUnknownRepositoryContent = errors.New(
	"directory is not empty but contains no initialized repository")

// ErrReadOnlyInterruptedInitialization is returned when a read-only server
// finds the leftovers of an interrupted initialization, which it does not
// remove.
var ErrReadOnlyInterruptedInitialization = errors.New(
	"repository initialization was interrupted and a read-only server does not remove the leftover files")

// repoState is the initialization state of a repository directory.
type repoState int

const (
	// repoEmpty means the directory is missing or empty.
	repoEmpty repoState = iota
	// repoInitialized means the directory holds a completed repository.
	repoInitialized
	// repoPartial means the directory only holds leftovers of an
	// interrupted initialization.
	repoPartial
	// repoUnknown means the directory holds other data.
	repoUnknown
)

// repoLayout describes the files a repository initialization writes.
type repoLayout struct {
	// markers are the names of the file written last by the
	// initialization, so its presence means the repository is complete.
	markers []string

	// isLeftover reports whether a file can be left behind by an
	// interrupted initialization.
	isLeftover func(name string) bool
}

// walLayout returns the layout of a Klio WAL repository.
func walLayout() repoLayout {
	return repoLayout{
		markers: []string{repository.ConfigFileName},
		isLeftover: func(name string) bool {
			return name == repository.ConfigTempFileName
		},
	}
}

// kopiaLayout returns the layout of a Kopia repository created with
// `kopia repository create --create-only`. The filesystem storage stores
// blobs with a `.f` suffix, S3 without.
func kopiaLayout() repoLayout {
	return repoLayout{
		markers: []string{"kopia.repository.f", "kopia.repository"},
		isLeftover: func(name string) bool {
			return name == ".shards" ||
				strings.HasPrefix(name, "kopia.blobcfg") ||
				strings.HasPrefix(name, "kopia.repository")
		},
	}
}

// inspectRepoDirectory returns the state of a repository directory and,
// when partially initialized, the leftover files to remove. The markers are
// checked first, so an initialized repository is never listed.
func inspectRepoDirectory(fs afero.Fs, layout repoLayout) (repoState, []string, error) {
	initialized, err := hasMarker(fs, layout.markers)
	if err != nil {
		return repoUnknown, nil, err
	}
	if initialized {
		return repoInitialized, nil, nil
	}

	entries, err := afero.ReadDir(fs, ".")
	if os.IsNotExist(err) {
		return repoEmpty, nil, nil
	}
	if err != nil {
		return repoUnknown, nil, err
	}
	if len(entries) == 0 {
		return repoEmpty, nil, nil
	}

	leftovers := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !layout.isLeftover(entry.Name()) {
			return repoUnknown, nil, nil
		}
		leftovers = append(leftovers, entry.Name())
	}

	return repoPartial, leftovers, nil
}

// hasMarker reports whether any of the marker files exists.
func hasMarker(fs afero.Fs, markers []string) (bool, error) {
	for _, marker := range markers {
		info, err := fs.Stat(marker)
		if err == nil && !info.IsDir() {
			return true, nil
		}
		if err != nil && !os.IsNotExist(err) {
			return false, fmt.Errorf("while checking %s: %w", marker, err)
		}
	}

	return false, nil
}

// removeLeftovers removes the files left by an interrupted initialization.
func removeLeftovers(fs afero.Fs, leftovers []string) error {
	for _, name := range leftovers {
		if err := fs.Remove(name); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("while removing %s: %w", name, err)
		}
	}

	return nil
}
