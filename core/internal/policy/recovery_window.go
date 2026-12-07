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
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/cloudnative-pg/klio/core/internal/client/klioclient"
)

// RecoveryWindowPolicy keeps every backup needed to recover to any point in
// time within the last Days days: the backups completed within the window,
// plus the newest one completed before it. Zero Days keeps every backup.
type RecoveryWindowPolicy struct {
	// Days is the length of the recovery window.
	Days int
}

// Evaluate implements Policy.
func (p *RecoveryWindowPolicy) Evaluate(backupList klioclient.BackupList) klioclient.BackupList {
	if p.Days <= 0 {
		return backupList
	}

	backupList = slices.Clone(backupList)

	windowStart := time.Now().UTC().AddDate(0, 0, -p.Days).Unix()

	// The window is about when a backup completed: order by StoppedAt, as
	// overlapping backups can complete in a different order than they started.
	slices.SortFunc(backupList, func(a, b klioclient.BackupMetadata) int {
		return cmp.Compare(a.StoppedAt, b.StoppedAt)
	})

	// The newest backup completed before the window start is the base for
	// recovering to the window start: everything older can go.
	first := 0
	for i, b := range backupList {
		if b.StoppedAt < windowStart {
			first = i
		}
	}

	return backupList[first:]
}

// String implements fmt.Stringer.
func (p *RecoveryWindowPolicy) String() string {
	return fmt.Sprintf("recoveryWindowDays=%d", p.Days)
}
