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
	"testing"
	"time"

	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cnpgv1 "github.com/cloudnative-pg/api/pkg/api/v1"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/e2e-framework/klient/k8s/resources"
	"sigs.k8s.io/e2e-framework/klient/wait"
	"sigs.k8s.io/e2e-framework/pkg/envconf"

	kliov1alpha1 "github.com/cloudnative-pg/klio/operator/api/v1alpha1"
	"github.com/cloudnative-pg/klio/operator/test/klio/infra"
	"github.com/cloudnative-pg/klio/operator/test/klio/testconfig"
	machineryConditions "github.com/cloudnative-pg/klio/operator/test/machinery/pkg/conditions"
	machineryFeatures "github.com/cloudnative-pg/klio/operator/test/machinery/pkg/features"
	"github.com/cloudnative-pg/klio/operator/test/machinery/pkg/namespaces"
	"github.com/cloudnative-pg/klio/operator/test/utils/templates/klio"
	"github.com/cloudnative-pg/klio/operator/test/utils/templates/rustfs"
)

const (
	// Tier2 test RustFS resource names.
	tier2RustfsResourceName        = "rustfs"
	tier2RustfsSecretName          = tier2RustfsResourceName + "-secret"
	tier2RustfsConfigMapName       = tier2RustfsResourceName + "-config"
	tier2RustfsCreateBucketJobName = tier2RustfsResourceName

	// tier2S3Prefix is the path of the Klio objects in the S3 bucket.
	tier2S3Prefix = "tier2"
)

// tier2S3RecoveryScenario contains the resources needed to test a tier2
// stored on S3 (RustFS): a cluster is backed up to a Klio server relaying to
// S3, and is then recovered through a second, read-only Klio server reading
// the same tier2.
type tier2S3RecoveryScenario struct {
	name string

	// res are the resources that do not depend on the storage backend.
	res *tier2ScenarioResources

	// RustFS infrastructure
	rustfsSecret          *corev1.Secret
	rustfsConfigMap       *corev1.ConfigMap
	rustfsCertificate     *certmanagerv1.Certificate
	rustfsService         *corev1.Service
	rustfsDeployment      *appsv1.Deployment
	rustfsCreateBucketJob *batchv1.Job

	// Klio Server with tier2
	klioServer *kliov1alpha1.Server

	// Recovery resources (created in mutator, not in Setup)
	recovery *tier2RecoveryServerResources

	sourcePrimaryPod corev1.Pod
}

