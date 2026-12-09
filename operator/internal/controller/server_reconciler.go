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

package controller

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"strconv"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kliov1alpha1 "github.com/cloudnative-pg/klio/operator/api/v1alpha1"
	"github.com/cloudnative-pg/klio/operator/internal/podtemplate"
)

const (
	klioServerLabel     = "klio.cnpg.io/klio-server"
	serverContainerName = "server"
)

var errEmptyPath = errors.New("path must not be empty")

// validateTLSIdentity checks that both identity file paths are set,
// returning an error before any path is used.
func validateTLSIdentity(id kliov1alpha1.TLSIdentity) error {
	if id.CertPath == "" {
		return fmt.Errorf("tls.serverIdentity certPath: %w", errEmptyPath)
	}

	if id.KeyPath == "" {
		return fmt.Errorf("tls.serverIdentity keyPath: %w", errEmptyPath)
	}

	return nil
}

const (
	// klioMountPath is where the PVC is mounted. All the server state
	// lives under it as fixed subdirectories.
	klioMountPath = "/klio"

	fileBasePath              = "/files"
	tier1EncryptionVolName    = "tier1-encryption"
	tier2EncryptionVolName    = "tier2-encryption"
	tier2S3CredentialsVolName = "tier2-s3-credentials" //nolint:gosec // volume name, not a credential
	tier2S3CABundleVolName    = "tier2-s3-ca-bundle"
	serverIdentityVolName     = "server-identity"
	clientCAVolName           = "client-ca"
)

func (r *ServerReconciler) reconcile(ctx context.Context, server *kliov1alpha1.Server) (ctrl.Result, error) {
	if err := r.reconcileService(ctx, server); err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to reconcile Service: %w", err)
	}

	// Reconcile PVC resizes before StatefulSet to ensure PVCs are expanded
	// before the StatefulSet is recreated. VolumeClaimTemplates only define
	// specs for new PVCs, so explicit patching is required to resize existing ones.
	if result, err := r.reconcilePVCResize(ctx, server); err != nil || !result.IsZero() {
		if err != nil {
			return ctrl.Result{}, fmt.Errorf("failed to reconcile PVC resize: %w", err)
		}

		return result, nil
	}

	return r.reconcileStatefulSet(ctx, server)
}

