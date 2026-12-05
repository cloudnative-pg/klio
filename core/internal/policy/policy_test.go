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

package policy

import (
	"slices"
	"testing"
	"time"

	"github.com/cloudnative-pg/klio/core/internal/client/klioclient"
)

func TestRecoveryWindowPolicyEvaluate(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour

	// backup returns a backup that started an hour before it stopped,
	// stoppedAgo before now.
	backup := func(name string, stoppedAgo time.Duration) klioclient.BackupMetadata {
		stoppedAt := now.Add(-stoppedAgo)

		return klioclient.BackupMetadata{
			Name:      name,
			StartedAt: stoppedAt.Add(-time.Hour).Unix(),
			StoppedAt: stoppedAt.Unix(),
		}
	}

	tests := []struct {
		name    string
		window  time.Duration
		backups klioclient.BackupList
		want    []string
	}{
		{
			name:    "keeps the newest backup before the window and every backup inside it",
			window:  7 * day,
			backups: klioclient.BackupList{backup("b1", 10*day), backup("b2", 8*day), backup("b3", 5*day), backup("b4", day)},
			want:    []string{"b2", "b3", "b4"},
		},
		{
			name:    "keeps every backup when all are inside the window",
			window:  7 * day,
			backups: klioclient.BackupList{backup("b1", 3*day), backup("b2", 2*day)},
			want:    []string{"b1", "b2"},
		},
		{
			name:    "keeps only the newest backup when all are before the window",
			window:  7 * day,
			backups: klioclient.BackupList{backup("b1", 30*day), backup("b2", 20*day), backup("b3", 10*day)},
			want:    []string{"b3"},
		},
		{
			name:    "sorts unordered input",
			window:  7 * day,
			backups: klioclient.BackupList{backup("b3", day), backup("b1", 10*day), backup("b2", 8*day)},
			want:    []string{"b2", "b3"},
		},
		{
			name:    "a zero window keeps every backup",
			window:  0,
			backups: klioclient.BackupList{backup("b1", 30*day), backup("b2", day)},
			want:    []string{"b1", "b2"},
		},
		{
			name:    "no backups",
			window:  7 * day,
			backups: nil,
			want:    nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &RecoveryWindowPolicy{Window: tt.window, Now: func() time.Time { return now }}

			var got []string
			for _, b := range p.Evaluate(tt.backups) {
				got = append(got, b.Name)
			}

			if !slices.Equal(got, tt.want) {
				t.Fatalf("Evaluate() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPolicyString(t *testing.T) {
	if got := (&LatestPolicy{Count: 3}).String(); got != "latest=3" {
		t.Errorf("LatestPolicy.String() = %q", got)
	}

	if got := (&RecoveryWindowPolicy{Name: "7d"}).String(); got != "recoveryWindow=7d" {
		t.Errorf("RecoveryWindowPolicy.String() = %q", got)
	}
}
