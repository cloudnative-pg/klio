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
	"math"
	"regexp"
	"strconv"
	"time"
)

var (
	// ErrInvalidRecoveryWindow is returned for a recovery window that does
	// not match the `<number><d|w|m>` format.
	ErrInvalidRecoveryWindow = errors.New("invalid recovery window: must be a positive integer followed by d, w or m")

	// ErrConflictingRetentionPolicy is returned when a retention policy sets
	// both latest and recoveryWindow.
	ErrConflictingRetentionPolicy = errors.New("latest and recoveryWindow are mutually exclusive")
)

// recoveryWindowPattern is the recovery window format: a positive integer
// followed by a unit.
var recoveryWindowPattern = regexp.MustCompile(`^([1-9][0-9]*)([dwm])$`)

// RetentionPolicy defines which backups we should keep. Latest and
// RecoveryWindow are mutually exclusive.
type RetentionPolicy struct {
	// Latest is the number of latest backups to keep. Zero disables
	// retention: every backup is kept, the same as leaving this policy unset.
	Latest *int32 `json:"latest,omitempty" mapstructure:"latest"`

	// RecoveryWindow keeps the backups needed to recover to any point in
	// time within this window, e.g. "7d". The unit is d (days), w (weeks) or
	// m (months of 31 days).
	RecoveryWindow string `json:"recovery_window,omitempty" mapstructure:"recovery_window"`
}

// Validate checks that the policy sets at most one strategy and that the
// recovery window is well formed. A nil policy is valid.
func (p *RetentionPolicy) Validate() error {
	if p == nil {
		return nil
	}

	if p.Latest != nil && p.RecoveryWindow != "" {
		return ErrConflictingRetentionPolicy
	}

	if p.RecoveryWindow != "" {
		if _, err := ParseRecoveryWindow(p.RecoveryWindow); err != nil {
			return err
		}
	}

	return nil
}

// ParseRecoveryWindow converts a recovery window such as "7d" into a
// duration. A month is 31 days.
func ParseRecoveryWindow(window string) (time.Duration, error) {
	const day = 24 * time.Hour

	matches := recoveryWindowPattern.FindStringSubmatch(window)
	if matches == nil {
		return 0, fmt.Errorf("%w: %q", ErrInvalidRecoveryWindow, window)
	}

	unit := map[string]time.Duration{"d": day, "w": 7 * day, "m": 31 * day}[matches[2]]

	// Reject values that would overflow time.Duration (about 292 years).
	value, err := strconv.ParseInt(matches[1], 10, 64)
	if err != nil || value > int64(math.MaxInt64/unit) {
		return 0, fmt.Errorf("%w: %q", ErrInvalidRecoveryWindow, window)
	}

	return time.Duration(value) * unit, nil
}
