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

// Package policy implements the retention strategies the retention sweeper
// (internal/retention) evaluates a cluster's backups against.
package policy

import (
	"fmt"
	"time"

	"github.com/cloudnative-pg/klio/core/internal/client/klioclient"
)

// Policy decides which of a cluster's backups to keep.
type Policy interface {
	fmt.Stringer

	// Evaluate returns the subset of backupList that should be kept; the
	// rest are out of retention.
	Evaluate(backupList klioclient.BackupList) klioclient.BackupList
}

// LatestPolicy keeps the Count most recent backups. Count == 0 disables
// retention: every backup is kept, the same as having no policy at all.
type LatestPolicy struct {
	Count int
}

// Evaluate implements Policy.
func (p *LatestPolicy) Evaluate(backupList klioclient.BackupList) klioclient.BackupList {
	if p.Count == 0 {
		return backupList
	}

	backupList.SortByAscendingTime()
	// Keep only the latest 'Count' backups
	if len(backupList) > p.Count {
		backupList = backupList[len(backupList)-p.Count:]
	}

	return backupList
}

// String implements fmt.Stringer.
func (p *LatestPolicy) String() string {
	return fmt.Sprintf("latest=%d", p.Count)
}

// RecoveryWindowPolicy keeps every backup needed to recover to any point in
// time within the last Window: the backups completed within the window, plus
// the newest one completed before it. A zero Window keeps every backup.
type RecoveryWindowPolicy struct {
	// Window is the length of the recovery window.
	Window time.Duration

	// Name is the window as configured, e.g. "7d", for logging.
	Name string

	// Now returns the current time. Nil means time.Now.
	Now func() time.Time
}

// Evaluate implements Policy.
func (p *RecoveryWindowPolicy) Evaluate(backupList klioclient.BackupList) klioclient.BackupList {
	if p.Window <= 0 {
		return backupList
	}

	now := time.Now
	if p.Now != nil {
		now = p.Now
	}
	windowStart := now().Add(-p.Window).Unix()

	backupList.SortByAscendingTime()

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
	return "recoveryWindow=" + p.Name
}
