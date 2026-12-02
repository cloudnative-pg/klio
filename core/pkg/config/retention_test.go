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
	"testing"
	"time"
)

func TestParseRecoveryWindow(t *testing.T) {
	day := 24 * time.Hour

	valid := map[string]time.Duration{
		"1d":  day,
		"7d":  7 * day,
		"2w":  14 * day,
		"1m":  31 * day,
		"12m": 372 * day,
	}
	for window, want := range valid {
		got, err := ParseRecoveryWindow(window)
		if err != nil {
			t.Errorf("ParseRecoveryWindow(%q) error = %v", window, err)
		}
		if got != want {
			t.Errorf("ParseRecoveryWindow(%q) = %v, want %v", window, got, want)
		}
	}

	invalid := []string{"", "0d", "07d", "7", "d", "7h", "7D", "1w2d", "-1d", " 7d", "99999999999d", "999999d"}
	for _, window := range invalid {
		if _, err := ParseRecoveryWindow(window); !errors.Is(err, ErrInvalidRecoveryWindow) {
			t.Errorf("ParseRecoveryWindow(%q) error = %v, want %v", window, err, ErrInvalidRecoveryWindow)
		}
	}
}

func TestRetentionPolicyValidate(t *testing.T) {
	latest := int32(3)

	tests := []struct {
		name   string
		policy *RetentionPolicy
		want   error
	}{
		{name: "nil", policy: nil},
		{name: "empty", policy: &RetentionPolicy{}},
		{name: "latest", policy: &RetentionPolicy{Latest: &latest}},
		{name: "recovery window", policy: &RetentionPolicy{RecoveryWindow: "30d"}},
		{
			name:   "malformed recovery window",
			policy: &RetentionPolicy{RecoveryWindow: "30x"},
			want:   ErrInvalidRecoveryWindow,
		},
		{
			name:   "latest and recovery window",
			policy: &RetentionPolicy{Latest: &latest, RecoveryWindow: "30d"},
			want:   ErrConflictingRetentionPolicy,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.policy.Validate()
			if tt.want == nil && err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Fatalf("Validate() error = %v, want %v", err, tt.want)
			}
		})
	}
}
