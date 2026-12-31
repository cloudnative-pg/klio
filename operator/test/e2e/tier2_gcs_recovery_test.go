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
	"fmt"
	"testing"
	"time"

	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cnpgv1 "github.com/cloudnative-pg/api/pkg/api/v1"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/e2e-framework/klient/k8s/resources"
	"sigs.k8s.io/e2e-framework/klient/wait"
	"sigs.k8s.io/e2e-framework/pkg/envconf"

	kliov1alpha1 "github.com/cloudnative-pg/klio/operator/api/v1alpha1"
	"github.com/cloudnative-pg/klio/operator/test/klio/testconfig"
	machineryConditions "github.com/cloudnative-pg/klio/operator/test/machinery/pkg/conditions"
	machineryFeatures "github.com/cloudnative-pg/klio/operator/test/machinery/pkg/features"
	"github.com/cloudnative-pg/klio/operator/test/machinery/pkg/namespaces"
	"github.com/cloudnative-pg/klio/operator/test/utils/conditions"
	"github.com/cloudnative-pg/klio/operator/test/utils/templates/fakegcs"
	"github.com/cloudnative-pg/klio/operator/test/utils/templates/klio"
)

const (
	// tier2GCSResourceName is the name of the GCS emulator resources.
	tier2GCSResourceName = "fake-gcs"

	// tier2GCSPrefix is the path of the Klio objects in the GCS bucket.
	tier2GCSPrefix = "tier2"
)

// tier2GCSRecoveryScenario contains the resources needed to test a tier2
// stored on Google Cloud Storage: a cluster is backed up to a Klio server
// relaying to GCS, and is then recovered reading tier2 only.
type tier2GCSRecoveryScenario struct {
	name string

	// res are the resources that do not depend on the storage backend.
	res *tier2ScenarioResources

	// GCS emulator
	gcsService    *corev1.Service
	gcsDeployment *appsv1.Deployment

	// Klio Server with tier2
	klioServer *kliov1alpha1.Server

	// recoveryPluginConfig is the plugin configuration of the recovery
	// cluster, which reads tier2 through the same server.
	recoveryPluginConfig *kliov1alpha1.PluginConfiguration

	sourcePrimaryPod corev1.Pod
}

