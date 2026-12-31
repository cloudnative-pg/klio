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
	"fmt"
	"os"
	"os/exec"
	"path"

	"github.com/cloudnative-pg/machinery/pkg/log"
)

// GCSRepoOpts contains options for GCS Kopia repository operations.
type GCSRepoOpts struct {
	CommonRepoOpts

	// BucketName is the name of the GCS bucket where the repository is stored.
	BucketName string

	// Prefix is the path prefix within the bucket where repository data is stored.
	Prefix string

	// KeyFile is the path to a service account key file. When empty, Kopia
	// looks up the Application Default Credentials, which include the
	// identity attached to the pod.
	KeyFile string
}

// InitializeGCS initializes a new Kopia repository on Google Cloud Storage.
func InitializeGCS(ctx context.Context, opts GCSRepoOpts) error {
	contextLogger := log.FromContext(ctx)

	args := buildInitializeGCSArgs(opts)

	kopiaRepositoryInitialize := exec.CommandContext(ctx, opts.KopiaBinary, args...) //nolint:gosec
	kopiaRepositoryInitialize.Env = append(os.Environ(), getCommonGCSEnv(opts)...)

	contextLogger.Info("Kopia repository initialize", "args", kopiaRepositoryInitialize.Args)
	if err := RunWithLogCapture(ctx, kopiaRepositoryInitialize, nil); err != nil {
		return fmt.Errorf("while creating Kopia repository: %w", err)
	}

	return nil
}

// ConnectGCS connects to an existing Kopia repository on Google Cloud Storage.
func ConnectGCS(ctx context.Context, configFileName string, opts GCSRepoOpts) error {
	contextLogger := log.FromContext(ctx)

	args := buildConnectGCSArgs(configFileName, opts)

	kopiaRepositoryConnect := exec.CommandContext(ctx, opts.KopiaBinary, args...) //nolint:gosec
	kopiaRepositoryConnect.Env = append(os.Environ(), getCommonGCSEnv(opts)...)

	contextLogger.Info("Kopia repository connect", "args", kopiaRepositoryConnect.Args)
	if err := RunWithLogCapture(ctx, kopiaRepositoryConnect, nil); err != nil {
		return fmt.Errorf("while connecting to Kopia repository: %w", err)
	}

	return nil
}

// buildInitializeGCSArgs builds the argument list for the `kopia repository create gcs` command.
func buildInitializeGCSArgs(opts GCSRepoOpts) []string {
	args := []string{"repository", "create", "gcs", "--create-only"}

	return append(args, getCommonGCSArgs(opts)...)
}

// buildConnectGCSArgs builds the argument list for the `kopia repository connect gcs` command.
func buildConnectGCSArgs(configFileName string, opts GCSRepoOpts) []string {
	args := []string{
		"repository", "connect", "gcs",
		"--config-file=" + configFileName,
		"--override-username=klio",
		"--override-hostname=klio",
	}

	if opts.PersistCredentials {
		args = append(args, "--persist-credentials")
	}

	if opts.ReadOnly {
		args = append(args, "--readonly")
	}

	return append(args, getCommonGCSArgs(opts)...)
}

func getCommonGCSArgs(opts GCSRepoOpts) []string {
	args := []string{
		"--bucket=" + opts.BucketName,
		"--cache-directory=" + opts.CacheDirectory,
		"--prefix=" + path.Join(opts.Prefix, "base") + "/",
		"--disable-file-logging",
	}

	// The config file keeps the path of the key file, not its content: the
	// later Kopia commands read the key from there. Without a key file Kopia
	// looks up the Application Default Credentials on its own.
	if opts.KeyFile != "" {
		args = append(args, "--credentials-file="+opts.KeyFile)
	}

	return args
}

func getCommonGCSEnv(opts GCSRepoOpts) []string {
	return []string{
		"KOPIA_LOG_DIR=" + opts.CacheDirectory,
		"KOPIA_PASSWORD=" + opts.EncryptionPassword,
		"KOPIA_CHECK_FOR_UPDATES=false",
	}
}