//nolint:cyclop
func (r *ServerReconciler) reconcileStatefulSet(
	ctx context.Context, server *kliov1alpha1.Server,
) (ctrl.Result, error) {
	contextLogger := logf.FromContext(ctx)
	klioName := server.GetStatefulSetName()

	pprof, _ := strconv.ParseBool(server.GetAnnotations()["klio.cnpg.io/pprof"])

	if err := validateTLSIdentity(server.Spec.TLS.ServerIdentity); err != nil {
		return ctrl.Result{}, fmt.Errorf("invalid server spec: %w", err)
	}

	volumes := r.buildVolumes(server)
	volumeMounts := r.buildVolumeMounts(server)

	// Build container ports - always include tier1 ports, add tier2 ports if tier2 is enabled
	containerPorts := []corev1.ContainerPort{
		{Name: "base", ContainerPort: 11515, Protocol: corev1.ProtocolTCP},
		{Name: "wal", ContainerPort: 12000, Protocol: corev1.ProtocolTCP},
	}
	if server.Spec.Tier2 != nil {
		containerPorts = append(containerPorts,
			corev1.ContainerPort{Name: "tier2-base", ContainerPort: 11516, Protocol: corev1.ProtocolTCP},
			corev1.ContainerPort{Name: "tier2-wal", ContainerPort: 12001, Protocol: corev1.ProtocolTCP},
		)
	}

	tierFlags := []string{
		"--tier1=" + strconv.FormatBool(server.Spec.Tier1 != nil),
		"--tier2=" + strconv.FormatBool(server.Spec.Tier2 != nil),
	}

	expected := &appsv1.StatefulSet{
		Name:      klioName,
		Namespace: server.Namespace,
		Labels: map[string]string{
			klioServerLabel: server.Name,
		},
		Annotations: map[string]string{},
		Spec: appsv1.StatefulSetSpec{
			ServiceName: server.GetServiceName(),
			Replicas:    new(int32(1)),
			// Explicitly retain PVCs on StatefulSet deletion and scale-down
			// to prevent data loss when the StatefulSet is recreated due to
			// immutable field changes (e.g. VolumeClaimTemplates).
			PersistentVolumeClaimRetentionPolicy: &appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{
				WhenDeleted: appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
				WhenScaled:  appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
			},
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					klioServerLabel: server.Name,
				},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						klioServerLabel: server.Name,
					},
				},
				Spec: corev1.PodSpec{
					ImagePullSecrets: server.Spec.ImagePullSecrets,
					SecurityContext:  r.serverPodSecurityContext(),
					Containers: []corev1.Container{
						{
							Name:            serverContainerName,
							Args:            append([]string{"server", "start"}, tierFlags...),
							StartupProbe:    serverStartupProbe(tierFlags),
							Image:           server.Spec.Image,
							ImagePullPolicy: server.Spec.ImagePullPolicy,
							VolumeMounts:    volumeMounts,
							Ports:           containerPorts,
							Env:             newServerEnvBuilder(server).addCommonEnvs().addServerEnvs().build(),
						},
					},
					Volumes: volumes,
				},
			},
		},
		Status: appsv1.StatefulSetStatus{},
	}

	injectVolumeClaimTemplate(expected, server)

	if server.Spec.Template != nil {
		overlay := server.Spec.Template.ToCoreV1()
		merged, err := podtemplate.Merge(&expected.Spec.Template, overlay)
		if err != nil {
			return ctrl.Result{}, fmt.Errorf("failed to merge pod templates: %w", err)
		}
		expected.Spec.Template = *merged
		reconcileStartupProbe(expected.Spec.Template.Spec.Containers, overlay.Spec.Containers)

		// Enforce required labels after merge to keep selector/template consistent
		if expected.Spec.Template.Labels == nil {
			expected.Spec.Template.Labels = map[string]string{}
		}
		expected.Spec.Template.Labels[klioServerLabel] = server.Name
	}

	// Append pprof args after merge so overlay replacements of Args cannot drop them
	if pprof {
		enablePProf(expected.Spec.Template.Spec.Containers)
	}

	//nolint:godox
	// TODO improve
	type hashBuilder struct {
		sts     *appsv1.StatefulSet
		version int
	}

	hash, err := ComputeHash(hashBuilder{sts: expected, version: 1})
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to compute hash for Kopia configuration: %w", err)
	}

	expected.Annotations = map[string]string{
		"klio.cnpg.io/klio-server-hash": hash,
	}

	statefulset := &appsv1.StatefulSet{
		Name:      klioName,
		Namespace: server.Namespace,
	}
	op, err := ctrl.CreateOrUpdate(ctx, r.Client, statefulset, func() error {
		if !statefulset.CreationTimestamp.IsZero() && !metav1.IsControlledBy(statefulset, server) {
			return newIncorrectOwnershipError(statefulset, server)
		}

		if statefulset.Annotations["klio.cnpg.io/klio-server-hash"] == hash {
			return nil
		}

		if err := ctrl.SetControllerReference(server, statefulset, r.Scheme); err != nil {
			return fmt.Errorf("failed to set controller reference: %w", err)
		}

		if statefulset.Labels == nil {
			statefulset.Labels = map[string]string{}
		}
		if statefulset.Annotations == nil {
			statefulset.Annotations = map[string]string{}
		}

		maps.Copy(statefulset.Labels, expected.Labels)
		maps.Copy(statefulset.Annotations, expected.Annotations)
		statefulset.Spec = expected.Spec

		return nil
	})
	// Approach inspired by the Prometheus operator's ForceUpdateStatefulSet:
	// when the API server rejects the update because of immutable fields
	// (e.g. VolumeClaimTemplates changed), delete the StatefulSet and let
	// the next reconciliation recreate it with the correct spec. PVCs are
	// retained because PersistentVolumeClaimRetentionPolicy is set to Retain.
	// ref: https://github.com/prometheus-operator/prometheus-operator/blob/main/pkg/k8s/statefulset.go
	if apierrors.IsInvalid(err) {
		if statefulset.CreationTimestamp.IsZero() {
			return ctrl.Result{}, err
		}

		contextLogger.Info("StatefulSet update rejected due to immutable field change, deleting for recreation",
			"reason", err.Error())

		if deleteErr := r.Delete(ctx, statefulset, &client.DeleteOptions{
			PropagationPolicy: new(metav1.DeletePropagationForeground),
		}); deleteErr != nil {
			return ctrl.Result{}, fmt.Errorf("failed to delete StatefulSet for recreation: %w", deleteErr)
		}

		return ctrl.Result{RequeueAfter: time.Second}, nil
	}

	if err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to reconcile statefulset (%s) %s/%s: %w",
			op,
			statefulset.Namespace,
			statefulset.Name,
			err)
	}

	return ctrl.Result{}, nil
}

