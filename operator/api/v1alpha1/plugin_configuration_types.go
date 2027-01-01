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

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Condition types for PluginConfiguration.
const (
	// PluginConfigurationConditionConfigurationApplied indicates whether the
	// configuration has been successfully applied to the Secret.
	PluginConfigurationConditionConfigurationApplied = "ConfigurationApplied"
)

// Condition reasons for ConfigurationApplied.
const (
	// ReasonSecretUpdated means the Secret was successfully created or updated.
	ReasonSecretUpdated = "SecretUpdated"
)

// PluginTLSConfiguration contains the information needed to configure
// the PKI of the plugin.
type PluginTLSConfiguration struct {
	// ClientIdentity is the TLS identity the PostgreSQL instances
	// present to the Klio server: the client certificate and its
	// matching private key.
	// +kubebuilder:validation:Required
	ClientIdentity TLSIdentity `json:"clientIdentity"`

	// ServerCA is the CA bundle used to verify the Klio server.
	// It is mounted into PostgreSQL instance pods and used for both
	// base backups (Kopia, via --server-cert-ca-file) and WAL streaming
	// (gRPC).
	// The referenced file must contain the PEM-encoded CA certificate(s).
	// +kubebuilder:validation:Required
	ServerCA VolumeFileReference `json:"serverCa"`
}

// PluginConfigurationSpec defines the desired state of client configuration.
// +kubebuilder:validation:XValidation:rule="self.mode != 'read-only' || (has(self.tier2) && (!has(self.tier2.enableBackup) || !self.tier2.enableBackup) && self.tier2.enableRecovery && !has(self.tier1))",message="when mode is read-only, tier2.enableRecovery must be true, tier2.enableBackup must be false, and tier1 must not exist"
// +kubebuilder:validation:XValidation:rule="!(self.mode == 'read-only' && has(self.tier2) && has(self.tier2.compression))",message="tier2.compression cannot be set when mode is read-only"
type PluginConfigurationSpec struct {
	// ServerAddress is the address of the Klio server
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	ServerAddress string `json:"serverAddress"`

	// Tier1 is the Tier 1 configuration
	// +optional
	Tier1 *Tier1PluginConfiguration `json:"tier1,omitempty"`

	// Tier2 is the Tier 2 configuration
	// +optional
	Tier2 *Tier2PluginConfiguration `json:"tier2,omitempty"`

	// WALPrefetch configures WAL prefetching behavior during recovery operations.
	// +optional
	WALPrefetch *WALPrefetchConfiguration `json:"walPrefetch,omitempty"`

	// TLS configures the PKI of the plugin: the identity the PostgreSQL
	// instances present to the Klio server and the CA used to verify it.
	// +kubebuilder:validation:Required
	TLS PluginTLSConfiguration `json:"tls"`

	// ClusterName identifies the cluster's backups and WAL archive.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9][A-Za-z0-9._-]*$`
	ClusterName string `json:"clusterName"`

	// Pprof enables the pprof endpoint for performance profiling
	// +optional
	Pprof bool `json:"pprof,omitempty"`

	// Mode selects the operation mode of the plugin.
	// +kubebuilder:validation:Enum=standard;read-only
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="mode is immutable"
	// +kubebuilder:default=standard
	Mode ServerMode `json:"mode"`

	// Containers allows defining a list of containers that will be merged with the Klio sidecar containers.
	// This enables users to customize the sidecars with additional environment variables, volume mounts,
	// resource limits, and other container settings without polluting the PostgreSQL container environment.
	//
	// Merge behavior:
	// - Containers are matched by name (klio-plugin)
	// - User customizations serve as the base
	// - Klio required values (name, args, startupProbe handler, CONTAINER_NAME env var) always override user values
	// - User-defined environment variables and volume mounts are preserved
	// - Template defaults are applied only for fields not set by the user or Klio
	//
	// +optional
	// +kubebuilder:validation:MaxItems=1
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:XValidation:rule="self.all(c, c.name == 'klio-plugin')",message="container name must be klio-plugin"
	Containers []corev1.Container `json:"containers,omitempty"`
}

// Tier1PluginConfiguration configures tier1 backup and recovery settings.
type Tier1PluginConfiguration struct {
	// RetentionPolicy defines how many backups we should keep
	// +optional
	RetentionPolicy *RetentionPolicy `json:"retention,omitempty" mapstructure:"retention"`

	// Compression defines the compression policy applied to this cluster's
	// base backups on tier1. It overrides the tier1 repository-wide policy
	// configured on the Server.
	// +optional
	Compression *CompressionPolicy `json:"compression,omitempty" mapstructure:"compression"`
}

