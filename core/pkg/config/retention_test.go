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
	"math"
	"testing"
)

func TestRetentionPolicyValidate(t *testing.T) {
	latest := int32(3)

	tests := []struct {
		name   string
		policy *RetentionPolicy
		want   error
	}{
		{name: "nil", policy: nil},
		{name: "empty", policy: &RetentionPolicy{}},
		{name: "latest zero", policy: &RetentionPolicy{Latest: new(int32(0))}},
		{name: "latest", policy: &RetentionPolicy{Latest: &latest}},
		{
			name:   "negative latest",
			policy: &RetentionPolicy{Latest: new(int32(-1))},
			want:   ErrInvalidRetentionLatest,
		},
		{name: "one day", policy: &RetentionPolicy{RecoveryWindowDays: new(int32(1))}},
		{name: "longest window", policy: &RetentionPolicy{RecoveryWindowDays: new(int32(math.MaxInt32))}},
		{
			name:   "zero days",
			policy: &RetentionPolicy{RecoveryWindowDays: new(int32(0))},
			want:   ErrInvalidRecoveryWindow,
		},
		{
			name:   "negative days",
			policy: &RetentionPolicy{RecoveryWindowDays: new(int32(-1))},
			want:   ErrInvalidRecoveryWindow,
		},
		{
			name:   "latest and recovery window",
			policy: &RetentionPolicy{Latest: &latest, RecoveryWindowDays: new(int32(30))},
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
