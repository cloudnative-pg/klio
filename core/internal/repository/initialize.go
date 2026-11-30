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
	"encoding/json"
	"fmt"
	"os"

	"github.com/cloudnative-pg/machinery/pkg/log"
	"github.com/spf13/afero"
)

const (
	// ConfigFileName is the name of the repository configuration file. Its
	// presence marks a fully initialized repository.
	ConfigFileName = "repository.config"

	// ConfigTempFileName is the temporary file the configuration is written
	// to before being renamed to ConfigFileName.
	ConfigTempFileName = ConfigFileName + ".tmp"
)

// Options are the initialization options for a
// Klio repository.
type Options struct {
	FS       afero.Fs
	Password string
}

// FileExists checks if a file exists in a Afero-based FS.
func FileExists(fs afero.Fs, fileName string) (bool, error) {
	if _, err := fs.Stat(fileName); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}

		return false, err
	}

	return true, nil
}

// Initialize initializes a new Klio repository.
func Initialize(options Options) error {
	if err := options.FS.MkdirAll(".", 0o750); err != nil {
		return fmt.Errorf("while ensuring that the repository directory exists: %w", err)
	}

	configExisting, err := FileExists(options.FS, ConfigFileName)
	if err != nil {
		return fmt.Errorf("while checking config file %s existence: %w", ConfigFileName, err)
	}
	if configExisting {
		log.Debug("stopping the repository initialization, configuration already exists")
		return nil
	}

	config, err := createNewRepositoryConfiguration(options.Password)
	if err != nil {
		return fmt.Errorf("while creating repository configuration: %w", err)
	}

	return writeConfigAtomically(options.FS, config)
}

// writeConfigAtomically writes the configuration to a temporary file and
// renames it, so that an interrupted write never leaves a truncated
// configuration file behind.
func writeConfigAtomically(fs afero.Fs, config *KlioRepositoryConfig) error {
	file, err := fs.OpenFile(ConfigTempFileName, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("while creating config file %s: %w", ConfigTempFileName, err)
	}

	if err := json.NewEncoder(file).Encode(config); err != nil {
		_ = file.Close()
		return fmt.Errorf("while encoding JSON configuration: %w", err)
	}

	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("while syncing config file %s: %w", ConfigTempFileName, err)
	}

	if err := file.Close(); err != nil {
		return fmt.Errorf("while closing config file %s: %w", ConfigTempFileName, err)
	}

	if err := fs.Rename(ConfigTempFileName, ConfigFileName); err != nil {
		return fmt.Errorf("while renaming config file %s to %s: %w", ConfigTempFileName, ConfigFileName, err)
	}

	return nil
}