// injectVolumeClaimTemplate appends the PVC template backing
// the /klio directory tree. Every server gets it, whatever tiers are enabled:
// the core creates only the subdirectories the active tiers need.
func injectVolumeClaimTemplate(expected *appsv1.StatefulSet, server *kliov1alpha1.Server) {
	expected.Spec.VolumeClaimTemplates = append(expected.Spec.VolumeClaimTemplates, corev1.PersistentVolumeClaim{
		Name: pvcTypeKlio,
		Labels: map[string]string{
			klioServerLabel: server.Name,
		},
		Spec: server.Spec.Storage.PersistentVolumeClaimTemplate,
	})
}

// enablePProf starts the pprof endpoint in the server container. The other
// containers are user sidecars from the pod template, which don't know the flag.
func enablePProf(containers []corev1.Container) {
	for i := range containers {
		if containers[i].Name == serverContainerName {
			containers[i].Args = append(containers[i].Args, "--pprof-server=:6060")
		}
	}
}

// serverPodSecurityContext returns the PodSecurityContext for the Klio server
// StatefulSet. On OpenShift it returns nil so that the restricted SCC can
// assign a namespace-allocated UID.
func (r *ServerReconciler) serverPodSecurityContext() *corev1.PodSecurityContext {
	if r.HaveSecurityContextConstraints {
		return nil
	}

	return &corev1.PodSecurityContext{
		FSGroup:      new(int64(1000)),
		RunAsGroup:   new(int64(1000)),
		RunAsNonRoot: new(true),
		RunAsUser:    new(int64(1000)),
		SeccompProfile: &corev1.SeccompProfile{
			Type: corev1.SeccompProfileTypeRuntimeDefault,
		},
	}
}

