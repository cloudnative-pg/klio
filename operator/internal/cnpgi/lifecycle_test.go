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

package cnpgi

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	"github.com/cloudnative-pg/cnpg-i/pkg/lifecycle"
	jsonpatch "github.com/evanphx/json-patch/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kliov1alpha1 "github.com/cloudnative-pg/klio/operator/api/v1alpha1"
	"github.com/cloudnative-pg/klio/operator/internal/klioconfig"
)

const (
	testPodName          = "test-pod"
	testClusterName      = "test-cluster"
	testClusterNamespace = "test-namespace"

	argPodName          = "--pod-name"
	argClusterName      = "--cluster-name"
	argClusterNamespace = "--cluster-namespace"
	argConfig           = "--config"

	expectedArchiveConfigPath = "/var/lib/postgresql/klio/klio-archive"
)

// makeTestClientIdentity returns a TLSIdentity referencing the standard
// test client secret.
func makeTestClientIdentity() kliov1alpha1.TLSIdentity {
	return kliov1alpha1.TLSIdentity{
		Volume: kliov1alpha1.VolumeSource{
			Projected: &corev1.ProjectedVolumeSource{
				Sources: []corev1.VolumeProjection{{
					Secret: &corev1.SecretProjection{
						Name: "client-secret",
					},
				}},
			},
		},
		CertPath: "tls.crt",
		KeyPath:  "tls.key",
	}
}

// makeTestServerCA returns a VolumeFileReference referencing the standard test
// server CA secret.
func makeTestServerCA() kliov1alpha1.VolumeFileReference {
	return kliov1alpha1.VolumeFileReference{
		Volume: kliov1alpha1.VolumeSource{
			Projected: &corev1.ProjectedVolumeSource{
				Sources: []corev1.VolumeProjection{{
					Secret: &corev1.SecretProjection{
						Name: "server-ca",
						Items: []corev1.KeyToPath{
							{Key: "ca.crt", Path: "ca.crt"},
						},
					},
				}},
			},
		},
		Path: "ca.crt",
	}
}

func TestCnpgGroupVersion(t *testing.T) {
	defaultGroup := cnpgv1.SchemeGroupVersion.Group
	defaultVersion := cnpgv1.SchemeGroupVersion.Version

	tests := []struct {
		name            string
		cluster         *cnpgv1.Cluster
		expectedGroup   string
		expectedVersion string
	}{
		{
			name: "both set in TypeMeta",
			cluster: &cnpgv1.Cluster{
				APIVersion: "custom.example.io/v2",
				Kind:       "Cluster",
			},
			expectedGroup:   "custom.example.io",
			expectedVersion: "v2",
		},
		{
			name:            "both empty falls back to defaults",
			cluster:         &cnpgv1.Cluster{},
			expectedGroup:   defaultGroup,
			expectedVersion: defaultVersion,
		},
		{
			name: "only group empty falls back to default group",
			cluster: &cnpgv1.Cluster{
				APIVersion: "v3",
				Kind:       "Cluster",
			},
			expectedGroup:   defaultGroup,
			expectedVersion: "v3",
		},
		{
			name: "only version empty falls back to default version",
			cluster: &cnpgv1.Cluster{
				APIVersion: "custom.example.io/",
				Kind:       "Cluster",
			},
			expectedGroup:   "custom.example.io",
			expectedVersion: defaultVersion,
		},
		{
			name: "standard CNPG APIVersion",
			cluster: &cnpgv1.Cluster{
				APIVersion: cnpgv1.SchemeGroupVersion.String(),
				Kind:       "Cluster",
			},
			expectedGroup:   defaultGroup,
			expectedVersion: defaultVersion,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			group, version := cnpgGroupVersion(tt.cluster)
			assert.Equal(t, tt.expectedGroup, group)
			assert.Equal(t, tt.expectedVersion, version)
		})
	}
}

func TestFindUserContainer(t *testing.T) {
	tests := []struct {
		name              string
		containerName     string
		customContainers  []corev1.Container
		expectedContainer corev1.Container
	}{
		{
			name:          "container found",
			containerName: KlioPluginContainerName,
			customContainers: []corev1.Container{
				{
					Name:  KlioPluginContainerName,
					Image: "custom-image:latest",
					Resources: corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceMemory: resource.MustParse("512Mi"),
						},
					},
				},
			},
			expectedContainer: corev1.Container{
				Name:  KlioPluginContainerName,
				Image: "custom-image:latest",
				Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{
						corev1.ResourceMemory: resource.MustParse("512Mi"),
					},
				},
			},
		},
		{
			name:          "container not found",
			containerName: KlioPluginContainerName,
			customContainers: []corev1.Container{
				{
					Name:  "other-container",
					Image: "other-image:latest",
				},
			},
			expectedContainer: corev1.Container{Name: KlioPluginContainerName},
		},
		{
			name:              "empty list",
			containerName:     KlioPluginContainerName,
			customContainers:  []corev1.Container{},
			expectedContainer: corev1.Container{Name: KlioPluginContainerName},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := findUserContainer(tt.containerName, tt.customContainers)
			assert.Equal(t, tt.expectedContainer, result)
		})
	}
}

func TestSidecarImage(t *testing.T) {
	tests := []struct {
		name          string
		relatedImage  string
		sidecarImage  string
		expectedImage string
	}{
		{
			name:          "only SIDECAR_IMAGE set",
			sidecarImage:  "ghcr.io/cloudnative-pg/klio:v1",
			expectedImage: "ghcr.io/cloudnative-pg/klio:v1",
		},
		{
			name:          "RELATED_IMAGE_SIDECAR wins when both are set",
			relatedImage:  "ghcr.io/cloudnative-pg/klio@sha256:abc",
			sidecarImage:  "ghcr.io/cloudnative-pg/klio:v1",
			expectedImage: "ghcr.io/cloudnative-pg/klio@sha256:abc",
		},
		{
			name:          "empty RELATED_IMAGE_SIDECAR falls back",
			relatedImage:  "",
			sidecarImage:  "ghcr.io/cloudnative-pg/klio:v1",
			expectedImage: "ghcr.io/cloudnative-pg/klio:v1",
		},
		{
			name:          "neither set",
			expectedImage: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("RELATED_IMAGE_SIDECAR", tt.relatedImage)
			t.Setenv("SIDECAR_IMAGE", tt.sidecarImage)

			assert.Equal(t, tt.expectedImage, sidecarImage())
		})
	}
}

