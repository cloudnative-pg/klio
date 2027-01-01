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

package config

import (
	"errors"
	"regexp"
)

var (
	clusterNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

	errEmptyClusterName   = errors.New("cluster_name is empty")
	errInvalidClusterName = errors.New(
		"cluster_name must start with an ASCII letter or digit and contain only ASCII letters, digits, '.', '_' or '-'",
	)
)

// ValidateClusterName checks that the name identifies a single WAL repository
// directory. Keep this in sync with PluginConfigurationSpec.ClusterName.
func ValidateClusterName(name string) error {
	if name == "" {
		return errEmptyClusterName
	}

	if !clusterNameRE.MatchString(name) {
		return errInvalidClusterName
	}

	return nil
}
