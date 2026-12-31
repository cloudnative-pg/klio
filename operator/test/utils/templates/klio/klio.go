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

package klio

import (
	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cnpgv1 "github.com/cloudnative-pg/api/pkg/api/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	kliov1alpha1 "github.com/cloudnative-pg/klio/operator/api/v1alpha1"
)

// Tier2S3Options contains the S3 configuration parameters for tier2 storage.
type Tier2S3Options struct {
	// S3BucketName is the name of the S3 bucket.
	S3BucketName string
	// S3Prefix is the prefix for S3 objects.
	S3Prefix string
	// S3Endpoint is the S3 endpoint URL.
	S3Endpoint string
	// S3Region is the S3 region.
	S3Region string
	// S3AccessKeySecretName is the secret name containing the S3 access key.
	S3AccessKeySecretName string
	// S3SecretKeySecretName is the secret name containing the S3 secret key.
	S3SecretKeySecretName string
	// S3CABundleSecretName is the secret name containing the S3 CA bundle.
	S3CABundleSecretName string
}

// EncryptionOptions contains the secret names for encryption key and identity files.
type EncryptionOptions struct {
	// EncryptionKeySecretName is the secret containing the Age-encrypted key file.
	EncryptionKeySecretName string
	// EncryptionKeyFileName is the key within the secret.
	EncryptionKeyFileName string
	// IdentitySecretName is the secret containing the Age identity file.
	IdentitySecretName string
	// IdentityFileName is the key within the secret.
	IdentityFileName string
}

func newFileRef(secretName, fileName string) kliov1alpha1.VolumeFileReference {
	return kliov1alpha1.VolumeFileReference{
		Volume: kliov1alpha1.VolumeSource{
			Secret: &corev1.SecretVolumeSource{
				SecretName: secretName,
			},
		},
		Path: fileName,
	}
}

// newEncryptionFiles builds the encryption reference. The key and the identity
// usually live in different secrets, so they are merged in a projected volume.
func newEncryptionFiles(opts EncryptionOptions) kliov1alpha1.EncryptionFiles {
	sources := []corev1.VolumeProjection{
		{Secret: &corev1.SecretProjection{Name: opts.EncryptionKeySecretName}},
	}
	if opts.IdentitySecretName != opts.EncryptionKeySecretName {
		sources = append(sources, corev1.VolumeProjection{
			Secret: &corev1.SecretProjection{Name: opts.IdentitySecretName},
		})
	}

	return kliov1alpha1.EncryptionFiles{
		Volume:       kliov1alpha1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{Sources: sources}},
		KeyPath:      opts.EncryptionKeyFileName,
		IdentityPath: opts.IdentityFileName,
	}
}

// BuildTier2S3Configuration creates a Tier2Configuration from S3 options and
// encryption options.
func BuildTier2S3Configuration(
	s3Opts Tier2S3Options,
	encOpts EncryptionOptions,
) kliov1alpha1.Tier2Configuration {
	return kliov1alpha1.Tier2Configuration{
		S3: &kliov1alpha1.S3Configuration{
			BucketName: s3Opts.S3BucketName,
			Prefix:     s3Opts.S3Prefix,
			Endpoint:   s3Opts.S3Endpoint,
			Region:     s3Opts.S3Region,
			AccessKeyID: &cnpgv1.SecretKeySelector{
				Name: s3Opts.S3AccessKeySecretName,
				Key:  "RUSTFS_ACCESS_KEY",
			},
			SecretAccessKey: &cnpgv1.SecretKeySelector{
				Name: s3Opts.S3SecretKeySecretName,
				Key:  "RUSTFS_SECRET_KEY",
			},
			CustomCABundle: &kliov1alpha1.VolumeFileReference{
				Volume: kliov1alpha1.VolumeSource{
					Secret: &corev1.SecretVolumeSource{
						SecretName: s3Opts.S3CABundleSecretName,
						Items:      []corev1.KeyToPath{{Key: "ca.crt", Path: "ca.crt"}},
					},
				},
				Path: "ca.crt",
			},
		},
		Encryption: newEncryptionFiles(encOpts),
	}
}

// ServerTemplateOptions are the options needed to create a Klio server.
type ServerTemplateOptions struct {
	// Image is the Klio server container image. If empty, the default
	// test image is used.
	Image string

	// StorageClass is the Kubernetes storage class used for the unified
	// storage PVC template. If empty, the cluster's default storage class
	// is used.
	StorageClass string

	// TLSSecretName is the secret holding the server certificate
	// (`tls.crt`), key (`tls.key`) and CA bundle (`ca.crt`). The server
	// identity and client CA references are built from it; the plugin
	// `serverCa` comes from ServerCACertificate instead.
	TLSSecretName string

	// ClientCASecretName is the secret that will be used by Kopia and by
	// the Klio WAL server to authenticate users.
	ClientCASecretName string

	// Encryption contains the encryption key and identity file options.
	Encryption EncryptionOptions
}