func TestEnsureEnvVar(t *testing.T) {
	tests := []struct {
		name        string
		envVars     []corev1.EnvVar
		newEnvVar   corev1.EnvVar
		expectedEnv []corev1.EnvVar
	}{
		{
			name: "add new env var",
			envVars: []corev1.EnvVar{
				{Name: "EXISTING_VAR", Value: "existing"},
			},
			newEnvVar: corev1.EnvVar{Name: "NEW_VAR", Value: "new"},
			expectedEnv: []corev1.EnvVar{
				{Name: "EXISTING_VAR", Value: "existing"},
				{Name: "NEW_VAR", Value: "new"},
			},
		},
		{
			name: "replace existing env var",
			envVars: []corev1.EnvVar{
				{Name: "EXISTING_VAR", Value: "old"},
			},
			newEnvVar: corev1.EnvVar{Name: "EXISTING_VAR", Value: "new"},
			expectedEnv: []corev1.EnvVar{
				{Name: "EXISTING_VAR", Value: "new"},
			},
		},
		{
			name:      "add to empty list",
			envVars:   []corev1.EnvVar{},
			newEnvVar: corev1.EnvVar{Name: "NEW_VAR", Value: "new"},
			expectedEnv: []corev1.EnvVar{
				{Name: "NEW_VAR", Value: "new"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ensureEnvVar(tt.envVars, tt.newEnvVar)
			assert.Equal(t, tt.expectedEnv, result)
		})
	}
}

//nolint:dupl // Similar test structure for different merge functions is acceptable
func TestMergeEnvironmentVariables(t *testing.T) {
	t.Run("merge without duplicates", func(t *testing.T) {
		giver := corev1.Container{
			Env: []corev1.EnvVar{
				{Name: "VAR1", Value: "value1"},
				{Name: "VAR2", Value: "value2"},
			},
		}
		receiver := corev1.Container{
			Env: []corev1.EnvVar{{Name: "VAR3", Value: "value3"}},
		}
		mergeEnvironmentVariables(giver, &receiver)
		assert.Equal(t, []corev1.EnvVar{
			{Name: "VAR3", Value: "value3"},
			{Name: "VAR1", Value: "value1"},
			{Name: "VAR2", Value: "value2"},
		}, receiver.Env)
	})

	t.Run("skip duplicates", func(t *testing.T) {
		giver := corev1.Container{
			Env: []corev1.EnvVar{
				{Name: "VAR1", Value: "giver-value"},
				{Name: "VAR2", Value: "value2"},
			},
		}
		receiver := corev1.Container{
			Env: []corev1.EnvVar{{Name: "VAR1", Value: "receiver-value"}},
		}
		mergeEnvironmentVariables(giver, &receiver)
		assert.Equal(t, []corev1.EnvVar{
			{Name: "VAR1", Value: "receiver-value"},
			{Name: "VAR2", Value: "value2"},
		}, receiver.Env)
	})

	t.Run("merge into empty receiver", func(t *testing.T) {
		giver := corev1.Container{Env: []corev1.EnvVar{{Name: "VAR1", Value: "value1"}}}
		receiver := corev1.Container{Env: []corev1.EnvVar{}}
		mergeEnvironmentVariables(giver, &receiver)
		assert.Equal(t, []corev1.EnvVar{{Name: "VAR1", Value: "value1"}}, receiver.Env)
	})

	t.Run("merge from empty giver", func(t *testing.T) {
		giver := corev1.Container{Env: []corev1.EnvVar{}}
		receiver := corev1.Container{
			Env: []corev1.EnvVar{{Name: "VAR1", Value: "receiver-value"}},
		}
		mergeEnvironmentVariables(giver, &receiver)
		assert.Equal(t, []corev1.EnvVar{
			{Name: "VAR1", Value: "receiver-value"},
		}, receiver.Env)
	})
}

//nolint:dupl // Similar test structure for different merge functions is acceptable
func TestMergeVolumeMounts(t *testing.T) {
	t.Run("merge without duplicates", func(t *testing.T) {
		giver := corev1.Container{
			VolumeMounts: []corev1.VolumeMount{
				{Name: "mount1", MountPath: "/path1"},
				{Name: "mount2", MountPath: "/path2"},
			},
		}
		receiver := corev1.Container{
			VolumeMounts: []corev1.VolumeMount{{Name: "mount3", MountPath: "/path3"}},
		}
		mergeVolumeMounts(giver, &receiver)
		assert.Equal(t, []corev1.VolumeMount{
			{Name: "mount3", MountPath: "/path3"},
			{Name: "mount1", MountPath: "/path1"},
			{Name: "mount2", MountPath: "/path2"},
		}, receiver.VolumeMounts)
	})

	t.Run("skip duplicates by name", func(t *testing.T) {
		giver := corev1.Container{
			VolumeMounts: []corev1.VolumeMount{
				{Name: "mount1", MountPath: "/giver/path"},
				{Name: "mount2", MountPath: "/path2"},
			},
		}
		receiver := corev1.Container{
			VolumeMounts: []corev1.VolumeMount{{Name: "mount1", MountPath: "/receiver/path"}},
		}
		mergeVolumeMounts(giver, &receiver)
		assert.Equal(t, []corev1.VolumeMount{
			{Name: "mount1", MountPath: "/receiver/path"},
			{Name: "mount2", MountPath: "/path2"},
		}, receiver.VolumeMounts)
	})

	t.Run("merge into empty receiver", func(t *testing.T) {
		giver := corev1.Container{VolumeMounts: []corev1.VolumeMount{{Name: "mount1", MountPath: "/path1"}}}
		receiver := corev1.Container{VolumeMounts: []corev1.VolumeMount{}}
		mergeVolumeMounts(giver, &receiver)
		assert.Equal(t, []corev1.VolumeMount{{Name: "mount1", MountPath: "/path1"}}, receiver.VolumeMounts)
	})

	t.Run("merge from empty giver", func(t *testing.T) {
		giver := corev1.Container{VolumeMounts: []corev1.VolumeMount{}}
		receiver := corev1.Container{
			VolumeMounts: []corev1.VolumeMount{{Name: "mount1", MountPath: "/receiver/path"}},
		}
		mergeVolumeMounts(giver, &receiver)
		assert.Equal(t, []corev1.VolumeMount{
			{Name: "mount1", MountPath: "/receiver/path"},
		}, receiver.VolumeMounts)
	})
}

func TestBuildInstanceSidecarTemplate(t *testing.T) {
	pod := &corev1.Pod{}
	pod.Name = testPodName

	cluster := &cnpgv1.Cluster{}
	cluster.Name = testClusterName
	cluster.Namespace = testClusterNamespace

	t.Run("with user customizations", func(t *testing.T) {
		clusterPC := &kliov1alpha1.PluginConfiguration{
			Spec: kliov1alpha1.PluginConfigurationSpec{
				Containers: []corev1.Container{
					{
						Name:  KlioPluginContainerName,
						Image: "custom-image:latest",
						Resources: corev1.ResourceRequirements{
							Limits: corev1.ResourceList{
								corev1.ResourceMemory: resource.MustParse("512Mi"),
							},
						},
						// Add custom env and mounts to check preservation
						Env: []corev1.EnvVar{
							{Name: "CUSTOM_VAR", Value: "custom-value"},
						},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "custom-mount", MountPath: "/custom/path"},
						},
					},
				},
			},
		}

		result := buildInstanceSidecarTemplate(pod.Name, cluster, clusterPC, true)

		// Klio required values are set
		assert.Equal(t, KlioPluginContainerName, result.Name)
		assert.Equal(t, []string{
			"cnpgi",
			"instance",
			argPodName, testPodName,
			argClusterName, testClusterName,
			argClusterNamespace, testClusterNamespace,
			argConfig, expectedArchiveConfigPath,
		}, result.Args)
		assertContainerNameEnvVar(t, result)

		// User customizations are preserved
		assert.Equal(t, "custom-image:latest", result.Image)
		assert.Equal(t, resource.MustParse("512Mi"), result.Resources.Limits[corev1.ResourceMemory])
		assert.Len(t, result.VolumeMounts, 1, "Custom volume mount should be preserved")
		assert.Equal(t, "custom-mount", result.VolumeMounts[0].Name)

		// Check custom env is preserved
		customVarFound := false
		for _, env := range result.Env {
			if env.Name == "CUSTOM_VAR" {
				assert.Equal(t, "custom-value", env.Value)
				customVarFound = true
			}
		}
		assert.True(t, customVarFound, "CUSTOM_VAR was not preserved")
	})

	t.Run("with tier2 backup enabled", func(t *testing.T) {
		clusterPC := &kliov1alpha1.PluginConfiguration{
			Spec: kliov1alpha1.PluginConfigurationSpec{
				Tier2: &kliov1alpha1.Tier2PluginConfiguration{
					EnableBackup:   true,
					EnableRecovery: true,
				},
			},
		}

		result := buildInstanceSidecarTemplate(pod.Name, cluster, clusterPC, true)

		assert.Equal(t, KlioPluginContainerName, result.Name)
		assert.Equal(t, []string{
			"cnpgi",
			"instance",
			argPodName, testPodName,
			argClusterName, testClusterName,
			argClusterNamespace, testClusterNamespace,
			argConfig, expectedArchiveConfigPath,
		}, result.Args)
		assert.NotContains(t, result.Args, "--tier1")
		assert.NotContains(t, result.Args, "--enable-tier2-backup")
		assert.NotContains(t, result.Args, "--enable-tier2-recovery")
		assertContainerNameEnvVar(t, result)
	})

	t.Run("with nil tier2", func(t *testing.T) {
		clusterPC := &kliov1alpha1.PluginConfiguration{
			Spec: kliov1alpha1.PluginConfigurationSpec{},
		}

		result := buildInstanceSidecarTemplate(pod.Name, cluster, clusterPC, true)

		assert.Equal(t, KlioPluginContainerName, result.Name)
		assert.Equal(t, []string{
			"cnpgi",
			"instance",
			argPodName, testPodName,
			argClusterName, testClusterName,
			argClusterNamespace, testClusterNamespace,
			argConfig, expectedArchiveConfigPath,
		}, result.Args)
		assert.NotContains(t, result.Args, "--tier1")
		assert.NotContains(t, result.Args, "--enable-tier2-backup")
		assert.NotContains(t, result.Args, "--enable-tier2-recovery")
		assertContainerNameEnvVar(t, result)
	})

	t.Run("with nil clusterPC", func(t *testing.T) {
		result := buildInstanceSidecarTemplate(pod.Name, cluster, nil, true)

		assert.Equal(t, KlioPluginContainerName, result.Name)
		assert.Equal(t, []string{
			"cnpgi",
			"instance",
			argPodName, testPodName,
			argClusterName, testClusterName,
			argClusterNamespace, testClusterNamespace,
			argConfig, expectedArchiveConfigPath,
		}, result.Args)
	})

	t.Run("without archiving", func(t *testing.T) {
		result := buildInstanceSidecarTemplate(pod.Name, cluster, nil, false)

		assert.Equal(t, KlioPluginContainerName, result.Name)
		assert.Equal(t, []string{
			"cnpgi",
			"instance",
			argPodName, testPodName,
			argClusterName, testClusterName,
			argClusterNamespace, testClusterNamespace,
		}, result.Args)
	})

	t.Run("with user customizations for different container", func(t *testing.T) {
		clusterPC := &kliov1alpha1.PluginConfiguration{
			Spec: kliov1alpha1.PluginConfigurationSpec{
				Containers: []corev1.Container{
					{
						Name:  "other-container", // This should be ignored
						Image: "custom-image:latest",
						Resources: corev1.ResourceRequirements{
							Limits: corev1.ResourceList{
								corev1.ResourceMemory: resource.MustParse("512Mi"),
							},
						},
					},
				},
			},
		}

		result := buildInstanceSidecarTemplate(pod.Name, cluster, clusterPC, true)

		// Should get the default template, not the custom one
		assert.Equal(t, KlioPluginContainerName, result.Name)
		assert.Equal(t, []string{
			"cnpgi",
			"instance",
			argPodName, testPodName,
			argClusterName, testClusterName,
			argClusterNamespace, testClusterNamespace,
			argConfig, expectedArchiveConfigPath,
		}, result.Args)
		assert.Empty(t, result.Image, "Image should not be set from non-matching container")
		assert.Nil(t, result.Resources.Limits, "Resources should not be set from non-matching container")
		assertContainerNameEnvVar(t, result)
	})
}

