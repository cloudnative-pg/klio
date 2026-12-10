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
	"fmt"
)

var (
	// ErrInvalidRetentionLatest is returned when a retention policy asks to
	// keep a negative number of backups.
	ErrInvalidRetentionLatest = errors.New("invalid latest: must be greater than or equal to 0")

	// ErrInvalidRecoveryWindow is returned for a recovery window shorter than
	// one day.
	ErrInvalidRecoveryWindow = errors.New("invalid recovery window: must be at least 1 day")

	// ErrConflictingRetentionPolicy is returned when a retention policy sets
	// both latest and recoveryWindowDays.
	ErrConflictingRetentionPolicy = errors.New("latest and recoveryWindowDays are mutually exclusive")
)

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

// Validate checks that the policy sets at most one strategy and that its
// value is in range. A nil policy is valid.
func (p *RetentionPolicy) Validate() error {
	if p == nil {
		return nil
	}

	if p.Latest != nil && p.RecoveryWindowDays != nil {
		return ErrConflictingRetentionPolicy
	}

	if p.Latest != nil {
		return ValidateLatest(*p.Latest)
	}

	if p.RecoveryWindowDays != nil {
		return ValidateRecoveryWindowDays(*p.RecoveryWindowDays)
	}

	return nil
}

// ValidateLatest checks that a latest backup count is non-negative.
func ValidateLatest(latest int32) error {
	if latest < 0 {
		return fmt.Errorf("%w: got %d", ErrInvalidRetentionLatest, latest)
	}

	return nil
}

// ValidateRecoveryWindowDays checks that a recovery window is at least one
// day.
func ValidateRecoveryWindowDays(days int32) error {
	if days < 1 {
		return fmt.Errorf("%w: got %d", ErrInvalidRecoveryWindow, days)
	}

	return nil
}