// newBaseServer creates a server with common fields (metadata, image, TLS) but no tier configuration.
func newBaseServer(name, namespace string, opts ServerTemplateOptions) *kliov1alpha1.Server {
	imgCfg := kliov1alpha1.ImageConfiguration{
		Image:           opts.Image,
		ImagePullPolicy: corev1.PullAlways,
	}

	var sc *string
	if opts.StorageClass != "" {
		sc = new(opts.StorageClass)
	}

	// The client CA secret also holds the CA private key: mount only
	// the certificate.
	clientCA := newFileRef(opts.ClientCASecretName, "ca.crt")
	clientCA.Volume.Secret.Items = []corev1.KeyToPath{{Key: "ca.crt", Path: "ca.crt"}}

	return &kliov1alpha1.Server{
		Name:      name,
		Namespace: namespace,
		Spec: kliov1alpha1.ServerSpec{
			ImageConfiguration: imgCfg,
			TLS: kliov1alpha1.TLSConfiguration{
				ServerIdentity: kliov1alpha1.TLSIdentity{
					Volume: kliov1alpha1.VolumeSource{
						Secret: &corev1.SecretVolumeSource{
							SecretName: opts.TLSSecretName,
						},
					},
					CertPath: "tls.crt",
					KeyPath:  "tls.key",
				},
				ClientCA: clientCA,
			},
			Storage: kliov1alpha1.Storage{
				PersistentVolumeClaimTemplate: corev1.PersistentVolumeClaimSpec{
					StorageClassName: sc,
					AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOncePod},
					Resources: corev1.VolumeResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceStorage: resource.MustParse("2Gi"),
						},
					},
				},
			},
		},
	}
}

// GetServerObject returns a Klio server Object with tier1 and unified storage configuration.
func GetServerObject(
	name,
	namespace string,
	opts ServerTemplateOptions,
) *kliov1alpha1.Server {
	server := newBaseServer(name, namespace, opts)
	server.Spec.Mode = kliov1alpha1.ModeStandard
	server.Spec.Tier1 = &kliov1alpha1.Tier1Configuration{
		Encryption: newEncryptionFiles(opts.Encryption),
	}

	return server
}

// PluginConfigurationTemplateOptions contains options for creating a PluginConfiguration.
type PluginConfigurationTemplateOptions struct {
	// ServerCertificate is the server certificate for the Klio server.
	ServerCertificate *certmanagerv1.Certificate
	// ServerCACertificate is the CA certificate used to verify the Klio
	// server. The plugin mounts only its `ca.crt` key, never any private key.
	ServerCACertificate *certmanagerv1.Certificate
	// ClientCertificate is the client certificate for authentication.
	ClientCertificate *certmanagerv1.Certificate
	// ClusterName is the name of the PostgreSQL cluster.
	ClusterName string
	// Mode indicates the operation mode of the plugin.
	Mode kliov1alpha1.ServerMode
	// EnableTier2Backup enables tier2 backup.
	EnableTier2Backup bool
	// EnableTier2Recovery enables tier2 recovery.
	EnableTier2Recovery bool
	// Tier2RetentionPolicy is the retention policy for tier2.
	Tier2RetentionPolicy *kliov1alpha1.RetentionPolicy
}

// GetPluginConfigurationObject returns a Klio PluginConfiguration Object.
func GetPluginConfigurationObject(
	name,
	namespace string,
	opts PluginConfigurationTemplateOptions,
) *kliov1alpha1.PluginConfiguration {
	if opts.ServerCertificate == nil || opts.ServerCACertificate == nil || opts.ClientCertificate == nil {
		panic("PluginConfigurationTemplateOptions requires ServerCertificate, ServerCACertificate and ClientCertificate")
	}

	mode := opts.Mode
	if mode == "" {
		mode = kliov1alpha1.ModeStandard
	}
	spec := kliov1alpha1.PluginConfigurationSpec{
		ServerAddress: opts.ServerCertificate.Spec.DNSNames[0],
		TLS: kliov1alpha1.PluginTLSConfiguration{
			ClientIdentity: kliov1alpha1.TLSIdentity{
				Volume: kliov1alpha1.VolumeSource{
					Secret: &corev1.SecretVolumeSource{
						SecretName: opts.ClientCertificate.Spec.SecretName,
					},
				},
				CertPath: "tls.crt",
				KeyPath:  "tls.key",
			},
			ServerCA: kliov1alpha1.VolumeFileReference{
				Volume: kliov1alpha1.VolumeSource{
					Secret: &corev1.SecretVolumeSource{
						SecretName: opts.ServerCACertificate.Spec.SecretName,
						Items:      []corev1.KeyToPath{{Key: "ca.crt", Path: "ca.crt"}},
					},
				},
				Path: "ca.crt",
			},
		},

		ClusterName: opts.ClusterName,
		Mode:        mode,
	}

	// Only populate Tier2 if either backup or recovery is enabled
	if opts.EnableTier2Backup || opts.EnableTier2Recovery {
		spec.Tier2 = &kliov1alpha1.Tier2PluginConfiguration{
			EnableBackup:    opts.EnableTier2Backup,
			EnableRecovery:  opts.EnableTier2Recovery,
			RetentionPolicy: opts.Tier2RetentionPolicy,
		}
	}

	return &kliov1alpha1.PluginConfiguration{
		Name:      name,
		Namespace: namespace,
		Spec:      spec,
	}
}