// assertContainerNameEnvVar is a helper to check that CONTAINER_NAME env var is set to "klio-plugin".
func assertContainerNameEnvVar(t *testing.T, container corev1.Container) {
	t.Helper()
	for _, env := range container.Env {
		if env.Name == "CONTAINER_NAME" {
			assert.Equal(t, KlioPluginContainerName, env.Value)
			return
		}
	}
	t.Errorf("CONTAINER_NAME env var not found")
}

func TestUserContainerCustomizationsPreserved(t *testing.T) {
	t.Run("user container with all customizations", func(t *testing.T) {
		customContainers := []corev1.Container{
			{
				Name:  KlioPluginContainerName,
				Image: "custom-image:v1.0",
				Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{
						corev1.ResourceMemory: resource.MustParse("1Gi"),
						corev1.ResourceCPU:    resource.MustParse("500m"),
					},
					Requests: corev1.ResourceList{
						corev1.ResourceMemory: resource.MustParse("512Mi"),
						corev1.ResourceCPU:    resource.MustParse("250m"),
					},
				},
				SecurityContext: &corev1.SecurityContext{
					RunAsUser:  new(int64(1000)),
					RunAsGroup: new(int64(1000)),
				},
				Env: []corev1.EnvVar{
					{Name: "CUSTOM_VAR", Value: "custom-value"},
				},
				VolumeMounts: []corev1.VolumeMount{
					{Name: "custom-mount", MountPath: "/custom/path"},
				},
				Ports: []corev1.ContainerPort{
					{Name: "metrics", ContainerPort: 9090},
				},
			},
		}

		result := findUserContainer(KlioPluginContainerName, customContainers)

		// Verify all customizations are preserved
		assert.Equal(t, KlioPluginContainerName, result.Name)
		assert.Equal(t, "custom-image:v1.0", result.Image)
		assert.Equal(t, resource.MustParse("1Gi"), result.Resources.Limits[corev1.ResourceMemory])
		assert.Equal(t, resource.MustParse("500m"), result.Resources.Limits[corev1.ResourceCPU])
		assert.Equal(t, resource.MustParse("512Mi"), result.Resources.Requests[corev1.ResourceMemory])
		assert.Equal(t, resource.MustParse("250m"), result.Resources.Requests[corev1.ResourceCPU])
		assert.NotNil(t, result.SecurityContext)
		assert.Equal(t, int64(1000), *result.SecurityContext.RunAsUser)
		assert.Equal(t, int64(1000), *result.SecurityContext.RunAsGroup)
		assert.Len(t, result.Env, 1)
		assert.Equal(t, "CUSTOM_VAR", result.Env[0].Name)
		assert.Equal(t, "custom-value", result.Env[0].Value)
		assert.Len(t, result.VolumeMounts, 1)
		assert.Equal(t, "custom-mount", result.VolumeMounts[0].Name)
		assert.Equal(t, "/custom/path", result.VolumeMounts[0].MountPath)
		assert.Len(t, result.Ports, 1)
		assert.Equal(t, "metrics", result.Ports[0].Name)
		assert.Equal(t, int32(9090), result.Ports[0].ContainerPort)
	})
}