// Tier2PluginConfiguration configures tier2 backup and recovery settings.
// +kubebuilder:validation:XValidation:rule="self.enableBackup || self.enableRecovery",message="at least one of enableBackup or enableRecovery must be true"
type Tier2PluginConfiguration struct {
	// EnableBackup controls whether WAL and base backups should be stored in tier2
	// +optional
	EnableBackup bool `json:"enableBackup,omitempty"`

	// EnableRecovery controls whether tier2 should be included in the recovery source list
	// +optional
	EnableRecovery bool `json:"enableRecovery,omitempty"`

	// RetentionPolicy defines how many backups we should keep
	// +optional
	RetentionPolicy *RetentionPolicy `json:"retention,omitempty" mapstructure:"retention"`

	// Compression defines the compression policy applied to this cluster's
	// base backups on tier2. It overrides the tier2 repository-wide policy
	// configured on the Server.
	// +optional
	Compression *CompressionPolicy `json:"compression,omitempty" mapstructure:"compression"`
}

// CompressionAlgorithm is the name of a Kopia compression algorithm.
// The special value "none" disables compression.
// +kubebuilder:validation:Enum=none;deflate-best-compression;deflate-best-speed;deflate-default;gzip;gzip-best-compression;gzip-best-speed;pgzip;pgzip-best-compression;pgzip-best-speed;s2-better;s2-default;s2-parallel-4;s2-parallel-8;zstd;zstd-better-compression;zstd-fastest
type CompressionAlgorithm string

// CompressionPolicy configures the Kopia compression policy applied to base
// backup data.
// A `minSize` above a non-zero `maxSize` would match no file at all: Kopia
// accepts such a policy and then silently skips compression for every file, so
// it is rejected at admission instead.
// +kubebuilder:validation:XValidation:rule="!has(self.maxSize) || self.maxSize == 0 || !has(self.minSize) || self.minSize <= self.maxSize",message="minSize must not be greater than maxSize"
type CompressionPolicy struct {
	// Algorithm is the name of the Kopia compression algorithm to use.
	// +kubebuilder:validation:Required
	Algorithm CompressionAlgorithm `json:"algorithm" mapstructure:"algorithm"`

	// MinSize is the minimum file size, in bytes, to attempt compression for.
	// Files smaller than this are stored uncompressed. Zero means no minimum.
	// +optional
	// +kubebuilder:validation:Minimum=0
	MinSize int64 `json:"minSize,omitempty" mapstructure:"minSize"`

	// MaxSize is the maximum file size, in bytes, to attempt compression for.
	// Files larger than this are stored uncompressed. Zero means no maximum.
	// +optional
	// +kubebuilder:validation:Minimum=0
	MaxSize int64 `json:"maxSize,omitempty" mapstructure:"maxSize"`
}

// WALPrefetchConfiguration configures WAL prefetching during recovery.
type WALPrefetchConfiguration struct {
	// Count is the number of WAL files to prefetch ahead during recovery.
	// A value of 0 disables prefetching.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=64
	// +kubebuilder:default=2
	Count int `json:"count"`

	// MaxConcurrentDownloads is the maximum number of concurrent WAL downloads.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=64
	// +kubebuilder:default=4
	MaxConcurrentDownloads int `json:"maxConcurrentDownloads"`
}

// GetWALPrefetch returns the WAL prefetch configuration with defaults applied.
func (s *PluginConfigurationSpec) GetWALPrefetch() WALPrefetchConfiguration {
	const (
		defaultCount                  = 2
		defaultMaxConcurrentDownloads = 4
	)

	if s.WALPrefetch == nil {
		return WALPrefetchConfiguration{
			Count:                  defaultCount,
			MaxConcurrentDownloads: defaultMaxConcurrentDownloads,
		}
	}

	result := *s.WALPrefetch
	if result.MaxConcurrentDownloads == 0 {
		result.MaxConcurrentDownloads = defaultMaxConcurrentDownloads
	}
	// Note: Count=0 is valid (disables prefetching), so we don't default it

	return result
}

// RetentionPolicy defines which backups we should keep. Latest and
// RecoveryWindowDays are mutually exclusive.
// +kubebuilder:validation:AtMostOneOf=latest;recoveryWindowDays
type RetentionPolicy struct {
	// Latest is the number of latest backups to keep. Zero disables
	// retention: every backup is kept, the same as leaving this policy unset.
	// +optional
	// +kubebuilder:validation:Minimum=0
	Latest *int32 `json:"latest,omitempty" mapstructure:"latest"`

	// RecoveryWindowDays keeps the backups needed to recover to any point in
	// time within this many days: every backup completed within the window,
	// plus the newest one completed before it.
	// +optional
	// +kubebuilder:validation:Minimum=1
	RecoveryWindowDays *int32 `json:"recoveryWindowDays,omitempty" mapstructure:"recoveryWindowDays"`
}

// PluginConfigurationStatus defines the observed state of ClientConfig.
type PluginConfigurationStatus struct {
	// Conditions represent the latest available observations of the
	// PluginConfiguration's state.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 50 && !self.metadata.name.contains('.')",message="metadata.name must be a DNS label of at most 50 characters so that the TLS volume names are valid"

// PluginConfiguration is the Schema for the client configuration API.
type PluginConfiguration struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`

	Spec PluginConfigurationSpec `json:"spec"`
	// +optional
	Status PluginConfigurationStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// PluginConfigurationList contains a list of PluginConfiguration.
type PluginConfigurationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`

	Items []PluginConfiguration `json:"items"`
}
