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
	"bytes"
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cnpgv1 "github.com/cloudnative-pg/api/pkg/api/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/e2e-framework/klient/k8s/resources"
	"sigs.k8s.io/e2e-framework/klient/wait"
	"sigs.k8s.io/e2e-framework/pkg/envconf"

	kliov1alpha1 "github.com/cloudnative-pg/klio/operator/api/v1alpha1"
	"github.com/cloudnative-pg/klio/operator/internal/cnpgi"
	"github.com/cloudnative-pg/klio/operator/internal/klioconfig"
	"github.com/cloudnative-pg/klio/operator/test/klio/testconfig"
	machineryConditions "github.com/cloudnative-pg/klio/operator/test/machinery/pkg/conditions"
	machineryFeatures "github.com/cloudnative-pg/klio/operator/test/machinery/pkg/features"
	"github.com/cloudnative-pg/klio/operator/test/machinery/pkg/namespaces"
	"github.com/cloudnative-pg/klio/operator/test/machinery/pkg/pods"
	machineryPostgres "github.com/cloudnative-pg/klio/operator/test/machinery/pkg/postgres"
	"github.com/cloudnative-pg/klio/operator/test/utils/conditions"
	"github.com/cloudnative-pg/klio/operator/test/utils/metrics"
	"github.com/cloudnative-pg/klio/operator/test/utils/templates/certificates"
	"github.com/cloudnative-pg/klio/operator/test/utils/templates/cnpg"
	"github.com/cloudnative-pg/klio/operator/test/utils/templates/klio"
	"github.com/cloudnative-pg/klio/operator/test/utils/templates/otel"
	"github.com/cloudnative-pg/klio/operator/test/utils/templates/rustfs"
	"github.com/cloudnative-pg/klio/operator/test/utils/templates/secrets"
)

// otelMetricsScenario holds the resources for the OTEL metrics e2e test.
type otelMetricsScenario struct {
	namespace *corev1.Namespace
	name      string

	// Common issuer
	issuer *certmanagerv1.Issuer

	// RustFS infrastructure
	rustfsSecret          *corev1.Secret
	rustfsConfigMap       *corev1.ConfigMap
	rustfsCertificate     *certmanagerv1.Certificate
	rustfsService         *corev1.Service
	rustfsDeployment      *appsv1.Deployment
	rustfsCreateBucketJob *batchv1.Job

	// Certificates
	caCertificate         *certmanagerv1.Certificate
	caIssuer              *certmanagerv1.Issuer
	serverCertificate     *certmanagerv1.Certificate
	userCertificate       *certmanagerv1.Certificate
	otelCollectorCert     *certmanagerv1.Certificate
	otelServerClientCert  *certmanagerv1.Certificate
	otelClusterClientCert *certmanagerv1.Certificate

	// OTEL Collector resources
	otelServiceAccount     *corev1.ServiceAccount
	otelClusterRole        *rbacv1.ClusterRole
	otelClusterRoleBinding *rbacv1.ClusterRoleBinding
	otelConfigMap          *corev1.ConfigMap
	otelDeployment         *appsv1.Deployment
	otelService            *corev1.Service

	// Klio and CNPG resources
	encryptionSecrets       *secrets.AgeEncryptionSecrets
	klioServer              *kliov1alpha1.Server
	klioServerOTELConfig    *corev1.ConfigMap
	klioPluginConfiguration *kliov1alpha1.PluginConfiguration
	cnpgCluster             *cnpgv1.Cluster

	// Backup
	backup *cnpgv1.Backup
}