// applyPatch applies a JSON patch from a lifecycle response to the original
// object and returns the patched result.
//
//nolint:ireturn
func applyPatch[T client.Object](t *testing.T, resp *lifecycle.OperatorLifecycleResponse, original T) T {
	t.Helper()

	patch, err := jsonpatch.DecodePatch(resp.GetJsonPatch())
	require.NoError(t, err, "failed to decode JSON patch")

	originalJSON, err := json.Marshal(original)
	require.NoError(t, err)

	patchedJSON, err := patch.Apply(originalJSON)
	require.NoError(t, err, "failed to apply JSON patch")

	result, ok := original.DeepCopyObject().(T)
	require.True(t, ok, "failed to cast patched object to original type")
	require.NoError(t, json.Unmarshal(patchedJSON, result))

	return result
}

// findSidecar returns the klio-plugin init container, or nil.
func findSidecar(pod *corev1.Pod) *corev1.Container {
	for i := range pod.Spec.InitContainers {
		if pod.Spec.InitContainers[i].Name == KlioPluginContainerName {
			return &pod.Spec.InitContainers[i]
		}
	}

	return nil
}

func newTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	require.NoError(t, kliov1alpha1.AddToScheme(s))
	require.NoError(t, cnpgv1.AddToScheme(s))
	require.NoError(t, corev1.AddToScheme(s))

	return s
}

func buildLifecycleRequest(
	t *testing.T,
	cluster *cnpgv1.Cluster,
	obj metav1.Object,
) *lifecycle.OperatorLifecycleRequest {
	t.Helper()
	clusterJSON, err := json.Marshal(cluster)
	require.NoError(t, err)
	objJSON, err := json.Marshal(obj)
	require.NoError(t, err)

	return &lifecycle.OperatorLifecycleRequest{
		OperationType: &lifecycle.OperatorOperationType{
			Type: lifecycle.OperatorOperationType_TYPE_CREATE,
		},
		ClusterDefinition: clusterJSON,
		ObjectDefinition:  objJSON,
	}
}

// clusterWithKlioPlugin returns a cluster with the Klio archive plugin
// referencing a PluginConfiguration named testPluginConfigName.
func clusterWithKlioPlugin() *cnpgv1.Cluster {
	const testPluginConfigName = "missing-plugin-config"
	return &cnpgv1.Cluster{
		APIVersion: cnpgv1.SchemeGroupVersion.String(),
		Kind:       "Cluster",
		Name:       testClusterName,
		Namespace:  testClusterNamespace,
		Spec: cnpgv1.ClusterSpec{
			Plugins: []cnpgv1.PluginConfiguration{
				{
					Name:    klioconfig.PluginName,
					Enabled: new(true),
					Parameters: map[string]string{
						klioconfig.PluginConfigurationRefParam: testPluginConfigName,
					},
				},
			},
		},
	}
}

