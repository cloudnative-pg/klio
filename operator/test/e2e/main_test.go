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
	"context"
	"log"
	"testing"

	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	"github.com/cloudnative-pg/cloudnative-pg/tests/utils/sternmultitailer"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/e2e-framework/pkg/envconf"

	kliov1alpha1 "github.com/cloudnative-pg/klio/operator/api/v1alpha1"
	"github.com/cloudnative-pg/klio/operator/test/klio/testconfig"
	"github.com/cloudnative-pg/klio/operator/test/machinery/pkg/runner"
)

//nolint:gochecknoglobals // testCfg is a global variable that holds the test configuration loaded in TestMain.
var testCfg *testconfig.Config

func TestMain(m *testing.M) {
	var err error
	testCfg, err = testconfig.Load()
	if err != nil {
		log.Fatalf("failed to load test config: %s", err)
	}

	var sternCancel context.CancelFunc
	var sternDoneChs []chan struct{}

	runner.RegisterFeature(BackupFromPrimary(envconf.RandomName("backup-from-primary", 32)))
	runner.RegisterFeature(BackupFromStandby(envconf.RandomName("backup-from-standby", 32)))
	runner.RegisterFeature(BackupFromReplicaCluster(envconf.RandomName("backup-from-replica-cluster", 32)))
	runner.RegisterFeature(Tier1ServerSideMaintenance(envconf.RandomName("tier1-maintenance", 32)))
	runner.RegisterFeature(RecoverClusterFromBackupID(envconf.RandomName("recovery-from-backup-id", 32)))
	runner.RegisterFeature(RecoverClusterFromLatestBackup(envconf.RandomName("recovery-from-latest-backup", 32)))
	runner.RegisterFeature(RecoverReplicaCluster(envconf.RandomName("recovery-replica-cluster", 32)))
	runner.RegisterFeature(RecoverClusterWithTablespaces(envconf.RandomName("recovery-tablespace", 32)))
	runner.RegisterFeature(RecoverClusterFromPitr(envconf.RandomName("recovery-from-pitr", 32)))
	runner.RegisterFeature(RecoverClusterFromTier2OnS3(envconf.RandomName("recovery-from-tier2", 32)))
	runner.RegisterFeature(RecoverClusterFromTier2Pitr(envconf.RandomName("recovery-from-tier2-pitr", 32)))
	runner.RegisterFeature(RecoverClusterFromTier2OnGCS(envconf.RandomName("recovery-from-tier2-gcs", 32)))
	runner.RegisterFeature(PluginConfigurationUpdate(envconf.RandomName("plugin-config-update", 32)))
	runner.RegisterFeature(LatestRetention(envconf.RandomName("latest-retention", 32)))
	runner.RegisterFeature(RelayTighterTier2Retention(envconf.RandomName("relay-retention", 32)))
	runner.RegisterFeature(RecoveryWindowRetention(envconf.RandomName("recovery-window-retention", 32)))
	runner.RegisterFeature(IncompleteBackup(envconf.RandomName("incomplete-backup", 32)))
	runner.RegisterFeature(Compression(envconf.RandomName("compression", 32)))
	runner.RegisterFeature(WALRetentionQueueAwareness(envconf.RandomName("wal-retention-queue", 32)))
	runner.RegisterFeature(ServerTierReconfiguration(envconf.RandomName("server-reconfig", 32)))
	runner.RegisterFeature(PVCResize(envconf.RandomName("pvc-resize", 32)))
	runner.RegisterFeature(OTELMetricsAndTraces(envconf.RandomName("otel", 32)))
	runner.RegisterFeature(
		OperatorOTELMetrics(
			envconf.RandomName("operator-otel", 32), testCfg.OperatorNamespace,
			testCfg.OperatorAppLabel, testCfg.OperatorSubscription),
		runner.WithSerialExecution(),
	)
	runner.RegisterFeature(MissingPluginConfiguration(envconf.RandomName("missing-plugin-config", 32)))

	runner.RegisterSetup(
		func(ctx context.Context, config *envconf.Config) (context.Context, error) {
			if err := certmanagerv1.AddToScheme(config.Client().Resources().GetScheme()); err != nil {
				return ctx, err
			}
			if err := kliov1alpha1.AddToScheme(config.Client().Resources().GetScheme()); err != nil {
				return ctx, err
			}

			logDir := testCfg.LogDir
			client, err := kubernetes.NewForConfig(config.Client().RESTConfig())
			if err != nil {
				return ctx, err
			}

			// Disable linter and SonarQube: cancel is stored in sternCancel and called in teardown
			var sternCtx context.Context
			sternCtx, sternCancel = context.WithCancel(ctx) //nolint:gosec
			// klio.cnpg.io/klio-server is set to the Server's name, so any Klio
			// server pod (whatever the server is called) is matched by its mere
			// presence rather than a fixed label value.
			klioServerRequirement, err := labels.NewRequirement(
				"klio.cnpg.io/klio-server", selection.Exists, nil)
			if err != nil {
				return ctx, err
			}

			labelSelectors := []labels.Selector{
				labels.SelectorFromSet(labels.Set{"app.kubernetes.io/name": "klio"}),
				labels.SelectorFromSet(labels.Set{"app.kubernetes.io/name": "cloudnative-pg"}),
				labels.SelectorFromSet(labels.Set{"app.kubernetes.io/name": "postgresql"}),
				labels.SelectorFromSet(labels.Set{"app.kubernetes.io/instance": "rustfs"}),
				labels.SelectorFromSet(labels.Set{"batch.kubernetes.io/job-name": "rustfs"}),
				labels.SelectorFromSet(labels.Set{"app.kubernetes.io/instance": tier2GCSResourceName}),
				labels.NewSelector().Add(*klioServerRequirement),
			}
			for _, ls := range labelSelectors {
				sternDoneChs = append(sternDoneChs,
					sternmultitailer.StreamLogs(sternCtx, client, ls, logDir))
			}

			return ctx, nil
		},
	)
	runner.RegisterTeardown(
		func(ctx context.Context, _ *envconf.Config) (context.Context, error) {
			sternCancel()
			for _, ch := range sternDoneChs {
				<-ch
			}

			return ctx, nil
		},
	)

	runner.RunMain(m)
}

func TestFeatures(t *testing.T) {
	runner.RunAllFeatures(t)
}