//nolint:funlen
func newOTELMetricsScenario(namespace string) *otelMetricsScenario {
	const (
		rustfsName = "rustfs"
		s3Prefix   = "tier2"
	)

	ns := &corev1.Namespace{
		Name: namespace,
	}

	// Common issuer
	issuer := certificates.GetSelfSignedIssuerObject("selfsigned-issuer", namespace)

	// RustFS infrastructure
	rustfsSecret := rustfs.GetRustFSSecret(rustfsName+"-secret", namespace)
	rustfsConfigMap := rustfs.GetRustFSConfigMap(rustfsName+"-config", namespace)
	rustfsCertificate := rustfs.GetRustFSCertificate(rustfsName, namespace, issuer)
	rustfsService := rustfs.GetRustFSService(rustfsName, namespace)
	rustfsDeployment := rustfs.GetRustFSDeployment(rustfsName, namespace)
	rustfsCreateBucketJob := rustfs.GetRustFSCreateBucketJob(
		rustfsName, namespace, rustfs.RustFSBucketName)

	// Certificates setup
	caCertificate := certificates.GetCACertificateObject("test-ca", namespace, issuer)
	caIssuer := certificates.GetCAIssuerObject("test-ca-issuer", namespace, caCertificate.Spec.SecretName)
	serverCertificate := certificates.GetCertificateObject("klio-server", namespace, []string{klioServerName}, caIssuer)
	userCertificate := certificates.GetUserCertificateObject("klio-user", namespace, "klio-user@test-cluster", caIssuer)

	// OTEL Collector certificates
	otelCollectorCert := otel.GetCollectorCertificate(namespace, issuer)
	otelServerClientCert := otel.GetOTELClientCertificate("klio-server-otel-client", namespace, issuer)
	otelClusterClientCert := otel.GetOTELClientCertificate("cluster-otel-client", namespace, issuer)

	// OTEL Collector resources
	otelServiceAccount := otel.GetCollectorServiceAccount(namespace)
	otelClusterRole := otel.GetCollectorClusterRole(namespace)
	otelClusterRoleBinding := otel.GetCollectorClusterRoleBinding(namespace)
	otelConfigMap := otel.GetCollectorConfigMap(namespace)
	otelDeployment := otel.GetCollectorDeployment(namespace)
	otelService := otel.GetCollectorService(namespace)

	// Klio server with OTEL configuration and Tier 2
	encryptionSecrets := secrets.GetKlioAgeEncryptionSecrets("encryption", namespace, "testencryptionpassword123")
	klioServerOTELConfig := otel.GetKlioServerOTELConfigMap(namespace)

	encOpts := klio.EncryptionOptions{
		EncryptionKeySecretName: encryptionSecrets.EncryptionKeySecret.Name,
		EncryptionKeyFileName:   "encryption-key.age",
		IdentitySecretName:      encryptionSecrets.IdentitySecret.Name,
		IdentityFileName:        "identity.txt",
	}

	klioServer := klio.GetServerWithTier2Object(
		klioServerName,
		namespace,
		klio.ServerWithTier2TemplateOptions{
			Image:              testCfg.ServerImage,
			StorageClass:       testCfg.StorageClass,
			TLSSecretName:      serverCertificate.Spec.SecretName,
			ClientCASecretName: caCertificate.Spec.SecretName,
			Encryption:         encOpts,
			Tier2Encryption:    encOpts,
			S3: klio.Tier2S3Options{
				S3BucketName:          rustfs.RustFSBucketName,
				S3Prefix:              s3Prefix,
				S3Endpoint:            rustfs.GetRustFSEndpoint(rustfsName, namespace),
				S3Region:              rustfs.RustFSRegion,
				S3AccessKeySecretName: rustfsSecret.Name,
				S3SecretKeySecretName: rustfsSecret.Name,
				S3CABundleSecretName:  rustfsCertificate.Spec.SecretName,
			},
		},
	)

	// Add OTEL configuration to Klio server
	klioServer.Spec.Template = &kliov1alpha1.PodTemplateSpec{
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{
				{
					Name: "server",
					EnvFrom: []corev1.EnvFromSource{
						{ConfigMapRef: &corev1.ConfigMapEnvSource{
							Name: klioServerOTELConfig.Name,
						}},
					},
					VolumeMounts: []corev1.VolumeMount{
						{Name: "otel-certs", MountPath: "/otel", ReadOnly: true},
					},
				},
			},
			Volumes: []corev1.Volume{
				{
					Name: "otel-certs",
					Projected: &corev1.ProjectedVolumeSource{
						Sources: []corev1.VolumeProjection{
							{
								Secret: &corev1.SecretProjection{
									Name: otelCollectorCert.Spec.SecretName,
									Items: []corev1.KeyToPath{
										{Key: "ca.crt", Path: "ca.crt"},
									},
								},
							},
							{
								Secret: &corev1.SecretProjection{
									Name: otelServerClientCert.Spec.SecretName,
									Items: []corev1.KeyToPath{
										{Key: "tls.crt", Path: "tls.crt"},
										{Key: "tls.key", Path: "tls.key"},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	// Plugin configuration with Tier 2 backup enabled
	klioPluginConfiguration := klio.GetPluginConfigurationObject(
		"klio-plugin-configuration",
		namespace,
		klio.PluginConfigurationTemplateOptions{
			ServerCertificate:   serverCertificate,
			ServerCACertificate: caCertificate,
			ClientCertificate:   userCertificate,
			ClusterName:         "test-cluster",
			EnableTier2Backup:   true,
		},
	)

	// CNPG Cluster with OTEL configuration
	cnpgCluster := cnpg.GetCnpgClusterObject("test-cluster", namespace, 1, klioPluginConfiguration.Name,
		clusterTemplateOptions())

	// Add OTEL env vars as Spec.Env (not EnvFrom) so the Klio lifecycle webhook
	// merges them into the sidecar container.
	cnpgCluster.Spec.Env = otel.GetClusterOTELEnvVars()
	cnpgCluster.Spec.ProjectedVolumeTemplate = &corev1.ProjectedVolumeSource{
		Sources: []corev1.VolumeProjection{
			{
				Secret: &corev1.SecretProjection{
					Name: otelCollectorCert.Spec.SecretName,
					Items: []corev1.KeyToPath{
						{Key: "ca.crt", Path: "otel-ca.crt"},
					},
				},
			},
			{
				Secret: &corev1.SecretProjection{
					Name: otelClusterClientCert.Spec.SecretName,
					Items: []corev1.KeyToPath{
						{Key: "tls.crt", Path: "otel-tls.crt"},
						{Key: "tls.key", Path: "otel-tls.key"},
					},
				},
			},
		},
	}

	// Backup
	backup := cnpg.GetCnpgBackupObject("test-backup", namespace, cnpgv1.BackupTargetPrimary, cnpgCluster)

	return &otelMetricsScenario{
		namespace:               ns,
		name:                    "OTELMetricsAndTraces",
		issuer:                  issuer,
		rustfsSecret:            rustfsSecret,
		rustfsConfigMap:         rustfsConfigMap,
		rustfsCertificate:       rustfsCertificate,
		rustfsService:           rustfsService,
		rustfsDeployment:        rustfsDeployment,
		rustfsCreateBucketJob:   rustfsCreateBucketJob,
		caCertificate:           caCertificate,
		caIssuer:                caIssuer,
		serverCertificate:       serverCertificate,
		userCertificate:         userCertificate,
		otelCollectorCert:       otelCollectorCert,
		otelServerClientCert:    otelServerClientCert,
		otelClusterClientCert:   otelClusterClientCert,
		otelServiceAccount:      otelServiceAccount,
		otelClusterRole:         otelClusterRole,
		otelClusterRoleBinding:  otelClusterRoleBinding,
		otelConfigMap:           otelConfigMap,
		otelDeployment:          otelDeployment,
		otelService:             otelService,
		encryptionSecrets:       encryptionSecrets,
		klioServer:              klioServer,
		klioServerOTELConfig:    klioServerOTELConfig,
		klioPluginConfiguration: klioPluginConfiguration,
		cnpgCluster:             cnpgCluster,
		backup:                  backup,
	}
}

//nolint:funlen
func (s *otelMetricsScenario) Setup(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
) context.Context {
	t.Helper()

	t.Logf("Creating resources for OTEL metrics test: %s", s.name)
	r, err := resources.New(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create resources client")

	// Create namespace
	createNamespace(ctx, t, r, s.namespace)

	// Create resources that have no dependencies
	require.NoError(t, r.Create(ctx, s.otelServiceAccount), "failed to create OTEL service account")
	require.NoError(t, r.Create(ctx, s.otelClusterRole), "failed to create OTEL cluster role")
	require.NoError(t, r.Create(ctx, s.otelClusterRoleBinding), "failed to create OTEL cluster role binding")
	require.NoError(t, r.Create(ctx, s.otelConfigMap), "failed to create OTEL config map")
	require.NoError(t, r.Create(ctx, s.klioServerOTELConfig), "failed to create Klio server OTEL config")
	require.NoError(t, r.Create(ctx, s.encryptionSecrets.EncryptionKeySecret), "failed to create encryption key secret")
	require.NoError(t, r.Create(ctx, s.encryptionSecrets.IdentitySecret), "failed to create identity secret")
	require.NoError(t, r.Create(ctx, s.rustfsSecret), "failed to create RustFS secret")
	require.NoError(t, r.Create(ctx, s.rustfsConfigMap), "failed to create RustFS configmap")

	// Create and wait for the self-signed issuer
	require.NoError(t, r.Create(ctx, s.issuer), "failed to create issuer")
	err = wait.For(
		conditions.IssuerIsReady(r, s.issuer),
		wait.WithTimeout(1*time.Minute),
		wait.WithInterval(5*time.Second),
	)
	require.NoError(t, err, "issuer not ready")

	// Create all certificates that depend on the self-signed issuer
	require.NoError(t, r.Create(ctx, s.caCertificate), "failed to create CA certificate")
	require.NoError(t, r.Create(ctx, s.serverCertificate), "failed to create server certificate")
	require.NoError(t, r.Create(ctx, s.rustfsCertificate), "failed to create RustFS certificate")
	require.NoError(t, r.Create(ctx, s.otelCollectorCert), "failed to create OTEL collector certificate")
	require.NoError(t, r.Create(ctx, s.otelServerClientCert), "failed to create OTEL server client certificate")
	require.NoError(t, r.Create(ctx, s.otelClusterClientCert), "failed to create OTEL cluster client certificate")

	// Wait for the CA certificate so we can create the CA issuer
	err = wait.For(
		conditions.CertificateIsReady(r, s.caCertificate),
		wait.WithTimeout(1*time.Minute),
		wait.WithInterval(5*time.Second),
	)
	require.NoError(t, err, "CA certificate not ready")

	require.NoError(t, r.Create(ctx, s.caIssuer), "failed to create CA issuer")
	require.NoError(t, r.Create(ctx, s.userCertificate), "failed to create user certificate")

	// Wait for all remaining certificates before deploying pods
	for _, cert := range []*certmanagerv1.Certificate{
		s.serverCertificate,
		s.userCertificate,
		s.rustfsCertificate,
		s.otelCollectorCert,
		s.otelServerClientCert,
		s.otelClusterClientCert,
	} {
		err = wait.For(
			conditions.CertificateIsReady(r, cert),
			wait.WithTimeout(5*time.Minute),
			wait.WithInterval(5*time.Second),
		)
		require.NoError(t, err, "certificate %s not ready", cert.Name)
	}

	// Deploy RustFS and OTEL Collector in parallel
	g, gCtx := errgroup.WithContext(ctx)

	g.Go(func() error {
		t.Log("Deploying RustFS infrastructure...")
		require.NoError(t, r.Create(gCtx, s.rustfsService), "failed to create RustFS service")
		require.NoError(t, r.Create(gCtx, s.rustfsDeployment), "failed to create RustFS deployment")

		if err := wait.For(
			conditions.DeploymentIsReady(r, s.rustfsDeployment),
			wait.WithTimeout(2*time.Minute),
			wait.WithInterval(10*time.Second),
		); err != nil {
			return fmt.Errorf("RustFS deployment not ready: %w", err)
		}

		t.Log("Creating S3 bucket in RustFS...")
		require.NoError(t, r.Create(gCtx, s.rustfsCreateBucketJob), "failed to create bucket creation job")

		return wait.For(
			conditions.JobIsComplete(r, s.rustfsCreateBucketJob),
			wait.WithTimeout(2*time.Minute),
			wait.WithInterval(10*time.Second),
		)
	})

	g.Go(func() error {
		t.Log("Deploying OTEL Collector...")
		require.NoError(t, r.Create(gCtx, s.otelDeployment), "failed to create OTEL deployment")
		require.NoError(t, r.Create(gCtx, s.otelService), "failed to create OTEL service")

		return wait.For(
			conditions.DeploymentIsReady(r, s.otelDeployment),
			wait.WithTimeout(2*time.Minute),
			wait.WithInterval(5*time.Second),
		)
	})

	require.NoError(t, g.Wait(), "parallel deployment failed")

	// Deploy Klio Server after RustFS is ready to avoid S3 connection retries
	t.Log("Deploying Klio Server...")
	require.NoError(t, r.Create(ctx, s.klioServer), "failed to create Klio server")
	err = wait.For(
		conditions.KlioServerIsReady(r, s.klioServer),
		wait.WithTimeout(4*time.Minute),
		wait.WithInterval(10*time.Second),
	)
	require.NoError(t, err, "Klio server not ready")

	// Deploy CNPG cluster
	require.NoError(t, r.Create(ctx, s.klioPluginConfiguration), "failed to create Klio plugin configuration")
	require.NoError(t, r.Create(ctx, s.cnpgCluster), "failed to create CNPG cluster")

	t.Log("Waiting for CNPG cluster to be ready")
	err = wait.For(
		machineryConditions.ClusterIsReady(r, s.cnpgCluster),
		wait.WithTimeout(4*time.Minute),
		wait.WithInterval(10*time.Second),
	)
	require.NoError(t, err, "failed to wait for CNPG cluster to be ready")

	t.Logf("Resources created and ready for OTEL metrics test: %s", s.name)

	return ctx
}

func (s *otelMetricsScenario) Teardown(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
) context.Context {
	t.Helper()

	t.Logf("Tearing down resources for OTEL metrics test: %s", s.name)
	r, err := resources.New(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create resources client")

	// Delete cluster-scoped resources
	_ = r.Delete(ctx, s.otelClusterRoleBinding)
	_ = r.Delete(ctx, s.otelClusterRole)

	namespaces.DumpNamespaceOnFailure(ctx, t, r, testCfg.LogDir, s.namespace.Name, testconfig.DumpedKinds())

	// Delete namespace (will cascade delete namespaced resources)
	require.NoError(t, r.Delete(ctx, s.namespace), "failed to delete namespace")

	t.Logf("Resources torn down for OTEL metrics test: %s", s.name)

	return ctx
}

// fetchCollectorMetrics fetches metrics from the OTEL Collector's Prometheus endpoint.
func fetchCollectorMetrics(
	ctx context.Context,
	restConfig *rest.Config,
	namespace, podName string,
) (metrics.PrometheusMetrics, error) {
	clientset, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create kubernetes clientset: %w", err)
	}

	// Use the Kubernetes API pod proxy to fetch metrics from inside the cluster.
	// The port must be embedded in the pod name (podName:port) for the proxy URL
	// to be routed correctly: /api/v1/namespaces/{ns}/pods/{name}:{port}/proxy/...
	req := clientset.CoreV1().RESTClient().Get().
		Resource("pods").
		Name(fmt.Sprintf("%s:%d", podName, otel.CollectorMetricsPort)).
		Namespace(namespace).
		SubResource("proxy").
		Suffix("/metrics")

	result := req.Do(ctx)
	if result.Error() != nil {
		return nil, fmt.Errorf("failed to fetch metrics: %w", result.Error())
	}

	body, err := result.Raw()
	if err != nil {
		return nil, fmt.Errorf("failed to read metrics response: %w", err)
	}

	return metrics.ParsePrometheusMetrics(bytes.NewReader(body))
}

// assertOTELMetricsReceived verifies that the OTEL Collector received expected metrics.
func assertOTELMetricsReceived(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
	scenario *otelMetricsScenario,
) {
	t.Helper()

	// Get the OTEL Collector pod
	clientset, err := kubernetes.NewForConfig(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create kubernetes clientset")

	podList, err := clientset.CoreV1().Pods(scenario.namespace.Name).List(ctx, metav1.ListOptions{
		LabelSelector: "app=" + otel.CollectorName,
	})
	require.NoError(t, err, "failed to list OTEL collector pods")
	require.Len(t, podList.Items, 1, "expected exactly one OTEL collector pod")

	collectorPod := &podList.Items[0]

	t.Log("Fetching metrics from OTEL Collector Prometheus endpoint")

	// Fetch and parse metrics
	promMetrics, err := fetchCollectorMetrics(ctx, cfg.Client().RESTConfig(),
		scenario.namespace.Name, collectorPod.Name)
	require.NoError(t, err, "failed to fetch metrics from OTEL collector")

	t.Logf("Found %d metrics from OTEL Collector", len(promMetrics))

	// Log all klio metrics for debugging
	klioMetrics := promMetrics.FindByNamePrefix("klio_")
	t.Logf("Found %d klio_* metrics", len(klioMetrics))
	for _, m := range klioMetrics {
		t.Logf("  %s = %v", m.Name, m.Value)
	}

	// Verify backup lifecycle metrics exist and have expected values
	t.Log("Verifying backup lifecycle metrics")

	// After a successful backup, these metrics should exist
	assert.True(t, promMetrics.HasMetric("klio_plugin_backup_in_progress"),
		"metric klio_plugin_backup_in_progress not found")
	assert.True(t, promMetrics.HasMetric("klio_plugin_backup_runs_total"),
		"metric klio_plugin_backup_runs_total not found")
	assert.True(t, promMetrics.HasMetric("klio_plugin_backup_latest_start_time_seconds"),
		"metric klio_plugin_backup_latest_start_time_seconds not found")
	assert.True(t, promMetrics.HasMetric("klio_plugin_backup_latest_completion_time_seconds"),
		"metric klio_plugin_backup_latest_completion_time_seconds not found")
	assert.True(t, promMetrics.HasMetric("klio_plugin_backup_latest_duration_seconds"),
		"metric klio_plugin_backup_latest_duration_seconds not found")
	assert.True(t, promMetrics.HasMetric("klio_plugin_backup_duration_seconds"),
		"metric klio_plugin_backup_duration_seconds not found")

	// Validate metric values
	inProgress, found := promMetrics.GetValue("klio_plugin_backup_in_progress")
	if assert.True(t, found, "klio_plugin_backup_in_progress not found") {
		assert.InDelta(t, 0, inProgress, 0.001,
			"no backup should be in progress after completion")
	}

	successLabels := map[string]string{"outcome": "success"}
	successes, found := promMetrics.GetValueWithLabels("klio_plugin_backup_runs_total", successLabels)
	if assert.True(t, found,
		`klio_plugin_backup_runs_total{outcome="success"} not found`) {
		assert.GreaterOrEqual(t, successes, float64(1), "should have at least 1 successful backup")
	}

	duration, found := promMetrics.GetValue("klio_plugin_backup_latest_duration_seconds")
	if assert.True(t, found, "klio_plugin_backup_latest_duration_seconds not found") {
		assert.Greater(t, duration, float64(0), "backup duration should be positive")
	}

	// The backup duration histogram must carry the `outcome` attribute and
	// expose a real bucket distribution. A BucketCount of one would mean the
	// histogram collapsed to the `+Inf` bucket only (e.g. an exponential
	// histogram squashed by the classic Prometheus exposition format), leaving
	// no usable latency distribution.
	hist, found := promMetrics.GetHistogram(
		"klio_plugin_backup_duration_seconds", successLabels)
	if assert.True(t, found,
		`klio_plugin_backup_duration_seconds{outcome="success"} not found`) {
		assert.GreaterOrEqual(t, hist.SampleCount, uint64(1),
			"should have at least 1 successful backup observation")
		assert.Greater(t, hist.SampleSum, float64(0), "histogram sum should be positive")
		assert.Greater(t, hist.BucketCount, 1,
			"histogram should expose explicit buckets, not just +Inf")
	}

	startTime, found := promMetrics.GetValue("klio_plugin_backup_latest_start_time_seconds")
	if assert.True(t, found, "klio_plugin_backup_latest_start_time_seconds not found") {
		assert.Greater(t, startTime, float64(0), "start time should be a valid epoch")
	}

	completionTime, found := promMetrics.GetValue("klio_plugin_backup_latest_completion_time_seconds")
	if assert.True(t, found, "klio_plugin_backup_latest_completion_time_seconds not found") {
		assert.Greater(t, completionTime, float64(0), "completion time should be a valid epoch")
		assert.GreaterOrEqual(t, completionTime, startTime,
			"completion time should be >= start time")
	}

	// Verify no failures (GetValueWithLabels returns 0 when the label
	// combination is absent, which is the expected state for an outcome
	// that was never recorded).
	failureLabels := map[string]string{"outcome": "failure"}
	failures, _ := promMetrics.GetValueWithLabels("klio_plugin_backup_runs_total", failureLabels)
	assert.InDelta(t, 0, failures, 0.001, "should have no backup failures")

	assertOTELQueueMetrics(t, promMetrics)
	assertOTELClusterQueueMetrics(ctx, t, cfg, scenario, collectorPod)

	// Verify WAL metrics (Tier 1 and Tier 2)
	assertOTELWALMetrics(ctx, t, cfg, scenario, promMetrics, collectorPod)

	// Verify the plugin WAL restore metric
	assertOTELWALRestoreMetrics(ctx, t, cfg, scenario, collectorPod)

	// Verify server-side backup processing metrics (relay + maintenance)
	assertOTELServerBackupProcessingMetrics(t, cfg, scenario, collectorPod)

	t.Log("OTEL metrics verification completed successfully")
}

// assertRepositoryErrorFailureCategory induces a backup failure caused by an
// unreachable repository and verifies it is exported on the
// klio.plugin.backup.runs counter with outcome=failure and
// failure_category=repository_error.
//
// It must run only after assertOTELMetricsReceived has asserted that no
// failures exist yet, because it deliberately records the first failure.
func assertRepositoryErrorFailureCategory(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
	scenario *otelMetricsScenario,
) {
	t.Helper()

	r, err := resources.New(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create resources client")

	// Delete the Klio server so the next `klio backup run` subprocess cannot
	// connect to the repository. That failure exits with the repository-error
	// code, which the plugin classifies as failure_category=repository_error.
	t.Log("Deleting Klio server to induce a repository error on the next backup")
	require.NoError(t, r.Delete(ctx, scenario.klioServer), "failed to delete Klio server")

	// Wait until the server pod is actually gone, otherwise the backup could
	// still connect to a terminating server and succeed.
	serverPodName := scenario.klioServer.GetName() + "-klio-0"
	err = wait.For(
		func(ctx context.Context) (bool, error) {
			var pod corev1.Pod
			getErr := r.Get(ctx, serverPodName, scenario.namespace.Name, &pod)

			// Done only when the pod is confirmed gone; any other error
			// (including a transient API error) means keep waiting.
			return apierrors.IsNotFound(getErr), nil
		},
		wait.WithTimeout(2*time.Minute),
		wait.WithInterval(5*time.Second),
	)
	require.NoError(t, err, "Klio server pod still present; cannot guarantee a repository error")

	// Trigger a new backup that is expected to fail.
	failBackup := cnpg.GetCnpgBackupObject(
		"test-backup-repo-error", scenario.namespace.Name, cnpgv1.BackupTargetPrimary, scenario.cnpgCluster)
	require.NoError(t, r.Create(ctx, failBackup), "failed to create failing backup")

	t.Log("Waiting for the backup to reach the failed phase")
	err = wait.For(
		machineryConditions.BackupIsFailed(r, failBackup),
		wait.WithTimeout(3*time.Minute),
		wait.WithInterval(10*time.Second),
	)
	require.NoError(t, err, "backup did not reach the failed phase")

	// The OTEL Collector pod is unaffected by the server deletion. Poll it
	// until the repository_error failure data point appears.
	clientset, err := kubernetes.NewForConfig(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create kubernetes clientset")

	podList, err := clientset.CoreV1().Pods(scenario.namespace.Name).List(ctx, metav1.ListOptions{
		LabelSelector: "app=" + otel.CollectorName,
	})
	require.NoError(t, err, "failed to list OTEL collector pods")
	require.Len(t, podList.Items, 1, "expected exactly one OTEL collector pod")
	collectorPod := &podList.Items[0]

	// String literal mirrors backupfailure.RepositoryError.Name in the
	// core module, which is internal and cannot be imported from here.
	failureLabels := map[string]string{
		"outcome":          "failure",
		"failure_category": "repository_error",
	}

	t.Log("Waiting for the repository_error failure metric to be exported")
	err = wait.For(
		func(ctx context.Context) (bool, error) {
			freshMetrics, fetchErr := fetchCollectorMetrics(ctx, cfg.Client().RESTConfig(),
				scenario.namespace.Name, collectorPod.Name)
			if fetchErr != nil {
				return false, nil //nolint:nilerr // retry on transient errors
			}

			value, found := freshMetrics.GetValueWithLabels("klio_plugin_backup_runs_total", failureLabels)
			if !found {
				return false, nil
			}

			return value >= 1, nil
		},
		wait.WithTimeout(90*time.Second),
		wait.WithInterval(10*time.Second),
	)
	require.NoError(t, err,
		`klio_plugin_backup_runs_total{outcome="failure",failure_category="repository_error"} `+
			"not found within timeout")

	t.Log("repository_error failure category metric verified")
}

// assertOTELQueueMetrics verifies NATS queue depth metrics are exported per
// JetStream stream. Each of the streams created by core/internal/queue,
// dead-letter queue streams included, must produce its own data point
// distinguished by the `stream` attribute.
func assertOTELQueueMetrics(t *testing.T, promMetrics metrics.PrometheusMetrics) {
	t.Helper()

	for _, stream := range []string{
		"klio-wal-stream",
		"klio-backup-stream",
		"klio-dlq-wal-stream",
		"klio-dlq-backup-stream",
	} {
		labels := map[string]string{"stream": stream}

		msgs, found := promMetrics.GetValueWithLabels("klio_server_queue_messages", labels)
		if assert.True(t, found,
			"klio_server_queue_messages{stream=%q} not found", stream) {
			assert.GreaterOrEqual(t, msgs, float64(0),
				"queue message count for stream %q should be non-negative", stream)
		}

		bytes, found := promMetrics.GetValueWithLabels("klio_server_queue_bytes", labels)
		if assert.True(t, found,
			"klio_server_queue_bytes{stream=%q} not found", stream) {
			assert.GreaterOrEqual(t, bytes, float64(0),
				"queue byte count for stream %q should be non-negative", stream)
		}
	}
}

// assertOTELClusterQueueMetrics verifies the per-cluster queue gauge is
// exported for the test cluster on every stream. The cluster has Tier 2
// enabled, so its WAL and backup tasks go through both queues.
func assertOTELClusterQueueMetrics(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
	scenario *otelMetricsScenario,
	collectorPod *corev1.Pod,
) {
	t.Helper()

	const clusterName = "test-cluster"

	err := wait.For(
		func(ctx context.Context) (bool, error) {
			fresh, fetchErr := fetchCollectorMetrics(ctx, cfg.Client().RESTConfig(),
				scenario.namespace.Name, collectorPod.Name)
			if fetchErr != nil {
				return false, nil //nolint:nilerr // retry on transient errors
			}

			for _, stream := range []string{
				"klio-wal-stream",
				"klio-backup-stream",
				"klio-dlq-wal-stream",
				"klio-dlq-backup-stream",
			} {
				labels := map[string]string{"cluster_name": clusterName, "stream": stream}
				if _, found := fresh.GetValueWithLabels("klio_server_queue_cluster_messages", labels); !found {
					return false, nil
				}
			}

			return true, nil
		},
		wait.WithTimeout(3*time.Minute),
		wait.WithInterval(10*time.Second),
		wait.WithContext(ctx),
	)
	require.NoError(t, err,
		"klio_server_queue_cluster_messages{cluster_name=%q} not found on every stream within timeout", clusterName)
}

// assertOTELWALMetrics verifies WAL-related metrics from Tier 1 and Tier 2.
func assertOTELWALMetrics(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
	scenario *otelMetricsScenario,
	promMetrics metrics.PrometheusMetrics,
	collectorPod *corev1.Pod,
) {
	t.Helper()

	// The tier-1 (WAL server) and tier-2 (consumer) WAL metric families
	// are emitted under a unified series discriminated by the `tier`
	// label. We assert both tiers below using GetValueWithLabels.
	tier1 := map[string]string{"tier": "tier1"}
	tier2 := map[string]string{"tier": "tier2"}

	// Verify tier-2 WAL written count (consumer uploaded to remote storage)
	t.Log("Verifying tier-2 WAL written metric")
	tier2Written, found := promMetrics.GetValueWithLabels("klio_server_wal_written_total", tier2)
	t.Logf(`klio_server_wal_written_total{tier="tier2"} = %v (found: %v)`, tier2Written, found)
	if assert.True(t, found, `metric klio_server_wal_written_total{tier="tier2"} not found`) {
		assert.GreaterOrEqual(t, tier2Written, float64(1),
			"should have at least 1 WAL written to tier 2")
	}

	// Verify tier-1 WAL latest written time (server received from PG and
	// persisted to local disk)
	tier1Latest, found := promMetrics.GetValueWithLabels(
		"klio_server_wal_latest_written_time_seconds", tier1)
	t.Logf(`klio_server_wal_latest_written_time_seconds{tier="tier1"} = %v (found: %v)`,
		tier1Latest, found)
	if assert.True(t, found,
		`metric klio_server_wal_latest_written_time_seconds{tier="tier1"} not found`) {
		assert.Greater(t, tier1Latest, float64(0),
			"WAL tier-1 latest written time should be a valid epoch")
	}

	// Verify tier-2 WAL latest written time (consumer uploaded to remote
	// storage). The consumer processes WALs asynchronously so the metric
	// may not be present yet; poll for it.
	t.Log("Waiting for tier-2 WAL latest written time metric")
	err := wait.For(
		func(ctx context.Context) (bool, error) {
			freshMetrics, fetchErr := fetchCollectorMetrics(ctx, cfg.Client().RESTConfig(),
				scenario.namespace.Name, collectorPod.Name)
			if fetchErr != nil {
				return false, nil //nolint:nilerr // retry on transient errors
			}

			tier2Latest, found := freshMetrics.GetValueWithLabels(
				"klio_server_wal_latest_written_time_seconds", tier2)
			if !found {
				return false, nil
			}

			t.Logf(`  klio_server_wal_latest_written_time_seconds{tier="tier2"} = %v`, tier2Latest)
			assert.Greater(t, tier2Latest, float64(0),
				"tier-2 WAL latest written time should be a valid epoch")

			return true, nil
		},
		wait.WithTimeout(90*time.Second),
		wait.WithInterval(10*time.Second),
	)
	require.NoError(t, err,
		`metric klio_server_wal_latest_written_time_seconds{tier="tier2"} not found within timeout`)

	// Verify the new per-block and per-file WAL duration histograms/gauge
	// exist and expose a real bucket distribution through the Prometheus
	// bridge, not just a collapsed +Inf bucket (same failure mode the
	// backup-duration histogram check above guards against). Only the put
	// path and the tier-2 upload are exercised here: this scenario never
	// triggers a WAL Get (no restore/replica in this feature), so
	// klio_server_wal_get_duration_nanoseconds and the get-path block_duration
	// series are not covered by this assertion.
	freshMetrics, err := fetchCollectorMetrics(ctx, cfg.Client().RESTConfig(),
		scenario.namespace.Name, collectorPod.Name)
	require.NoError(t, err, "failed to re-fetch metrics for WAL duration histograms")

	putWriteSuccess := map[string]string{
		"path": "put", "stage": "write", "tier": "tier1", "outcome": "success",
	}
	blockHist, found := freshMetrics.GetHistogram(
		"klio_server_wal_block_duration_nanoseconds", putWriteSuccess)
	if assert.True(t, found,
		`klio_server_wal_block_duration_nanoseconds{path="put",stage="write",tier="tier1",outcome="success"} not found`) {
		assert.GreaterOrEqual(t, blockHist.SampleCount, uint64(1),
			"should have at least 1 successfully written WAL block")
		assert.Greater(t, blockHist.BucketCount, 1,
			"block duration histogram should expose explicit buckets, not just +Inf")
	}

	uploadSuccess := map[string]string{"tier": "tier2", "outcome": "success"}
	uploadHist, found := freshMetrics.GetHistogram(
		"klio_server_wal_upload_duration_nanoseconds", uploadSuccess)
	if assert.True(t, found,
		`klio_server_wal_upload_duration_nanoseconds{tier="tier2",outcome="success"} not found`) {
		assert.GreaterOrEqual(t, uploadHist.SampleCount, uint64(1),
			"should have at least 1 successful tier-2 upload")
		assert.Greater(t, uploadHist.BucketCount, 1,
			"upload duration histogram should expose explicit buckets, not just +Inf")
	}

	clientSendSuccess := map[string]string{
		"path": "put", "stage": "send", "outcome": "success",
	}
	clientBlockHist, found := freshMetrics.GetHistogram(
		"klio_client_wal_block_duration_nanoseconds", clientSendSuccess)
	if assert.True(t, found,
		`klio_client_wal_block_duration_nanoseconds{path="put",stage="send",outcome="success"} not found`) {
		assert.GreaterOrEqual(t, clientBlockHist.SampleCount, uint64(1),
			"should have at least 1 successfully sent WAL block from the client")
		assert.Greater(t, clientBlockHist.BucketCount, 1,
			"client block duration histogram should expose explicit buckets, not just +Inf")
	}

	timeline, found := freshMetrics.GetValue("klio_client_wal_timeline")
	if assert.True(t, found, "metric klio_client_wal_timeline not found") {
		assert.GreaterOrEqual(t, timeline, float64(1),
			"client streaming timeline should be a valid (1-based) timeline ID")
	}
}

// assertOTELWALRestoreMetrics verifies klio.plugin.wal.restore_duration. The
// scenario has a single instance, so PostgreSQL never restores a WAL on its
// own: the test runs CNPG's wal-restore (the restore_command) in the primary,
// once for a WAL Klio holds and once for one it never archived, and checks
// that both a success and a not_found restore are recorded.
func assertOTELWALRestoreMetrics(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
	scenario *otelMetricsScenario,
	collectorPod *corev1.Pod,
) {
	t.Helper()

	r, err := resources.New(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create resources client")

	var cluster cnpgv1.Cluster
	require.NoError(t, r.Get(ctx, scenario.cnpgCluster.Name, scenario.namespace.Name, &cluster),
		"failed to get CNPG cluster")
	var primaryPod corev1.Pod
	require.NoError(t, r.Get(ctx, cluster.Status.CurrentPrimary, scenario.namespace.Name, &primaryPod),
		"failed to get primary pod")

	// pg_switch_wal returns the end of the segment it closed, so this is the
	// name of a complete WAL file the streaming client has sent to Klio. The
	// checkpoint runs on its own: psql would print its command tag too.
	_, err = machineryPostgres.ExecPostgresQuery(ctx, r, &primaryPod, "postgres", "CHECKPOINT")
	require.NoError(t, err, "failed to run a checkpoint")
	walName, err := machineryPostgres.ExecPostgresQuery(ctx, r, &primaryPod, "postgres",
		"SELECT pg_walfile_name(pg_switch_wal())")
	require.NoError(t, err, "failed to switch WAL")

	// restoreWAL runs the restore_command for walName into a scratch file in
	// PGDATA, which the plugin sidecar shares, and removes it afterwards.
	restoreWAL := func(walName string) error {
		var stdout, stderr bytes.Buffer
		cmd := []string{
			"sh", "-c",
			`/controller/manager wal-restore "$1" "$PGDATA/$1.e2e" && rm -f "$PGDATA/$1.e2e"`,
			"sh", walName,
		}

		return r.ExecInPod(ctx, primaryPod.Namespace, primaryPod.Name, "postgres", cmd, &stdout, &stderr)
	}

	t.Logf("Restoring WAL %s through the plugin", walName)
	err = wait.For(
		func(context.Context) (bool, error) {
			// The WAL may not be on the Klio server yet: retry until it is.
			return restoreWAL(walName) == nil, nil
		},
		wait.WithTimeout(90*time.Second),
		wait.WithInterval(5*time.Second),
	)
	require.NoError(t, err, "WAL %s could not be restored through the plugin", walName)

	// A WAL far past the end of the archive, which Klio never received.
	require.Error(t, restoreWAL("00000001000000FF000000FF"),
		"restoring a never-archived WAL must fail")

	successLabels := map[string]string{
		"outcome": "success", "tier": "tier1", "cache_hit": "false",
		"cluster_name": scenario.cnpgCluster.Name,
	}
	notFoundLabels := map[string]string{
		"outcome": "not_found", "tier": "unknown", "cluster_name": scenario.cnpgCluster.Name,
	}

	t.Log("Waiting for the WAL restore duration metric")
	err = wait.For(
		func(ctx context.Context) (bool, error) {
			freshMetrics, fetchErr := fetchCollectorMetrics(ctx, cfg.Client().RESTConfig(),
				scenario.namespace.Name, collectorPod.Name)
			if fetchErr != nil {
				return false, nil //nolint:nilerr // retry on transient errors
			}

			success, found := freshMetrics.GetHistogram("klio_plugin_wal_restore_duration_nanoseconds",
				successLabels)
			if !found {
				return false, nil
			}
			notFound, found := freshMetrics.GetHistogram("klio_plugin_wal_restore_duration_nanoseconds",
				notFoundLabels)
			if !found {
				return false, nil
			}

			assert.GreaterOrEqual(t, success.SampleCount, uint64(1),
				"should have at least 1 successful WAL restore")
			assert.Greater(t, success.BucketCount, 1,
				"restore duration histogram should expose explicit buckets, not just +Inf")
			assert.GreaterOrEqual(t, notFound.SampleCount, uint64(1),
				"should have at least 1 not_found WAL restore")

			return true, nil
		},
		wait.WithTimeout(90*time.Second),
		wait.WithInterval(10*time.Second),
	)
	require.NoError(t, err, "klio_plugin_wal_restore_duration_nanoseconds success and not_found "+
		"data points not found within timeout")
}

// assertOTELServerBackupMetrics verifies the server-side PostgreSQL backup
// metrics (klio.server.backup.*) derived from the snapshotted backup metadata.
// The SnapshotMetricsCollector emits these on both tiers on its poll interval,
// so the metrics are populated asynchronously and must be polled for. Each
// series is keyed by the `tier` and `cluster_name` attributes.
//
// It must run before assertRepositoryErrorFailureCategory, which deletes the
// Klio server (stopping the collector) and records a failing backup.
func assertOTELServerBackupMetrics(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
	scenario *otelMetricsScenario,
) {
	t.Helper()

	// Matches the cluster name configured in newOTELMetricsScenario; it is the
	// value the collector reads from the backup metadata and exports as the
	// `cluster_name` attribute.
	const clusterName = "test-cluster"

	clientset, err := kubernetes.NewForConfig(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create kubernetes clientset")

	podList, err := clientset.CoreV1().Pods(scenario.namespace.Name).List(ctx, metav1.ListOptions{
		LabelSelector: "app=" + otel.CollectorName,
	})
	require.NoError(t, err, "failed to list OTEL collector pods")
	require.Len(t, podList.Items, 1, "expected exactly one OTEL collector pod")
	collectorPod := &podList.Items[0]

	// Both the tier-1 and tier-2 collectors emit the backup gauges once the
	// backup metadata is present in their respective repository. Tier-2 lags
	// tier-1 because the metadata must first be replicated to remote storage.
	for _, tier := range []string{"tier1", "tier2"} {
		labels := map[string]string{"tier": tier, "cluster_name": clusterName}

		t.Logf("Waiting for server backup metrics on %s", tier)
		var promMetrics metrics.PrometheusMetrics
		err := wait.For(
			func(ctx context.Context) (bool, error) {
				fresh, fetchErr := fetchCollectorMetrics(ctx, cfg.Client().RESTConfig(),
					scenario.namespace.Name, collectorPod.Name)
				if fetchErr != nil {
					return false, nil //nolint:nilerr // retry on transient errors
				}

				if _, found := fresh.GetValueWithLabels("klio_server_backup_backups", labels); !found {
					return false, nil
				}

				promMetrics = fresh

				return true, nil
			},
			wait.WithTimeout(3*time.Minute),
			wait.WithInterval(10*time.Second),
		)
		require.NoError(t, err,
			"klio_server_backup_backups{tier=%q,cluster_name=%q} not found within timeout", tier, clusterName)

		assertServerBackupSeriesForTier(t, promMetrics, tier, labels)
	}
}

// assertServerBackupSeriesForTier validates the value invariants of the
// klio.server.backup.* gauges for a single tier, given a metrics snapshot that
// already contains the series.
func assertServerBackupSeriesForTier(
	t *testing.T,
	promMetrics metrics.PrometheusMetrics,
	tier string,
	labels map[string]string,
) {
	t.Helper()

	// At least one backup is retained after the successful backup.
	backups, _ := promMetrics.GetValueWithLabels("klio_server_backup_backups", labels)
	assert.GreaterOrEqual(t, backups, float64(1),
		"expected at least 1 retained backup on %s", tier)

	// The latest backup start/completion times must be valid epochs, with
	// completion at or after start.
	startTime, found := promMetrics.GetValueWithLabels(
		"klio_server_backup_latest_backup_start_time_seconds", labels)
	if assert.True(t, found,
		"klio_server_backup_latest_backup_start_time_seconds{tier=%q} not found", tier) {
		assert.Greater(t, startTime, float64(0),
			"latest backup start time should be a valid epoch on %s", tier)
	}

	completionTime, _ := promMetrics.GetValueWithLabels(
		"klio_server_backup_latest_backup_completion_time_seconds", labels)
	assert.GreaterOrEqual(t, completionTime, startTime,
		"latest backup completion time should be >= start time on %s", tier)

	// The end LSN must be at or past the start LSN: a backup only advances the
	// WAL position.
	startLSN, _ := promMetrics.GetValueWithLabels(
		"klio_server_backup_latest_backup_start_lsn_bytes", labels)
	endLSN, _ := promMetrics.GetValueWithLabels(
		"klio_server_backup_latest_backup_end_lsn_bytes", labels)
	assert.Greater(t, startLSN, float64(0), "start LSN should be positive on %s", tier)
	assert.GreaterOrEqual(t, endLSN, startLSN, "end LSN should be >= start LSN on %s", tier)

	// A fresh cluster's first backup is on timeline 1.
	timeline, _ := promMetrics.GetValueWithLabels(
		"klio_server_backup_latest_backup_timeline", labels)
	assert.GreaterOrEqual(t, timeline, float64(1), "timeline should be >= 1 on %s", tier)

	// The oldest retained backup cannot have started after the latest one.
	oldestStart, _ := promMetrics.GetValueWithLabels(
		"klio_server_backup_oldest_backup_start_time_seconds", labels)
	assert.LessOrEqual(t, oldestStart, startTime,
		"oldest backup start time should be <= latest backup start time on %s", tier)

	// The renamed snapshot freshness gauge is exported as an absolute timestamp
	// (keyed by `snapshot_source`, so matched on `tier` only).
	snapshotTimestamp, found := promMetrics.GetValueWithLabels(
		"klio_server_backup_latest_snapshot_timestamp_seconds", map[string]string{"tier": tier})
	if assert.True(t, found,
		"klio_server_backup_latest_snapshot_timestamp_seconds{tier=%q} not found", tier) {
		assert.Greater(t, snapshotTimestamp, float64(0),
			"latest snapshot timestamp should be a valid epoch on %s", tier)
	}
}

// assertOTELServerBackupProcessingMetrics verifies the server-side backup
// processing metrics: relay is emitted by the backup queue consumer right
// after the client closes the backup, but maintenance is emitted by the
// periodic retention sweeper (internal/retention), independent of backup
// completion, so it can lag behind relay by up to a full sweep interval.
func assertOTELServerBackupProcessingMetrics(
	t *testing.T,
	cfg *envconf.Config,
	scenario *otelMetricsScenario,
	collectorPod *corev1.Pod,
) {
	t.Helper()

	// This scenario relays to tier2, so the relay counter and the maintenance
	// counter for both tiers are emitted (all per-cluster, outcome=success).
	relayLabels := map[string]string{
		"outcome":      "success",
		"cluster_name": scenario.cnpgCluster.Name,
	}
	tier1Labels := map[string]string{
		"outcome":      "success",
		"cluster_name": scenario.cnpgCluster.Name,
		"tier":         "tier1",
	}
	tier2Labels := map[string]string{
		"outcome":      "success",
		"cluster_name": scenario.cnpgCluster.Name,
		"tier":         "tier2",
	}

	t.Log("Waiting for server-side post-backup processing metrics")
	err := wait.For(
		func(ctx context.Context) (bool, error) {
			freshMetrics, fetchErr := fetchCollectorMetrics(ctx, cfg.Client().RESTConfig(),
				scenario.namespace.Name, collectorPod.Name)
			if fetchErr != nil {
				return false, nil //nolint:nilerr // retry on transient errors
			}

			relays, found := freshMetrics.GetValueWithLabels("klio_server_backup_relay_total", relayLabels)
			if !found {
				return false, nil
			}

			tier1Maint, found := freshMetrics.GetValueWithLabels("klio_server_backup_maintenance_total", tier1Labels)
			if !found {
				return false, nil
			}

			tier2Maint, found := freshMetrics.GetValueWithLabels("klio_server_backup_maintenance_total", tier2Labels)
			if !found {
				return false, nil
			}

			t.Logf(`  klio_server_backup_relay_total{outcome="success"} = %v`, relays)
			t.Logf(`  klio_server_backup_maintenance_total{outcome="success",tier="tier1"} = %v`, tier1Maint)
			t.Logf(`  klio_server_backup_maintenance_total{outcome="success",tier="tier2"} = %v`, tier2Maint)

			assert.GreaterOrEqual(t, relays, float64(1), "should have at least 1 successful tier2 relay")
			assert.GreaterOrEqual(t, tier1Maint, float64(1), "should have at least 1 successful tier1 maintenance run")
			assert.GreaterOrEqual(t, tier2Maint, float64(1), "should have at least 1 successful tier2 maintenance run")

			return true, nil
		},
		wait.WithTimeout(90*time.Second),
		wait.WithInterval(10*time.Second),
	)
	require.NoError(t, err,
		`relay/maintenance success metrics (klio_server_backup_{relay,maintenance}_total) not found within timeout`)
}

// assertOTELTracesReceived verifies that the OTEL Collector received expected traces.
// It parses the collector's debug exporter logs to find trace spans.
func assertOTELTracesReceived(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
	scenario *otelMetricsScenario,
) {
	t.Helper()

	r, err := resources.New(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create resources client")

	// Get the OTEL Collector pod
	clientset, err := kubernetes.NewForConfig(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create kubernetes clientset")

	podList, err := clientset.CoreV1().Pods(scenario.namespace.Name).List(ctx, metav1.ListOptions{
		LabelSelector: "app=" + otel.CollectorName,
	})
	require.NoError(t, err, "failed to list OTEL collector pods")
	require.Len(t, podList.Items, 1, "expected exactly one OTEL collector pod")

	collectorPod := &podList.Items[0]

	t.Log("Fetching traces from OTEL Collector debug logs")

	// Get collector logs (traces are exported via debug exporter), keeping
	// only the spans, since the same exporter also prints the log records
	collectorLogs, err := pods.GetLogs(ctx, r, collectorPod, "collector")
	require.NoError(t, err, "failed to get OTEL collector logs")
	logs := strings.Join(debugExporterBlocks(collectorLogs, "ResourceSpans #"), "")

	// Verify backup lifecycle spans are present
	t.Log("Verifying backup lifecycle spans")

	expectedSpans := []string{
		"backup",
		"backup_run",
		"backup_verify",
	}

	for _, span := range expectedSpans {
		assert.Contains(t, logs, span,
			"expected span %q not found in OTEL collector logs", span)
	}

	// Verify Kopia's own spans are exported to the same collector. Klio
	// enables Kopia's OTLP/gRPC trace exporter when its traces use gRPC.
	//
	// These checks match raw substrings in the collector's debug-exporter output
	// and are therefore coupled to two things that can change on a dependency
	// bump:
	//   - the debug exporter's detailed-verbosity formatting (the service.name
	//     value "kopia" renders as "Str(kopia)"), governed by the collector image
	//     pinned in otel_collector.yaml;
	//   - Kopia's internal span names ("OpenRepository", "UploadDir"), defined in
	//     the cloudnative-pg/kopia fork.
	// If this starts failing after upgrading the collector image or the Kopia
	// fork, re-derive the expected strings from the collector logs rather than
	// assuming a regression in trace export.
	t.Log("Verifying Kopia repository spans")

	assert.Contains(t, logs, "Str(kopia)",
		"expected Kopia spans (service.name=kopia) not found in OTEL collector logs")

	kopiaSpans := []string{
		"OpenRepository",
		"UploadDir",
	}

	for _, span := range kopiaSpans {
		assert.Contains(t, logs, span,
			"expected Kopia span %q not found in OTEL collector logs", span)
	}

	// Verify resource attributes are present
	t.Log("Verifying resource attributes in traces")

	expectedAttributes := []string{
		"service.name",
		"telemetry.sdk.language",
		"telemetry.sdk.name",
	}

	for _, attr := range expectedAttributes {
		assert.Contains(t, logs, attr,
			"expected resource attribute %q not found in OTEL collector logs", attr)
	}

	// Verify trace context propagation.
	// The OTEL collector debug exporter formats span fields as "Trace ID" and "Parent ID".
	assert.Contains(t, logs, "Trace ID",
		"expected TraceID in trace output")
	assert.Contains(t, logs, "Parent ID",
		"expected SpanID in trace output")

	t.Log("OTEL traces verification completed successfully")
}

// assertGetWALExitExportsLogs runs `klio get-wal` for a WAL file the server
// does not have in the plugin sidecar of the primary. The command exits
// with code 4 right after logging it, so its record reaches the collector
// only if the command exports its logs before exiting.
func assertGetWALExitExportsLogs(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
	scenario *otelMetricsScenario,
) {
	t.Helper()

	r, err := resources.New(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create resources client")

	var cluster cnpgv1.Cluster
	require.NoError(t, r.Get(ctx, scenario.cnpgCluster.Name, scenario.namespace.Name, &cluster),
		"failed to get the CNPG cluster")

	var stdout, stderr bytes.Buffer
	err = r.ExecInPod(ctx, scenario.namespace.Name, cluster.Status.CurrentPrimary, cnpgi.KlioPluginContainerName,
		[]string{
			"klio", "get-wal",
			"--config", path.Join(klioconfig.KlioConfigDir, klioconfig.ArchiveConfigKey),
			"--log-level", "debug",
			"000000010000000A00000001", "/tmp/missing-wal",
		}, &stdout, &stderr)
	require.ErrorContains(t, err, "exit code 4", "get-wal must report the missing WAL file; stderr: %s", stderr.String())

	assertOTELLogsReceived(ctx, t, cfg, scenario.namespace.Name, otel.CollectorName,
		otelLogRecord{service: "klio-sidecar", body: "Missing WAL file, exiting with error code 4", onPod: true},
	)
}

// debugExporterBlocks splits the output of the collector's debug exporter
// into one block per exported resource of the signal whose blocks start with
// header, such as "ResourceSpans #" or "ResourceLog #". A block ends where
// the collector writes its next log line.
func debugExporterBlocks(collectorLogs, header string) []string {
	parts := strings.Split(collectorLogs, header)[1:]
	for i := range parts {
		parts[i], _, _ = strings.Cut(parts[i], "\tinfo\t")
	}

	return parts
}

// otelLogRecord identifies an exported log record by its message and by the
// service.name of the process that exported it. onPod also requires the
// k8s.pod.name resource attribute, which Klio sets from POD_NAME.
type otelLogRecord struct {
	service string
	body    string
	onPod   bool
}

// assertOTELLogsReceived waits until the collector's debug exporter prints
// every expected log record under the resource of the process exporting it.
func assertOTELLogsReceived(
	ctx context.Context,
	t *testing.T,
	cfg *envconf.Config,
	namespace string,
	collectorLabel string,
	expected ...otelLogRecord,
) {
	t.Helper()

	r, err := resources.New(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create resources client")
	clientset, err := kubernetes.NewForConfig(cfg.Client().RESTConfig())
	require.NoError(t, err, "failed to create kubernetes clientset")

	missing := expected
	err = wait.For(
		func(ctx context.Context) (bool, error) {
			podList, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
				LabelSelector: "app=" + collectorLabel,
			})
			if err != nil || len(podList.Items) != 1 {
				return false, nil //nolint:nilerr // retry until the collector pod is listed
			}
			collectorLogs, err := pods.GetLogs(ctx, r, &podList.Items[0], "collector")
			if err != nil {
				return false, nil //nolint:nilerr // retry on transient errors
			}

			blocks := debugExporterBlocks(collectorLogs, "ResourceLog #")
			missing = slices.DeleteFunc(slices.Clone(expected), func(record otelLogRecord) bool {
				return slices.ContainsFunc(blocks, func(block string) bool {
					return strings.Contains(block, "-> service.name: Str("+record.service+")") &&
						(!record.onPod || strings.Contains(block, "-> k8s.pod.name: Str(")) &&
						strings.Contains(block, "Body: Str("+record.body+")")
				})
			})

			return len(missing) == 0, nil
		},
		wait.WithContext(ctx),
		wait.WithTimeout(2*time.Minute),
		wait.WithInterval(5*time.Second),
	)
	require.NoError(t, err, "log records not exported to the OTEL collector: %v", missing)
}

// OTELMetricsAndTraces returns a BackupFeature that tests OTEL metrics and traces collection.
func OTELMetricsAndTraces(namespace string) *machineryFeatures.BackupFeature {
	scenario := newOTELMetricsScenario(namespace)

	return machineryFeatures.NewBackupFeature(machineryFeatures.BackupFeatureConfig{
		Name:     "OTELMetricsAndTraces",
		Setup:    scenario.Setup,
		Teardown: scenario.Teardown,
		Backup:   scenario.backup,
		PostBackupAssert: func(ctx context.Context, t *testing.T, cfg *envconf.Config, _ *cnpgv1.Backup) {
			t.Helper()
			// Wait a bit for telemetry to be exported
			time.Sleep(10 * time.Second)
			assertOTELMetricsReceived(ctx, t, cfg, scenario)
			assertOTELServerBackupMetrics(ctx, t, cfg, scenario)
			assertOTELTracesReceived(ctx, t, cfg, scenario)
			// The backup run command is a short-lived process spawned by the
			// sidecar: its record reaches the collector only if the command
			// exports its logs before exiting.
			assertOTELLogsReceived(ctx, t, cfg, scenario.namespace.Name, otel.CollectorName,
				otelLogRecord{service: "klio-server", body: "Starting Klio server", onPod: true},
				otelLogRecord{service: "klio-sidecar", body: "Starting Klio backup", onPod: true},
				otelLogRecord{
					service: "klio-sidecar",
					body:    "Backup completed, triggered synchronization to tier2 if available",
					onPod:   true,
				},
			)
			assertGetWALExitExportsLogs(ctx, t, cfg, scenario)
			// Runs last: it deletes the Klio server and triggers a failing
			// backup, so it must follow the success-path assertions above
			// (which require failures to be zero).
			assertRepositoryErrorFailureCategory(ctx, t, cfg, scenario)
			// The failing backup run exits with the code of its failure
			// category, after exporting the record of the failure.
			assertOTELLogsReceived(ctx, t, cfg, scenario.namespace.Name, otel.CollectorName,
				otelLogRecord{service: "klio-sidecar", body: "command failed", onPod: true},
			)
		},
		BackupTimeout: 2 * time.Minute,
	})
}