func TestReconcilePodPluginSelection(t *testing.T) {
	scheme := newTestScheme(t)

	const (
		sourcePCName   = "source-pc"
		sourceCluster  = "source-cluster"
		targetPodName  = "replica-cluster-1"
		replicaCluster = "replica-cluster"
	)

	makeReplicaCluster := func(withArchive bool) *cnpgv1.Cluster {
		cluster := &cnpgv1.Cluster{
			APIVersion: cnpgv1.SchemeGroupVersion.String(),
			Kind:       "Cluster",
			Name:       replicaCluster,
			Namespace:  testClusterNamespace,
			Spec: cnpgv1.ClusterSpec{
				ReplicaCluster: &cnpgv1.ReplicaClusterConfiguration{
					Enabled: new(true),
					Source:  sourceCluster,
				},
				ExternalClusters: []cnpgv1.ExternalCluster{
					{
						Name: sourceCluster,
						PluginConfiguration: &cnpgv1.PluginConfiguration{
							Name:    klioconfig.PluginName,
							Enabled: new(true),
							Parameters: map[string]string{
								klioconfig.PluginConfigurationRefParam: sourcePCName,
							},
						},
					},
				},
			},
			Status: cnpgv1.ClusterStatus{
				TargetPrimary: targetPodName,
			},
		}

		if withArchive {
			cluster.Spec.Plugins = []cnpgv1.PluginConfiguration{
				{
					Name:    klioconfig.PluginName,
					Enabled: new(true),
					Parameters: map[string]string{
						klioconfig.PluginConfigurationRefParam: "archive-pc",
					},
				},
			}
		}

		return cluster
	}

	sourcePC := &kliov1alpha1.PluginConfiguration{
		Name:      sourcePCName,
		Namespace: testClusterNamespace,
		Spec: kliov1alpha1.PluginConfigurationSpec{
			ClusterName:   sourceCluster,
			ServerAddress: "klio-server.example.com",
			TLS: kliov1alpha1.PluginTLSConfiguration{
				ClientIdentity: makeTestClientIdentity(),
				ServerCA:       makeTestServerCA(),
			},
			Containers: []corev1.Container{
				{
					Name:  KlioPluginContainerName,
					Image: "source-image:latest",
				},
			},
		},
	}

	makePod := func(name string) *corev1.Pod {
		return &corev1.Pod{
			Kind: "Pod", APIVersion: "v1",
			Name:      name,
			Namespace: testClusterNamespace,
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{
					{Name: "postgres"},
				},
			},
		}
	}

	t.Run("no archive plugin and not a replica cluster returns nil", func(t *testing.T) {
		cluster := &cnpgv1.Cluster{
			APIVersion: cnpgv1.SchemeGroupVersion.String(),
			Kind:       "Cluster",
			Name:       testClusterName,
			Namespace:  testClusterNamespace,
			Spec:       cnpgv1.ClusterSpec{},
		}
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
		impl := LifecycleImplementation{Client: fakeClient}
		req := buildLifecycleRequest(t, cluster, makePod("pod-1"))

		resp, err := impl.reconcilePod(context.Background(), cluster, req)

		require.NoError(t, err)
		assert.Nil(t, resp)
	})

	t.Run("no archive plugin, replica cluster, non-designed-primary pod returns nil", func(t *testing.T) {
		cluster := makeReplicaCluster(false)
		fakeClient := fake.NewClientBuilder().
			WithScheme(scheme).
			WithObjects(sourcePC.DeepCopy()).
			Build()
		impl := LifecycleImplementation{Client: fakeClient}
		req := buildLifecycleRequest(t, cluster, makePod("replica-cluster-2"))

		resp, err := impl.reconcilePod(context.Background(), cluster, req)

		require.NoError(t, err)
		assert.Nil(t, resp, "non-primary pod should not get a sidecar")
	})

	t.Run("no archive plugin, replica cluster primary should take no configuration", func(t *testing.T) {
		cluster := makeReplicaCluster(false)
		pod := makePod(targetPodName)
		fakeClient := fake.NewClientBuilder().
			WithScheme(scheme).
			WithObjects(sourcePC.DeepCopy()).
			Build()
		impl := LifecycleImplementation{Client: fakeClient}
		req := buildLifecycleRequest(t, cluster, pod)

		resp, err := impl.reconcilePod(context.Background(), cluster, req)

		require.NoError(t, err)
		require.NotNil(t, resp, "primary pod of replica cluster should get a sidecar")

		patchedPod := applyPatch(t, resp, pod)
		sidecar := findSidecar(patchedPod)
		require.NotNil(t, sidecar, "sidecar init container should be present")
		assert.Equal(t, "source-image:latest", sidecar.Image,
			"sidecar should use the image from the source PluginConfiguration")
		assert.NotContains(t, sidecar.Args, argConfig,
			"non-archiving sidecar should not have --config")
	})

	t.Run("no archive plugin, replica cluster primary, source plugin missing returns nil", func(t *testing.T) {
		cluster := makeReplicaCluster(false)
		// No external cluster klio plugin configured.
		cluster.Spec.ExternalClusters = []cnpgv1.ExternalCluster{
			{Name: sourceCluster},
		}
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
		impl := LifecycleImplementation{Client: fakeClient}
		req := buildLifecycleRequest(t, cluster, makePod(targetPodName))

		resp, err := impl.reconcilePod(context.Background(), cluster, req)

		require.NoError(t, err)
		assert.Nil(t, resp, "should return nil when replica source has no klio plugin")
	})

	t.Run("archive plugin present takes precedence over replica source", func(t *testing.T) {
		cluster := makeReplicaCluster(true)
		pod := makePod(targetPodName)
		archivePC := &kliov1alpha1.PluginConfiguration{
			Name:      "archive-pc",
			Namespace: testClusterNamespace,
			Spec: kliov1alpha1.PluginConfigurationSpec{
				ClusterName:   replicaCluster,
				ServerAddress: "klio-server.example.com",
				TLS: kliov1alpha1.PluginTLSConfiguration{
					ClientIdentity: makeTestClientIdentity(),
					ServerCA:       makeTestServerCA(),
				},
				Containers: []corev1.Container{
					{
						Name:  KlioPluginContainerName,
						Image: "archive-image:latest",
					},
				},
			},
		}
		fakeClient := fake.NewClientBuilder().
			WithScheme(scheme).
			WithObjects(archivePC.DeepCopy(), sourcePC.DeepCopy()).
			Build()
		impl := LifecycleImplementation{Client: fakeClient}
		req := buildLifecycleRequest(t, cluster, pod)

		resp, err := impl.reconcilePod(context.Background(), cluster, req)

		require.NoError(t, err)
		require.NotNil(t, resp)

		patchedPod := applyPatch(t, resp, pod)
		sidecar := findSidecar(patchedPod)
		require.NotNil(t, sidecar, "sidecar init container should be present")
		assert.Equal(t, "archive-image:latest", sidecar.Image,
			"sidecar should use the image from the archive PluginConfiguration, not the source")
		assert.Contains(t, sidecar.Args, "/var/lib/postgresql/klio/"+klioconfig.ArchiveConfigKey,
			"sidecar config path should reference the archive key")
	})
}

