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

package e2e

import (
	"time"

	machineryFeatures "github.com/cloudnative-pg/klio/operator/test/machinery/pkg/features"
)

// NewTier2PitrFeatureConfig creates a new tier2 PITR feature configuration.
// It reuses machinery's PitrFeature and injects tier2-specific logic via MutateRecoveryCluster.
//
// The tier 2 of this test is stored on S3 (RustFS), but the backend is not
// what it checks: it checks point-in-time recovery from tier 2. How each
// backend stores and serves the data is covered by the per-backend recovery
// tests (e.g. RecoverClusterFromTier2OnS3 and RecoverClusterFromTier2OnGCS).
func NewTier2PitrFeatureConfig(
	name string, instances int, namespace string,
) machineryFeatures.RecoveryFeatureConfig {
	scenario := newTier2S3RecoveryScenario(name, namespace, instances)

	// Use machinery's PitrFeature with tier2-specific mutator
	return machineryFeatures.RecoveryFeatureConfig{
		Name:             name,
		Setup:            scenario.Setup,
		Teardown:         scenario.Teardown,
		SourcePrimaryPod: &scenario.sourcePrimaryPod,
		Backup:           scenario.res.Backup,
		RecoveryCluster:  scenario.res.RecoveryCluster,
		// Inject tier2-specific logic: wait for tier2 replication + deploy recovery server
		MutateRecoveryCluster: []machineryFeatures.RecoveryClusterMutateFunc{scenario.deployRecoveryServer},
		BackupTimeout:         5 * time.Minute,
	}
}

// RecoverClusterFromTier2Pitr returns a PitrFeature for tier2 PITR recovery testing.
// It reuses machinery's PitrFeature which handles all PITR logic (backup, insert data,
// capture timestamp, drop data, set recovery target, recover, verify).
// The tier2-specific part (wait for tier2 replication + deploy recovery server) is
// injected via MutateRecoveryCluster.
func RecoverClusterFromTier2Pitr(namespace string) *machineryFeatures.PitrFeature {
	return machineryFeatures.NewPitrFeature(
		NewTier2PitrFeatureConfig("RecoverClusterFromTier2Pitr", 1, namespace))
}