// ServerWithTier2OnS3TemplateOptions are the options needed to create a Klio server
// with a tier2 stored on S3.
type ServerWithTier2OnS3TemplateOptions struct {
	ServerTemplateOptions

	// Tier2Encryption contains the tier2 encryption key and identity file options.
	Tier2Encryption EncryptionOptions
	// S3 contains the S3 configuration parameters for tier2 storage.
	S3 Tier2S3Options
}

// GetServerWithTier2OnS3Object returns a Klio server Object with tier1 and a tier2 stored on S3.
func GetServerWithTier2OnS3Object(
	name,
	namespace string,
	opts ServerWithTier2OnS3TemplateOptions,
) *kliov1alpha1.Server {
	// GetServerObject already includes tier1 and the unified storage PVC
	server := GetServerObject(name, namespace, opts.ServerTemplateOptions)

	// Add tier2 configuration
	tier2Config := BuildTier2S3Configuration(opts.S3, opts.Tier2Encryption)
	server.Spec.Tier2 = &tier2Config

	return server
}

// GetReadOnlyTier2OnS3ServerObject returns a read-only Klio server Object with only a tier2 stored on S3.
// This server does not have tier1, only tier2 for recovery purposes.
func GetReadOnlyTier2OnS3ServerObject(
	name,
	namespace string,
	opts ServerWithTier2OnS3TemplateOptions,
) *kliov1alpha1.Server {
	server := newBaseServer(name, namespace, opts.ServerTemplateOptions)
	server.Spec.Mode = kliov1alpha1.ModeReadOnly
	tier2Config := BuildTier2S3Configuration(opts.S3, opts.Tier2Encryption)
	server.Spec.Tier2 = &tier2Config

	return server
}

// Tier2GCSOptions contains the configuration of a tier2 stored on Google
// Cloud Storage.
type Tier2GCSOptions struct {
	// BucketName is the name of the GCS bucket.
	BucketName string
	// Prefix is the path within the bucket under which the Klio objects are stored.
	Prefix string
	// EmulatorHost is the address of the GCS emulator standing for the
	// service, as http://host:port.
	EmulatorHost string
}

// ServerWithTier2OnGCSTemplateOptions are the options needed to create a Klio
// server with a tier2 stored on Google Cloud Storage.
type ServerWithTier2OnGCSTemplateOptions struct {
	ServerTemplateOptions

	// GCS contains the GCS configuration parameters for tier2 storage.
	GCS Tier2GCSOptions
}

const (
	// serverContainerName is the name of the Klio server container in the
	// pod the operator creates.
	serverContainerName = "server"

	// tier1EncryptionMountPath is where the operator mounts the tier1
	// encryption key and identity in the server container.
	tier1EncryptionMountPath = "/files/tier1-encryption"

	// tier2CacheDirectory is the directory of the tier2 Kopia cache in the
	// server volume, the one the operator uses for an S3 tier2.
	tier2CacheDirectory = "/klio/cache_tier2/kopia-cache"
)

// GetServerWithTier2OnGCSObject returns a Klio server Object with tier1 and a
// tier2 stored on Google Cloud Storage.
//
// The Server resource cannot configure GCS yet. Tier2 is turned on through
// the pod template instead, which starts the server with the settings the
// operator would give it: the tier2 flag, the GCS configuration, and what
// the operator sets for any tier2. The encryption key is the tier1 one.
func GetServerWithTier2OnGCSObject(
	name,
	namespace string,
	opts ServerWithTier2OnGCSTemplateOptions,
) *kliov1alpha1.Server {
	server := GetServerObject(name, namespace, opts.ServerTemplateOptions)

	server.Spec.Template = &kliov1alpha1.PodTemplateSpec{
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{
				{
					Name: serverContainerName,
					Args: []string{"server", "start", "--tier1=true", "--tier2=true"},
					Env: []corev1.EnvVar{
						{Name: "TIER2_GCS_ENABLED", Value: "true"},
						{Name: "TIER2_GCS_BUCKET_NAME", Value: opts.GCS.BucketName},
						{Name: "TIER2_GCS_PREFIX", Value: opts.GCS.Prefix},
						{Name: "STORAGE_EMULATOR_HOST", Value: opts.GCS.EmulatorHost},
						{Name: "TIER2_CACHE", Value: tier2CacheDirectory},
						{Name: "TIER2_BASE_LISTEN_ADDRESS", Value: "0.0.0.0:11516"},
						{Name: "TIER2_WAL_LISTEN_ADDRESS", Value: "0.0.0.0:12001"},
						{
							Name:  "TIER2_ENCRYPTION_KEY_FILE",
							Value: tier1EncryptionMountPath + "/" + server.Spec.Tier1.Encryption.KeyPath,
						},
						{
							Name:  "TIER2_IDENTITY_FILE",
							Value: tier1EncryptionMountPath + "/" + server.Spec.Tier1.Encryption.IdentityPath,
						},
					},
				},
			},
		},
	}

	return server
}