func TestReconcilePodRequeue(t *testing.T) {
	scheme := newTestScheme(t)

	t.Run("returns error when PluginConfiguration does not exist", func(t *testing.T) {
		cluster := clusterWithKlioPlugin()
		fakeClient := fake.NewClientBuilder().
			WithScheme(scheme).
			Build()

		impl := LifecycleImplementation{Client: fakeClient}
		pod := &corev1.Pod{
			Kind: "Pod", APIVersion: "v1",
			Name:      "my-cluster-1",
			Namespace: testClusterNamespace,
		}
		req := buildLifecycleRequest(t, cluster, pod)

		resp, err := impl.reconcilePod(context.Background(), cluster, req)

		require.Error(t, err, "missing PluginConfiguration must return an error")
		assert.Nil(t, resp)
		assert.True(t, klioconfig.IsPluginConfigurationNotFound(err))
	})

	t.Run("propagates non-NotFound errors instead of requeuing", func(t *testing.T) {
		cluster := clusterWithKlioPlugin()
		injectedErr := errors.New("simulated API server unavailable")
		fakeClient := interceptor.NewClient(
			fake.NewClientBuilder().WithScheme(scheme).Build(),
			interceptor.Funcs{
				Get: func(
					ctx context.Context, c client.WithWatch,
					key client.ObjectKey, obj client.Object,
					opts ...client.GetOption,
				) error {
					if _, ok := obj.(*kliov1alpha1.PluginConfiguration); ok {
						return injectedErr
					}

					return c.Get(ctx, key, obj, opts...)
				},
			},
		)

		impl := LifecycleImplementation{Client: fakeClient}
		pod := &corev1.Pod{
			Kind: "Pod", APIVersion: "v1",
			Name:      "my-cluster-1",
			Namespace: testClusterNamespace,
		}
		req := buildLifecycleRequest(t, cluster, pod)

		resp, err := impl.reconcilePod(context.Background(), cluster, req)

		require.Error(t, err, "non-NotFound errors must propagate")
		assert.Nil(t, resp)
		assert.ErrorContains(t, err, "simulated API server unavailable")
	})

	t.Run("cluster without Klio plugin returns nil (no requeue)", func(t *testing.T) {
		cluster := &cnpgv1.Cluster{
			APIVersion: cnpgv1.SchemeGroupVersion.String(),
			Kind:       "Cluster",
			Name:       "no-plugin-cluster",
			Namespace:  testClusterNamespace,
			Spec:       cnpgv1.ClusterSpec{},
		}
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()

		impl := LifecycleImplementation{Client: fakeClient}
		pod := &corev1.Pod{
			Kind: "Pod", APIVersion: "v1",
			Name:      "no-plugin-cluster-1",
			Namespace: testClusterNamespace,
		}
		req := buildLifecycleRequest(t, cluster, pod)

		resp, err := impl.reconcilePod(context.Background(), cluster, req)

		require.NoError(t, err)
		assert.Nil(t, resp, "cluster without Klio plugin should return nil response")
	})
}

func TestReconcileJobRequeue(t *testing.T) {
	scheme := newTestScheme(t)

	t.Run("returns error when archive PluginConfiguration is missing", func(t *testing.T) {
		cluster := clusterWithKlioPlugin()
		fakeClient := fake.NewClientBuilder().
			WithScheme(scheme).
			Build()

		impl := LifecycleImplementation{Client: fakeClient}
		req := buildLifecycleRequest(t, cluster, &corev1.Pod{
			Kind: "Pod", APIVersion: "v1",
			Name: "dummy", Namespace: testClusterNamespace,
		})

		resp, err := impl.reconcileJob(context.Background(), cluster, req)

		require.Error(t, err, "missing PluginConfiguration must return an error")
		assert.Nil(t, resp)
		assert.True(t, klioconfig.IsPluginConfigurationNotFound(err))
	})

	t.Run("propagates non-NotFound errors instead of requeuing", func(t *testing.T) {
		cluster := clusterWithKlioPlugin()
		injectedErr := errors.New("simulated etcd timeout")
		fakeClient := interceptor.NewClient(
			fake.NewClientBuilder().WithScheme(scheme).Build(),
			interceptor.Funcs{
				Get: func(
					ctx context.Context, c client.WithWatch,
					key client.ObjectKey, obj client.Object,
					opts ...client.GetOption,
				) error {
					if _, ok := obj.(*kliov1alpha1.PluginConfiguration); ok {
						return injectedErr
					}

					return c.Get(ctx, key, obj, opts...)
				},
			},
		)

		impl := LifecycleImplementation{Client: fakeClient}
		req := buildLifecycleRequest(t, cluster, &corev1.Pod{
			Kind: "Pod", APIVersion: "v1",
			Name: "dummy", Namespace: testClusterNamespace,
		})

		resp, err := impl.reconcileJob(context.Background(), cluster, req)

		require.Error(t, err, "non-NotFound errors must propagate")
		assert.Nil(t, resp)
		assert.ErrorContains(t, err, "simulated etcd timeout")
	})
}

