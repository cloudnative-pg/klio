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

// RetentionPolicy defines which backups we should keep. Latest and
// RecoveryWindowDays are mutually exclusive.
type RetentionPolicy struct {
	// Latest is the number of latest backups to keep. Zero disables
	// retention: every backup is kept, the same as leaving this policy unset.
	Latest *int32 `json:"latest,omitempty" mapstructure:"latest"`

	// RecoveryWindowDays keeps the backups needed to recover to any point in
	// time within this many days.
	RecoveryWindowDays *int32 `json:"recovery_window_days,omitempty" mapstructure:"recovery_window_days"`
}
