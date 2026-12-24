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

package cnpgi

import (
	"github.com/spf13/cobra"

	"github.com/cloudnative-pg/klio/core/internal/cnpgi"
)

// healthcheckCmd checks that the CNPG-I plugin of this container accepts
// requests. It is meant to be used as the startup probe of the sidecar.
//
//nolint:gochecknoglobals
var healthcheckCmd = &cobra.Command{
	Use:    "healthcheck",
	Short:  "Checks that the CNPG-I plugin accepts requests",
	Hidden: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		pluginPath, _ := cmd.Flags().GetString(pluginPathFlag)

		return cnpgi.CheckHealth(cmd.Context(), pluginPath)
	},
}

//nolint:gochecknoinits
func init() {
	healthcheckCmd.Flags().String(
		pluginPathFlag,
		defaultPluginPath,
		pluginPathFlagUsage,
	)

	CnpgiCmd.AddCommand(healthcheckCmd)
}