func TestKlioRequiredValuesOverride(t *testing.T) {
	t.Run("klio required values override user values", func(t *testing.T) {
		// Start with user container that has conflicting values
		userContainer := corev1.Container{
			Name: KlioPluginContainerName,
			Args: []string{"wrong", "args"},
			Env: []corev1.EnvVar{
				{Name: "CUSTOM_VAR", Value: "custom"},
				{Name: "CONTAINER_NAME", Value: "wrong-value"},
			},
		}

		// Simulate what buildInstanceSidecarTemplate does
		sidecar := userContainer
		sidecar.Name = KlioPluginContainerName       // Klio overrides name
		sidecar.Args = []string{"cnpgi", "instance"} // Klio overrides args
		sidecar.Env = ensureEnvVar(sidecar.Env, corev1.EnvVar{
			Name:  "CONTAINER_NAME",
			Value: KlioPluginContainerName,
		}) // Klio ensures its env var

		// Verify Klio required values are set
		assert.Equal(t, KlioPluginContainerName, sidecar.Name)
		assert.Equal(t, []string{"cnpgi", "instance"}, sidecar.Args)

		// Verify CONTAINER_NAME was overridden
		containerNameFound := false
		customVarFound := false
		for _, env := range sidecar.Env {
			if env.Name == "CONTAINER_NAME" {
				assert.Equal(t, KlioPluginContainerName, env.Value)
				containerNameFound = true
			}
			if env.Name == "CUSTOM_VAR" {
				assert.Equal(t, "custom", env.Value)
				customVarFound = true
			}
		}
		assert.True(t, containerNameFound, "CONTAINER_NAME should be set")
		assert.True(t, customVarFound, "CUSTOM_VAR should be preserved")
	})
}

func TestSidecarSecurityContext(t *testing.T) {
	t.Run("returns UID/GID 26 on vanilla Kubernetes", func(t *testing.T) {
		sc := sidecarSecurityContext(false)
		require.NotNil(t, sc)
		assert.Equal(t, int64(26), *sc.RunAsUser)
		assert.Equal(t, int64(26), *sc.RunAsGroup)
	})

	t.Run("returns nil on OpenShift", func(t *testing.T) {
		sc := sidecarSecurityContext(true)
		assert.Nil(t, sc)
	})
}

// TestSidecarStartupProbe asserts that the sidecar always gets the Klio
// startup handler, and that the timing fields set by the user are kept.
func TestSidecarStartupProbe(t *testing.T) {
	testCases := []struct {
		name             string
		probe            *corev1.Probe
		wantFailures     int32
		wantPeriod       int32
		wantInitialDelay int32
	}{
		{name: "default", wantFailures: 30, wantPeriod: 1},
		{
			name: "user handler is replaced, timing is kept",
			probe: &corev1.Probe{
				Exec:                &corev1.ExecAction{Command: []string{"true"}},
				FailureThreshold:    120,
				InitialDelaySeconds: 3,
			},
			wantFailures:     120,
			wantPeriod:       1,
			wantInitialDelay: 3,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			clusterPC := &kliov1alpha1.PluginConfiguration{
				Spec: kliov1alpha1.PluginConfigurationSpec{
					Containers: []corev1.Container{
						{Name: KlioPluginContainerName, StartupProbe: tc.probe},
					},
				},
			}

			sidecar := buildInstanceSidecarTemplate(testPodName, &cnpgv1.Cluster{}, clusterPC, true)
			probe := sidecar.StartupProbe
			require.NotNil(t, probe)
			assert.Equal(t, []string{"/usr/bin/klio", "cnpgi", "healthcheck"}, probe.Exec.Command)
			assert.Equal(t, tc.wantFailures, probe.FailureThreshold)
			assert.Equal(t, tc.wantPeriod, probe.PeriodSeconds)
			assert.Equal(t, tc.wantInitialDelay, probe.InitialDelaySeconds)
		})
	}
}

