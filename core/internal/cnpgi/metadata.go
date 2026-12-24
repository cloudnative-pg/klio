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

import "github.com/cloudnative-pg/cnpg-i/pkg/identity"

// PluginName is the name of this plugin, which is also the name of its
// Unix socket in the plugin path.
const PluginName = "klio.cnpg.io"

// data is the metadata of this plugin.
var data = identity.GetPluginMetadataResponse{ //nolint:gochecknoglobals
	Name:          PluginName,
	Version:       "0.1.2", // x-release-please-version
	DisplayName:   "Klio",
	ProjectUrl:    "https://cloudnative-pg.io/klio",
	RepositoryUrl: "https://github.com/cloudnative-pg/klio",
	License:       "Apache-2.0",
	LicenseUrl:    "https://github.com/cloudnative-pg/klio/blob/main/LICENSE",
	Maturity:      "stable",
}
