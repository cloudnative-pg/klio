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

import "errors"

// Tier2Backend identifies the storage backend used by tier 2.
type Tier2Backend string

// Tier2BackendS3 is the Amazon S3 (or S3-compatible) tier 2 backend.
const Tier2BackendS3 Tier2Backend = "s3"

// ErrUnsupportedTier2Backend is returned when the selected tier 2 backend
// has no implementation for the requested operation.
var ErrUnsupportedTier2Backend = errors.New("unsupported tier2 backend")

// IsConfigured tells whether tier 2 has been configured and is enabled.
func (c *Tier2Config) IsConfigured() bool {
	return c.S3.Enabled
}

// Backend returns the storage backend selected for tier 2. S3 is the only
// backend available, so it is returned even when tier 2 is not configured:
// use IsConfigured to tell whether the tier is in use.
func (c *Tier2Config) Backend() Tier2Backend {
	return Tier2BackendS3
}