// TestBootstrapSidecar covers the sidecar injected while a cluster bootstraps
// from a Klio backup. It must be the same klio-plugin sidecar used afterwards,
// so a backup requested during recovery finds the backup capability (#268).
func TestBootstrapSidecar(t *testing.T) {
	scheme := newTestScheme(t)
	const (
		recoveryPCName = "recovery-pc"
		sourceName     = "source-cluster"
		archivePCName  = "archive-pc"
	)
	makeCluster := func(withArchive bool) *cnpgv1.Cluster {
		cluster := &cnpgv1.Cluster{
			APIVersion: cnpgv1.SchemeGroupVersion.String(),
			Kind:       "Cluster",
			Name:       testClusterName,
			Namespace:  testClusterNamespace,
			Spec: cnpgv1.ClusterSpec{
				Bootstrap: &cnpgv1.BootstrapConfiguration{
					Recovery: &cnpgv1.BootstrapRecovery{Source: sourceName},
				},
				ExternalClusters: []cnpgv1.ExternalCluster{
					{
						Name: sourceName,
						PluginConfiguration: &cnpgv1.PluginConfiguration{
							Name:    klioconfig.PluginName,
							Enabled: new(true),
							Parameters: map[string]string{
								klioconfig.PluginConfigurationRefParam: recoveryPCName,
							},
						},
					},
				},
			},
		}
		if withArchive {
			cluster.Spec.Plugins = []cnpgv1.PluginConfiguration{
				{
					Name:    klioconfig.PluginName,
					Enabled: new(true),
					Parameters: map[string]string{
						klioconfig.PluginConfigurationRefParam: archivePCName,
					},
				},
			}
		}

		return cluster
	}
	makePC := func(name, image string) *kliov1alpha1.PluginConfiguration {
		return &kliov1alpha1.PluginConfiguration{
			Name: name, Namespace: testClusterNamespace,
			Spec: kliov1alpha1.PluginConfigurationSpec{
				ClusterName:   testClusterName,
				ServerAddress: "klio-server.example.com",
				TLS: kliov1alpha1.PluginTLSConfiguration{
					ClientIdentity: makeTestClientIdentity(),
					ServerCA:       makeTestServerCA(),
				},
				Containers: []corev1.Container{
					{Name: KlioPluginContainerName, Image: image},
				},
			},
		}
	}
	makePod := func() *corev1.Pod {
		return &corev1.Pod{
			Kind: "Pod", APIVersion: "v1",
			Name:      testPodName,
			Namespace: testClusterNamespace,
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{Name: "postgres"}},
			},
		}
	}
	makeJob := func() *batchv1.Job {
		return &batchv1.Job{
			Kind: "Job", APIVersion: "batch/v1",
			Name:      testClusterName + "-1-full-recovery",
			Namespace: testClusterNamespace,
			Spec: batchv1.JobSpec{
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{"cnpg.io/jobRole": "full-recovery"},
					},
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{{Name: "full-recovery"}},
					},
				},
			},
		}
	}
	assertInstanceSidecar := func(t *testing.T, sidecar *corev1.Container) {
		t.Helper()
		require.NotNil(t, sidecar, "klio-plugin sidecar must be injected")
		require.Greater(t, len(sidecar.Args), 1)
		assert.Equal(t, []string{"cnpgi", "instance"}, sidecar.Args[:2],
			"bootstrap sidecar must run the full instance server")
		assert.NotContains(t, sidecar.Args, "restore")
	}

	t.Run("bootstrapping pod without archive gets the instance sidecar from the recovery PC", func(t *testing.T) {
		cluster := makeCluster(false)
		pod := makePod()
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).
			WithObjects(makePC(recoveryPCName, "recovery-image:latest")).Build()
		impl := LifecycleImplementation{Client: fakeClient}
		resp, err := impl.reconcilePod(context.Background(), cluster, buildLifecycleRequest(t, cluster, pod))
		require.NoError(t, err)
		require.NotNil(t, resp)
		patched := applyPatch(t, resp, pod)
		sidecar := findSidecar(patched)
		assertInstanceSidecar(t, sidecar)
		assert.Equal(t, "recovery-image:latest", sidecar.Image)
		assert.Contains(t, sidecar.Args, testPodName)
		assert.NotContains(t, sidecar.Args, argConfig, "no archive: nothing to watch or archive")
	})

	t.Run("bootstrapping pod with archive gets the archive-configured instance sidecar", func(t *testing.T) {
		cluster := makeCluster(true)
		pod := makePod()
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).
			WithObjects(
				makePC(recoveryPCName, "recovery-image:latest"),
				makePC(archivePCName, "archive-image:latest"),
			).Build()
		impl := LifecycleImplementation{Client: fakeClient}
		resp, err := impl.reconcilePod(context.Background(), cluster, buildLifecycleRequest(t, cluster, pod))
		require.NoError(t, err)
		require.NotNil(t, resp)
		patched := applyPatch(t, resp, pod)
		sidecar := findSidecar(patched)
		assertInstanceSidecar(t, sidecar)
		assert.Equal(t, "archive-image:latest", sidecar.Image)
		assert.Contains(t, sidecar.Args, expectedArchiveConfigPath)
	})

	t.Run("bootstrap spec equals steady-state spec so no rollout follows recovery", func(t *testing.T) {
		cluster := makeCluster(true)
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).
			WithObjects(
				makePC(recoveryPCName, "recovery-image:latest"),
				makePC(archivePCName, "archive-image:latest"),
			).Build()
		impl := LifecycleImplementation{Client: fakeClient}
		bootstrapPod := makePod()
		resp, err := impl.reconcilePod(context.Background(), cluster,
			buildLifecycleRequest(t, cluster, bootstrapPod))
		require.NoError(t, err)
		bootstrapped := applyPatch(t, resp, bootstrapPod)

		cluster.Status.CurrentPrimary = testPodName
		cluster.Status.TargetPrimary = testPodName
		steadyPod := makePod()
		resp, err = impl.reconcilePod(context.Background(), cluster,
			buildLifecycleRequest(t, cluster, steadyPod))
		require.NoError(t, err)
		steady := applyPatch(t, resp, steadyPod)
		assert.Equal(t, steady.Spec, bootstrapped.Spec)
	})

	t.Run("recovery through klio with missing ref returns an error", func(t *testing.T) {
		cluster := makeCluster(false)
		cluster.Spec.ExternalClusters[0].PluginConfiguration.Parameters = nil
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
		impl := LifecycleImplementation{Client: fakeClient}
		_, err := impl.reconcilePod(context.Background(), cluster, buildLifecycleRequest(t, cluster, makePod()))
		require.ErrorIs(t, err, errRecoveryPluginConfigurationMissing)
	})

	t.Run("recovery through klio with missing ref and an archive returns an error", func(t *testing.T) {
		cluster := makeCluster(true)
		cluster.Spec.ExternalClusters[0].PluginConfiguration.Parameters = nil
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).
			WithObjects(makePC(archivePCName, "archive-image:latest")).Build()
		impl := LifecycleImplementation{Client: fakeClient}
		_, err := impl.reconcilePod(context.Background(), cluster, buildLifecycleRequest(t, cluster, makePod()))
		require.ErrorIs(t, err, errRecoveryPluginConfigurationMissing)
	})

	t.Run("recovery through another plugin without archive gets no sidecar", func(t *testing.T) {
		cluster := makeCluster(false)
		cluster.Spec.ExternalClusters[0].PluginConfiguration.Name = "other.plugin.io"
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
		impl := LifecycleImplementation{Client: fakeClient}
		resp, err := impl.reconcilePod(context.Background(), cluster, buildLifecycleRequest(t, cluster, makePod()))
		require.NoError(t, err)
		assert.Nil(t, resp)
	})

	t.Run("recovery job gets the instance sidecar without a pod name", func(t *testing.T) {
		cluster := makeCluster(false)
		job := makeJob()
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).
			WithObjects(makePC(recoveryPCName, "recovery-image:latest")).Build()
		impl := LifecycleImplementation{Client: fakeClient}
		resp, err := impl.reconcileJob(context.Background(), cluster, buildLifecycleRequest(t, cluster, job))
		require.NoError(t, err)
		require.NotNil(t, resp)
		patched := applyPatch(t, resp, job)
		var sidecar *corev1.Container
		for i := range patched.Spec.Template.Spec.InitContainers {
			if patched.Spec.Template.Spec.InitContainers[i].Name == KlioPluginContainerName {
				sidecar = &patched.Spec.Template.Spec.InitContainers[i]
			}
		}
		assertInstanceSidecar(t, sidecar)
		assert.Equal(t, "recovery-image:latest", sidecar.Image)
		assert.NotContains(t, sidecar.Args, argPodName, "a job pod has no known name at spec time")
	})

	t.Run("recovery job through another plugin is left alone", func(t *testing.T) {
		cluster := makeCluster(true)
		cluster.Spec.ExternalClusters[0].PluginConfiguration.Name = "other.plugin.io"
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).
			WithObjects(makePC(archivePCName, "archive-image:latest")).Build()
		impl := LifecycleImplementation{Client: fakeClient}
		resp, err := impl.reconcileJob(context.Background(), cluster, buildLifecycleRequest(t, cluster, makeJob()))
		require.NoError(t, err)
		assert.Nil(t, resp)
	})
}