// Setup creates all resources except RecoverySource (which is created in the mutator).
func (s *tier2S3RecoveryScenario) Setup(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
) context.Context {
	t.Helper()

	t.Logf("Creating resources for tier2 recovery feature: %s", s.name)
	r, err := resources.New(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create resources client")

	// Create namespace
	createNamespace(ctx, t, r, s.res.Namespace)

	// Set scenario infra
	scenario := infra.Tier2{
		Issuer:                s.res.Issuer,
		RustfsSecret:          s.rustfsSecret,
		RustfsConfigMap:       s.rustfsConfigMap,
		RustfsCertificate:     s.rustfsCertificate,
		RustfsService:         s.rustfsService,
		RustfsDeployment:      s.rustfsDeployment,
		RustfsCreateBucketJob: s.rustfsCreateBucketJob,
		ServerCertificate:     s.res.ServerCertificate,
		CaCertificate:         s.res.CACertificate,
		CaIssuer:              s.res.CAIssuer,
		UserCertificate:       s.res.UserCertificate,
		EncryptionSecret:      s.res.EncryptionSecret,
		IdentitySecret:        s.res.IdentitySecret,
		KlioServer:            s.klioServer,
	}

	// Parallel setup of RustFS and Klio Server for Tier2 scenario
	scenario.ParallelSetup(ctx, t, r)

	// Deploy source CNPG cluster
	t.Logf("Deploying source CNPG cluster...")
	require.NoError(t, r.Create(ctx, s.res.KlioPluginConfigurationSource),
		"failed to create Klio plugin configuration for source cluster")
	require.NoError(t, r.Create(ctx, s.res.CNPGCluster), "failed to create CNPG source cluster")

	// Wait for source cluster to be ready
	t.Logf("Waiting for source cluster to be ready...")
	err = wait.For(
		machineryConditions.ClusterIsReady(r, s.res.CNPGCluster),
		wait.WithTimeout(4*time.Minute),
		wait.WithInterval(10*time.Second),
	)
	require.NoError(t, err, "source cluster not ready")

	// Get source primary pod
	require.NoError(
		t,
		r.Get(
			ctx,
			s.res.CNPGCluster.Status.CurrentPrimary,
			s.res.Namespace.Name,
			&s.sourcePrimaryPod,
		),
		"failed to get the current primary pod",
	)

	t.Logf("All resources created and ready for tier2 recovery feature: %s", s.name)
	t.Logf("NOTE: Second Klio Server will be created after backup reaches tier2 (during recovery setup)")

	return ctx
}

// Teardown deletes all resources.
func (s *tier2S3RecoveryScenario) Teardown(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
) context.Context {
	t.Helper()

	t.Logf("Tearing down resources for tier2 recovery feature: %s", s.name)
	r, err := resources.New(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create resources client")
	namespaces.DumpNamespaceOnFailure(ctx, t, r, testCfg.LogDir, s.res.Namespace.Name, testconfig.DumpedKinds())
	require.NoError(t, r.Delete(ctx, s.res.Namespace), "failed to delete namespace")
	t.Logf("Resources torn down for tier2 recovery feature: %s", s.name)

	return ctx
}

// deployRecoveryServer creates the second Klio Server after tier2 replication.
func (s *tier2S3RecoveryScenario) deployRecoveryServer(
	ctx context.Context,
	_ *cnpgv1.Cluster,
	r *resources.Resources,
) error {
	return deployTier2RecoveryServer(
		ctx, r, s.res.Namespace.Name, s.klioServer.Name, s.sourcePrimaryPod.Name, 1, s.recovery)
}

// newTier2S3RecoveryScenario builds the resources of the tier2 on S3 recovery
// scenario. It is shared with the tier2 PITR test.
func newTier2S3RecoveryScenario(name, namespace string, instances int) *tier2S3RecoveryScenario {
	res := buildTier2ScenarioResources(namespace, instances)

	// RustFS infrastructure
	rustfsSecret := rustfs.GetRustFSSecret(tier2RustfsSecretName, namespace)
	rustfsConfigMap := rustfs.GetRustFSConfigMap(tier2RustfsConfigMapName, namespace)
	rustfsCertificate := rustfs.GetRustFSCertificate(tier2RustfsResourceName, namespace, res.Issuer)
	rustfsService := rustfs.GetRustFSService(tier2RustfsResourceName, namespace)
	rustfsDeployment := rustfs.GetRustFSDeployment(tier2RustfsResourceName, namespace)
	rustfsCreateBucketJob := rustfs.GetRustFSCreateBucketJob(
		tier2RustfsCreateBucketJobName, namespace, rustfs.RustFSBucketName)

	// Both servers use the same S3 bucket and prefix
	s3Opts := klio.Tier2S3Options{
		S3BucketName:          rustfs.RustFSBucketName,
		S3Prefix:              tier2S3Prefix,
		S3Endpoint:            rustfs.GetRustFSEndpoint(tier2RustfsResourceName, namespace),
		S3Region:              rustfs.RustFSRegion,
		S3AccessKeySecretName: rustfsSecret.Name,
		S3SecretKeySecretName: rustfsSecret.Name,
		S3CABundleSecretName:  rustfsCertificate.Spec.SecretName,
	}

	// Klio Server with tier2
	klioServer := klio.GetServerWithTier2OnS3Object(
		tier2KlioServerName,
		namespace,
		klio.ServerWithTier2OnS3TemplateOptions{
			Image:              testCfg.ServerImage,
			StorageClass:       testCfg.StorageClass,
			TLSSecretName:      res.ServerCertificate.Spec.SecretName,
			ClientCASecretName: res.CACertificate.Spec.SecretName,
			Encryption:         res.Encryption,
			Tier2Encryption:    res.Encryption, // Same encryption key for tier1 and tier2
			S3:                 s3Opts,
		},
	)

	// Second Klio Server (to be created after tier2 replication): it shares
	// the tier2 of the first one, and has no tier1.
	recovery := newTier2RecoveryServerResources(namespace, res.Issuer)
	recovery.RecoveryServer = klio.GetReadOnlyTier2OnS3ServerObject(
		tier2KlioReadOnlyServerName,
		namespace,
		klio.ServerWithTier2OnS3TemplateOptions{
			ServerTemplateOptions: klio.ServerTemplateOptions{
				Image:              testCfg.ServerImage,
				StorageClass:       testCfg.StorageClass,
				TLSSecretName:      recovery.RecoveryServerCertificate.Spec.SecretName,
				ClientCASecretName: recovery.RecoveryServerCACertificate.Spec.SecretName,
				Encryption:         res.Encryption, // SAME as first server
			},
			Tier2Encryption: res.Encryption, // SAME as first server
			S3:              s3Opts,         // SAME as first server
		},
	)

	return &tier2S3RecoveryScenario{
		name:                  name,
		res:                   res,
		rustfsSecret:          rustfsSecret,
		rustfsConfigMap:       rustfsConfigMap,
		rustfsCertificate:     rustfsCertificate,
		rustfsService:         rustfsService,
		rustfsDeployment:      rustfsDeployment,
		rustfsCreateBucketJob: rustfsCreateBucketJob,
		klioServer:            klioServer,
		recovery:              recovery,
	}
}

// NewTier2S3RecoveryFeatureConfig creates a new tier2 recovery feature configuration.
func NewTier2S3RecoveryFeatureConfig(
	name string, instances int, namespace string,
) machineryFeatures.RecoveryFeatureConfig {
	scenario := newTier2S3RecoveryScenario(name, namespace, instances)

	return machineryFeatures.RecoveryFeatureConfig{
		Name:                  name,
		Setup:                 scenario.Setup,
		Teardown:              scenario.Teardown,
		SourcePrimaryPod:      &scenario.sourcePrimaryPod,
		Backup:                scenario.res.Backup,
		RecoveryCluster:       scenario.res.RecoveryCluster,
		MutateRecoveryCluster: []machineryFeatures.RecoveryClusterMutateFunc{scenario.deployRecoveryServer},
		BackupTimeout:         5 * time.Minute,
	}
}

// RecoverClusterFromTier2OnS3 returns a RecoveryFeature for tier2 recovery testing.
func RecoverClusterFromTier2OnS3(namespace string) *machineryFeatures.RecoveryFeature {
	return machineryFeatures.NewRecoveryFeature(
		NewTier2S3RecoveryFeatureConfig("RecoverClusterFromTier2OnS3", 1, namespace))
}
