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
	"fmt"
	"slices"

	"github.com/cloudnative-pg/klio/core/internal/client/klioclient"
)

// LatestPolicy keeps the Count most recently completed backups. Count == 0
// disables retention: every backup is kept, the same as having no policy at
// all.
type LatestPolicy struct {
	Count int
}

// Evaluate implements Policy.
func (p *LatestPolicy) Evaluate(backupList klioclient.BackupList) klioclient.BackupList {
	if p.Count == 0 {
		return backupList
	}

	backupList = slices.Clone(backupList)

	backupList.SortByCompletionTime()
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
