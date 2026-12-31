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

package fakegcs

import (
	"net"
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	// Image is the fake-gcs-server container image.
	//nolint:godot
	// renovate image: datasource=docker depName=fsouza/fake-gcs-server versioning=docker
	Image = "fsouza/fake-gcs-server:1.56.1@sha256:797ce226d62f947c009dc40246b30cfb456b8473d8241407f9d6f2c04e4d69ef"

	// BucketName is the default bucket name.
	BucketName = "bucket"

	// port is the port the emulator listens on.
	port = 4443

	// dataPath is where the emulator looks for the buckets to create when it
	// starts: one for every directory.
	dataPath = "/data"

	// Kubernetes label keys.
	labelName     = "app.kubernetes.io/name"
	labelInstance = "app.kubernetes.io/instance"
)

// GetHost returns the host name of the emulator inside the cluster.
func GetHost(serviceName, namespace string) string {
	return serviceName + "." + namespace + ".svc"
}

// GetEmulatorHost returns the address of the emulator, as the
// STORAGE_EMULATOR_HOST environment variable wants it: the variable points
// the Google client, and Kopia with it, to an emulator instead of the service.
// The emulator does not use TLS and does not check credentials.
func GetEmulatorHost(serviceName, namespace string) string {
	return "http://" + net.JoinHostPort(GetHost(serviceName, namespace), strconv.Itoa(port))
}

// GetService returns a Service exposing the emulator.
func GetService(name, namespace string) *corev1.Service {
	return &corev1.Service{
		Name:      name,
		Namespace: namespace,
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{
				labelName:     name,
				labelInstance: name,
			},
			Ports: []corev1.ServicePort{
				{
					Name:       "api",
					Port:       port,
					TargetPort: intstr.FromInt32(port),
					Protocol:   corev1.ProtocolTCP,
				},
			},
		},
	}
}

// GetDeployment returns a Deployment running the emulator with the passed
// bucket. The objects are kept in memory: they are lost with the pod.
func GetDeployment(name, namespace, bucketName string) *appsv1.Deployment {
	labels := map[string]string{
		labelName:     name,
		labelInstance: name,
	}

	dataVolumeMounts := []corev1.VolumeMount{
		{
			Name:      "data",
			MountPath: dataPath,
		},
	}

	return &appsv1.Deployment{
		Name:      name,
		Namespace: namespace,
		Labels:    labels,
		Spec: appsv1.DeploymentSpec{
			Replicas: new(int32(1)),
			Strategy: appsv1.DeploymentStrategy{
				Type: appsv1.RecreateDeploymentStrategyType,
			},
			Selector: &metav1.LabelSelector{
				MatchLabels: labels,
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
				},
				Spec: corev1.PodSpec{
					// The emulator reads its settings from FAKE_GCS_*
					// variables, which is what Kubernetes sets for a
					// service called fake-gcs
					EnableServiceLinks: new(false),
					InitContainers: []corev1.Container{
						{
							Name:         "create-bucket",
							Image:        Image,
							Command:      []string{"mkdir", "-p", dataPath + "/" + bucketName},
							VolumeMounts: dataVolumeMounts,
						},
					},
					Containers: []corev1.Container{
						{
							Name:  "fake-gcs-server",
							Image: Image,
							Args: []string{
								"-scheme", "http",
								"-port", strconv.Itoa(port),
								"-backend", "memory",
								// The objects are downloaded from this host,
								// which has to be the one the clients use
								"-public-host", GetHost(name, namespace),
							},
							Ports: []corev1.ContainerPort{
								{
									Name:          "api",
									ContainerPort: port,
									Protocol:      corev1.ProtocolTCP,
								},
							},
							ReadinessProbe: &corev1.Probe{
								HTTPGet: &corev1.HTTPGetAction{
									Path:   "/_internal/healthcheck",
									Port:   intstr.FromInt32(port),
									Scheme: corev1.URISchemeHTTP,
								},
								PeriodSeconds:    2,
								TimeoutSeconds:   3,
								SuccessThreshold: 1,
								FailureThreshold: 15,
							},
							VolumeMounts: dataVolumeMounts,
						},
					},
					Volumes: []corev1.Volume{
						{
							Name:     "data",
							EmptyDir: &corev1.EmptyDirVolumeSource{},
						},
					},
				},
			},
		},
	}
}
