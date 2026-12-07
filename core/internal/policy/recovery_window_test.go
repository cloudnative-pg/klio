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
	now := time.Now()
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
		days    int
		backups klioclient.BackupList
		want    []string
	}{
		{
			name:    "keeps the newest backup before the window and every backup inside it",
			days:    7,
			backups: klioclient.BackupList{backup("b1", 10*day), backup("b2", 8*day), backup("b3", 5*day), backup("b4", day)},
			want:    []string{"b2", "b3", "b4"},
		},
		{
			name:    "keeps every backup when all are inside the window",
			days:    7,
			backups: klioclient.BackupList{backup("b1", 3*day), backup("b2", 2*day)},
			want:    []string{"b1", "b2"},
		},
		{
			name:    "keeps only the newest backup when all are before the window",
			days:    7,
			backups: klioclient.BackupList{backup("b1", 30*day), backup("b2", 20*day), backup("b3", 10*day)},
			want:    []string{"b3"},
		},
		{
			name:    "sorts unordered input",
			days:    7,
			backups: klioclient.BackupList{backup("b3", day), backup("b1", 10*day), backup("b2", 8*day)},
			want:    []string{"b2", "b3"},
		},
		{
			name: "keeps a long backup that completed inside the window",
			days: 1,
			backups: klioclient.BackupList{
				{Name: "a", StartedAt: now.Add(-30 * time.Hour).Unix(), StoppedAt: now.Add(-2 * time.Hour).Unix()},
				{Name: "b", StartedAt: now.Add(-29 * time.Hour).Unix(), StoppedAt: now.Add(-28 * time.Hour).Unix()},
			},
			want: []string{"b", "a"},
		},
		{
			name: "keeps the backup that completed last before the window as base",
			days: 1,
			backups: klioclient.BackupList{
				{Name: "c", StartedAt: now.Add(-40 * time.Hour).Unix(), StoppedAt: now.Add(-26 * time.Hour).Unix()},
				{Name: "d", StartedAt: now.Add(-39 * time.Hour).Unix(), StoppedAt: now.Add(-38 * time.Hour).Unix()},
			},
			want: []string{"c"},
		},
		{
			name:    "zero days keeps every backup",
			days:    0,
			backups: klioclient.BackupList{backup("b1", 30*day), backup("b2", day)},
			want:    []string{"b1", "b2"},
		},
		{
			name:    "no backups",
			days:    7,
			backups: nil,
			want:    nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &RecoveryWindowPolicy{Days: tt.days}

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

func TestRecoveryWindowPolicyString(t *testing.T) {
	if got := (&RecoveryWindowPolicy{Days: 7}).String(); got != "recoveryWindowDays=7" {
		t.Errorf("RecoveryWindowPolicy.String() = %q", got)
	}
}