func (r *ServerReconciler) reconcileService(ctx context.Context, server *kliov1alpha1.Server) error {
	service := &corev1.Service{
		Name:      server.GetServiceName(),
		Namespace: server.Namespace,
	}

	op, err := controllerutil.CreateOrUpdate(ctx, r.Client, service, func() error {
		if !service.CreationTimestamp.IsZero() && !metav1.IsControlledBy(service, server) {
			return newIncorrectOwnershipError(service, server)
		}

		if service.Labels == nil {
			service.Labels = map[string]string{}
		}

		maps.Copy(service.Labels, map[string]string{
			klioServerLabel: server.Name,
		})

		service.Spec.SessionAffinity = corev1.ServiceAffinityNone

		service.Spec.Selector = map[string]string{
			klioServerLabel: server.Name,
		}
		service.Spec.Ports = []corev1.ServicePort{
			{
				Name: "base",
				Port: 11515,
			},
			{
				Name: "wal",
				Port: 12000,
			},
		}
		if server.Spec.Tier2 != nil {
			service.Spec.Ports = append(service.Spec.Ports,
				corev1.ServicePort{
					Name: "tier2-base",
					Port: 11516,
				},
				corev1.ServicePort{
					Name: "tier2-wal",
					Port: 12001,
				},
			)
		}
		service.Spec.ClusterIP = "None"

		err := ctrl.SetControllerReference(server, service, r.Scheme)
		if err != nil {
			return fmt.Errorf("failed to set controller reference: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to reconcile service (%s) %s/%s: %w", op, service.Namespace, service.Name, err)
	}

	return nil
}

func buildFileVolMount(volName string, src kliov1alpha1.VolumeFileReference) (corev1.Volume, corev1.VolumeMount) {
	mountPath := path.Join(fileBasePath, volName)

	vol := corev1.Volume{
		Name:         volName,
		VolumeSource: src.Volume.ToCoreV1(),
	}
	mount := corev1.VolumeMount{
		Name:      volName,
		MountPath: mountPath,
		ReadOnly:  true,
	}

	return vol, mount
}

// applyRestrictedVolumeDefaultMode sets DefaultMode 0400 on volume sources
// that support it when the user did not set one. Secret, ConfigMap and
// projected volumes default to 0644, which would leave private keys and
// plaintext credentials world-readable; with fsGroup set on the Pod,
// kubelet delivers 0400 files as 0440, which the server user can read.
// CSI volumes have no mode field and are left untouched: the driver
// decides the mode.
func applyRestrictedVolumeDefaultMode(vol *corev1.Volume) {
	defaultMode := int32(0o400)

	switch {
	case vol.Secret != nil:
		if vol.Secret.DefaultMode == nil {
			vol.Secret.DefaultMode = &defaultMode
		}
	case vol.ConfigMap != nil:
		if vol.ConfigMap.DefaultMode == nil {
			vol.ConfigMap.DefaultMode = &defaultMode
		}
	case vol.Projected != nil:
		if vol.Projected.DefaultMode == nil {
			vol.Projected.DefaultMode = &defaultMode
		}
	}
}

// buildRestrictedVolMount builds a volume and mount for a file holding
// secrets (a private key or plaintext credentials), defaulting the volume
// mode to 0400. See applyRestrictedVolumeDefaultMode.
func buildRestrictedVolMount(volName string, src kliov1alpha1.VolumeFileReference) (corev1.Volume, corev1.VolumeMount) {
	vol, mount := buildFileVolMount(volName, src)
	applyRestrictedVolumeDefaultMode(&vol)

	return vol, mount
}

func (r *ServerReconciler) buildVolumes(server *kliov1alpha1.Server) []corev1.Volume {
	identityVol := corev1.Volume{
		Name:         serverIdentityVolName,
		VolumeSource: server.Spec.TLS.ServerIdentity.Volume.ToCoreV1(),
	}
	applyRestrictedVolumeDefaultMode(&identityVol)
	clientCAVol, _ := buildFileVolMount(clientCAVolName, server.Spec.TLS.ClientCA)

	volumes := []corev1.Volume{
		identityVol,
		clientCAVol,
		{
			Name:     "tmp",
			EmptyDir: &corev1.EmptyDirVolumeSource{},
		},
	}

	if server.Spec.Tier1 != nil {
		vol := corev1.Volume{
			Name:         tier1EncryptionVolName,
			VolumeSource: server.Spec.Tier1.Encryption.Volume.ToCoreV1(),
		}
		applyRestrictedVolumeDefaultMode(&vol)
		volumes = append(volumes, vol)
	}

	if server.Spec.Tier2 != nil {
		vol := corev1.Volume{
			Name:         tier2EncryptionVolName,
			VolumeSource: server.Spec.Tier2.Encryption.Volume.ToCoreV1(),
		}
		applyRestrictedVolumeDefaultMode(&vol)
		volumes = append(volumes, vol)

		if s3 := server.Spec.Tier2.S3; s3 != nil && s3.CredentialsFile != nil {
			vol, _ = buildRestrictedVolMount(tier2S3CredentialsVolName, *s3.CredentialsFile)
			volumes = append(volumes, vol)
		}

		if s3 := server.Spec.Tier2.S3; s3 != nil && s3.CustomCABundle != nil {
			vol, _ := buildFileVolMount(tier2S3CABundleVolName, *s3.CustomCABundle)
			volumes = append(volumes, vol)
		}
	}

	return volumes
}

func (r *ServerReconciler) buildVolumeMounts(server *kliov1alpha1.Server) []corev1.VolumeMount {
	identityMount := corev1.VolumeMount{
		Name:      serverIdentityVolName,
		MountPath: path.Join(fileBasePath, serverIdentityVolName),
		ReadOnly:  true,
	}
	_, clientCAMount := buildFileVolMount(clientCAVolName, server.Spec.TLS.ClientCA)

	volumeMounts := []corev1.VolumeMount{
		identityMount,
		clientCAMount,
		{
			Name:      "tmp",
			MountPath: "/tmp",
		},
		{
			Name:      pvcTypeKlio,
			MountPath: klioMountPath,
		},
	}

	if server.Spec.Tier1 != nil {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      tier1EncryptionVolName,
			MountPath: path.Join(fileBasePath, tier1EncryptionVolName),
			ReadOnly:  true,
		})
	}

	if server.Spec.Tier2 != nil {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      tier2EncryptionVolName,
			MountPath: path.Join(fileBasePath, tier2EncryptionVolName),
			ReadOnly:  true,
		})

		if s3 := server.Spec.Tier2.S3; s3 != nil && s3.CredentialsFile != nil {
			_, mount := buildFileVolMount(tier2S3CredentialsVolName, *s3.CredentialsFile)
			volumeMounts = append(volumeMounts, mount)
		}

		if s3 := server.Spec.Tier2.S3; s3 != nil && s3.CustomCABundle != nil {
			_, mount := buildFileVolMount(tier2S3CABundleVolName, *s3.CustomCABundle)
			volumeMounts = append(volumeMounts, mount)
		}
	}

	return volumeMounts
}