// Setup deploys the GCS emulator, the Klio server relaying to it, and the
// source cluster.
func (s *tier2GCSRecoveryScenario) Setup(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
) context.Context {
	t.Helper()

	t.Logf("Creating resources for tier2 on GCS recovery feature: %s", s.name)
	r, err := resources.New(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create resources client")

	createNamespace(ctx, t, r, s.res.Namespace)

	t.Logf("Deploying the GCS emulator...")
	require.NoError(t, r.Create(ctx, s.gcsService), "failed to create the GCS emulator service")
	require.NoError(t, r.Create(ctx, s.gcsDeployment), "failed to create the GCS emulator deployment")

	t.Logf("Preparing Klio Server certificates...")
	require.NoError(t, r.Create(ctx, s.res.Issuer), "failed to create issuer")
	err = wait.For(
		conditions.IssuerIsReady(r, s.res.Issuer),
		wait.WithTimeout(1*time.Minute),
		wait.WithInterval(5*time.Second),
	)
	require.NoError(t, err, "issuer not ready")

	require.NoError(t, r.Create(ctx, s.res.CACertificate), "failed to create CA certificate")
	require.NoError(t, r.Create(ctx, s.res.CAIssuer), "failed to create CA issuer")
	err = wait.For(
		conditions.CertificateIsReady(r, s.res.CACertificate),
		wait.WithTimeout(1*time.Minute),
		wait.WithInterval(5*time.Second),
	)
	require.NoError(t, err, "CA certificate not ready")

	require.NoError(t, r.Create(ctx, s.res.ServerCertificate), "failed to create server certificate")
	require.NoError(t, r.Create(ctx, s.res.UserCertificate), "failed to create user certificate")
	for _, certificate := range []*certmanagerv1.Certificate{s.res.ServerCertificate, s.res.UserCertificate} {
		err = wait.For(
			conditions.CertificateIsReady(r, certificate),
			wait.WithTimeout(1*time.Minute),
			wait.WithInterval(5*time.Second),
		)
		require.NoError(t, err, "certificate %s not ready", certificate.Name)
	}

	require.NoError(t, r.Create(ctx, s.res.EncryptionSecret), "failed to create encryption secret")
	require.NoError(t, r.Create(ctx, s.res.IdentitySecret), "failed to create identity secret")

	// The server creates its tier2 repositories when it starts, so the
	// bucket has to be there
	t.Logf("Waiting for the GCS emulator to be ready...")
	err = wait.For(
		conditions.DeploymentIsReady(r, s.gcsDeployment),
		wait.WithTimeout(2*time.Minute),
		wait.WithInterval(5*time.Second),
	)
	require.NoError(t, err, "GCS emulator not ready")

	t.Logf("Deploying Klio Server with tier2 on GCS...")
	require.NoError(t, r.Create(ctx, s.klioServer), "failed to create Klio server")
	err = wait.For(
		conditions.KlioServerIsReady(r, s.klioServer),
		wait.WithTimeout(4*time.Minute),
		wait.WithInterval(10*time.Second),
	)
	require.NoError(t, err, "Klio server not ready")

	t.Logf("Deploying source CNPG cluster...")
	require.NoError(t, r.Create(ctx, s.res.KlioPluginConfigurationSource),
		"failed to create Klio plugin configuration for source cluster")
	require.NoError(t, r.Create(ctx, s.res.CNPGCluster), "failed to create CNPG source cluster")
	err = wait.For(
		machineryConditions.ClusterIsReady(r, s.res.CNPGCluster),
		wait.WithTimeout(4*time.Minute),
		wait.WithInterval(10*time.Second),
	)
	require.NoError(t, err, "source cluster not ready")

	require.NoError(
		t,
		r.Get(ctx, s.res.CNPGCluster.Status.CurrentPrimary, s.res.Namespace.Name, &s.sourcePrimaryPod),
		"failed to get the current primary pod",
	)

	t.Logf("All resources created and ready for tier2 on GCS recovery feature: %s", s.name)

	return ctx
}

// Teardown deletes all resources.
func (s *tier2GCSRecoveryScenario) Teardown(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
) context.Context {
	t.Helper()

	t.Logf("Tearing down resources for tier2 on GCS recovery feature: %s", s.name)
	r, err := resources.New(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create resources client")
	namespaces.DumpNamespaceOnFailure(ctx, t, r, testCfg.LogDir, s.res.Namespace.Name, testconfig.DumpedKinds())
	require.NoError(t, r.Delete(ctx, s.res.Namespace), "failed to delete namespace")
	t.Logf("Resources torn down for tier2 on GCS recovery feature: %s", s.name)

	return ctx
}

// enableRecoveryFromTier2 waits for the backup, and with it the WAL files it
// needs, to be relayed to GCS. It then creates the plugin configuration of the
// recovery cluster, which reads tier2 only.
func (s *tier2GCSRecoveryScenario) enableRecoveryFromTier2(
	ctx context.Context,
	_ *cnpgv1.Cluster,
	r *resources.Resources,
) error {
	err := waitForTier2Backups(r, s.res.Namespace.Name, s.klioServer.Name, s.sourcePrimaryPod.Name, 1)
	if err != nil {
		return err
	}

	if err := r.Create(ctx, s.recoveryPluginConfig); err != nil {
		return fmt.Errorf("failed to create recovery plugin configuration: %w", err)
	}

	return nil
}

// newTier2GCSRecoveryScenario builds the resources of the tier2 on GCS
// recovery scenario.
func newTier2GCSRecoveryScenario(name, namespace string) *tier2GCSRecoveryScenario {
	res := buildTier2ScenarioResources(namespace, 1)

	// The server relays to GCS
	klioServer := klio.GetServerWithTier2OnGCSObject(
		tier2KlioServerName,
		namespace,
		klio.ServerWithTier2OnGCSTemplateOptions{
			Image:              testCfg.ServerImage,
			StorageClass:       testCfg.StorageClass,
			TLSSecretName:      res.ServerCertificate.Spec.SecretName,
			ClientCASecretName: res.CACertificate.Spec.SecretName,
			Encryption:         res.Encryption,
			GCS: klio.Tier2GCSOptions{
				BucketName:   fakegcs.BucketName,
				Prefix:       tier2GCSPrefix,
				EmulatorHost: fakegcs.GetEmulatorHost(tier2GCSResourceName, namespace),
			},
		},
	)

	// The recovery cluster reads the tier2 of the same server, and nothing
	// else
	recoveryPluginConfig := newTier2RecoveryPluginConfig(
		namespace, res.ServerCertificate, res.CACertificate, res.UserCertificate)

	return &tier2GCSRecoveryScenario{
		name:                 name,
		res:                  res,
		gcsService:           fakegcs.GetService(tier2GCSResourceName, namespace),
		gcsDeployment:        fakegcs.GetDeployment(tier2GCSResourceName, namespace, fakegcs.BucketName),
		klioServer:           klioServer,
		recoveryPluginConfig: recoveryPluginConfig,
	}
}

// RecoverClusterFromTier2OnGCS returns a RecoveryFeature for a tier2 stored on
// Google Cloud Storage: a base backup and its WAL files are relayed to a GCS
// emulator, and a new cluster is recovered from there.
func RecoverClusterFromTier2OnGCS(namespace string) *machineryFeatures.RecoveryFeature {
	const name = "RecoverClusterFromTier2OnGCS"

	scenario := newTier2GCSRecoveryScenario(name, namespace)

	return machineryFeatures.NewRecoveryFeature(machineryFeatures.RecoveryFeatureConfig{
		Name:             name,
		Setup:            scenario.Setup,
		Teardown:         scenario.Teardown,
		SourcePrimaryPod: &scenario.sourcePrimaryPod,
		Backup:           scenario.res.Backup,
		RecoveryCluster:  scenario.res.RecoveryCluster,
		MutateRecoveryCluster: []machineryFeatures.RecoveryClusterMutateFunc{
			scenario.enableRecoveryFromTier2,
		},
		BackupTimeout: 5 * time.Minute,
	})
}
