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
	"testing"
	"time"

	"github.com/cloudnative-pg/klio/core/internal/client/klioclient"
)

func TestLatestPolicyKeepsTheMostRecentlyCompleted(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	// a started first but completed last: it is the latest backup.
	backups := klioclient.BackupList{
		{Name: "a", StartedAt: now.Add(-30 * time.Hour).Unix(), StoppedAt: now.Add(-2 * time.Hour).Unix()},
		{Name: "b", StartedAt: now.Add(-29 * time.Hour).Unix(), StoppedAt: now.Add(-28 * time.Hour).Unix()},
	}

	got := (&LatestPolicy{Count: 1}).Evaluate(backups)
	if len(got) != 1 || got[0].Name != "a" {
		t.Fatalf("Evaluate() = %v, want [a]", got)
	}
}

func TestLatestPolicyString(t *testing.T) {
	if got := (&LatestPolicy{Count: 3}).String(); got != "latest=3" {
		t.Errorf("LatestPolicy.String() = %q", got)
	}
}