// serverStartupProbe returns the startup probe of the server container. It
// succeeds once the server has initialized its repositories and every
// endpoint accepts connections, so the Pod is not Ready before that.
func serverStartupProbe(tierFlags []string) *corev1.Probe {
	return &corev1.Probe{
		PeriodSeconds:  2,
		TimeoutSeconds: 5,
		// 90 failures × 2s period: up to 3 minutes for the repository
		// initialization.
		FailureThreshold: 90,
		Exec: &corev1.ExecAction{
			Command: append([]string{"/usr/bin/klio", "server", "healthcheck"}, tierFlags...),
		},
	}
}

// reconcileStartupProbe fixes the server startup probe after the pod template
// merge. The strategic merge joins the probe handlers, and Kubernetes rejects
// a probe with more than one, so a handler from the template replaces the
// default one.
func reconcileStartupProbe(containers, overlayContainers []corev1.Container) {
	server := findContainer(containers, serverContainerName)
	if server == nil || server.StartupProbe == nil {
		return
	}

	if overlay := findContainer(overlayContainers, serverContainerName); overlay != nil &&
		overlay.StartupProbe != nil && overlay.StartupProbe.ProbeHandler != (corev1.ProbeHandler{}) {
		server.StartupProbe.ProbeHandler = overlay.StartupProbe.ProbeHandler
	}
}

// findContainer returns the container with the given name, or nil.
func findContainer(containers []corev1.Container, name string) *corev1.Container {
	for i := range containers {
		if containers[i].Name == name {
			return &containers[i]
		}
	}

	return nil
}
