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

// Tier2BackendGCS is the Google Cloud Storage tier 2 backend.
const Tier2BackendGCS Tier2Backend = "gcs"

// ErrUnsupportedTier2Backend is returned when the selected tier 2 backend
// has no implementation.
var ErrUnsupportedTier2Backend = errors.New("unsupported tier2 backend")

// ErrMultipleTier2Backends is returned when more than one tier 2 backend is
// enabled.
var ErrMultipleTier2Backends = errors.New(
	"invalid tier2 config: s3 and gcs cannot be enabled at the same time")

// IsConfigured tells whether tier 2 has been configured and is enabled.
func (c *Tier2Config) IsConfigured() bool {
	return c.S3.Enabled || c.GCS.Enabled
}

// Backend returns the storage backend selected for tier 2, and an error when
// more than one is enabled. S3 is returned when no backend is enabled: use
// IsConfigured to tell whether the tier is in use.
// TODO: Consider returning nil when no backend is enabled. This will require every caller to adapt.
func (c *Tier2Config) Backend() (Tier2Backend, error) {
	switch {
	case c.S3.Enabled && c.GCS.Enabled:
		return "", ErrMultipleTier2Backends
	case c.GCS.Enabled:
		return Tier2BackendGCS, nil
	default:
		return Tier2BackendS3, nil
	}
}
