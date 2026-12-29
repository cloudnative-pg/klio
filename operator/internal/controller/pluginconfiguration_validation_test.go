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
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kliov1alpha1 "github.com/cloudnative-pg/klio/operator/api/v1alpha1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// retentionTier selects which tier's retention policy a validation entry sets.
type retentionTier int

const (
	tier1Retention retentionTier = iota
	tier2Retention
)

func validPluginConfiguration() *kliov1alpha1.PluginConfiguration {
	return &kliov1alpha1.PluginConfiguration{
		Name:      "test-pc-validation",
		Namespace: "default",
		Spec: kliov1alpha1.PluginConfigurationSpec{
			ServerAddress: "klio-server.default",
			TLS: kliov1alpha1.PluginTLSConfiguration{
				ClientIdentity: kliov1alpha1.TLSIdentity{
					Volume: kliov1alpha1.VolumeSource{
						Projected: &corev1.ProjectedVolumeSource{
							Sources: []corev1.VolumeProjection{{
								Secret: &corev1.SecretProjection{Name: "client-tls"},
							}},
						},
					},
					CertPath: "tls.crt",
					KeyPath:  "tls.key",
				},
				ServerCA: kliov1alpha1.VolumeFileReference{
					Volume: kliov1alpha1.VolumeSource{
						Projected: &corev1.ProjectedVolumeSource{
							Sources: []corev1.VolumeProjection{{
								Secret: &corev1.SecretProjection{Name: "server-ca"},
							}},
						},
					},
					Path: "ca.crt",
				},
			},
			ClusterName: "test-cluster",
			Mode:        kliov1alpha1.ModeStandard,
		},
	}
}

var _ = Describe("PluginConfiguration resource name validation", func() {
	admitted := func(name string) error {
		pc := validPluginConfiguration()
		pc.Name = name
		pc.Spec.ClusterName = "team.db"

		return k8sClient.Create(context.Background(), pc, client.DryRunAll)
	}

	DescribeTable("accepts a name that fits the TLS volume names",
		func(name string) {
			Expect(admitted(name)).To(Succeed())
		},
		Entry("a hyphen", "my-plugin"),
		Entry("a leading digit", "1plugin"),
		Entry("50 characters", strings.Repeat("a", 50)),
	)

	DescribeTable("rejects a name that would produce invalid TLS volume names",
		func(name string) {
			err := admitted(name)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected an Invalid error, got %v", err)
			Expect(err).To(MatchError(ContainSubstring("metadata.name")))
		},
		Entry("a dot", "my.plugin"),
		Entry("51 characters", strings.Repeat("a", 51)),
	)
})

var _ = Describe("PluginConfiguration cluster name validation", func() {
	admitted := func(name string) error {
		pc := validPluginConfiguration()
		pc.Spec.ClusterName = name

		return k8sClient.Create(context.Background(), pc, client.DryRunAll)
	}

	DescribeTable("accepts a valid cluster name",
		func(name string) {
			Expect(admitted(name)).To(Succeed())
		},
		Entry("a namespace prefix", "production.my-cluster"),
		Entry("uppercase letters and an underscore", "My_Cluster"),
		Entry("a leading digit", "1cluster"),
		Entry("consecutive dots", "team..db"),
		Entry("a single character", "a"),
		Entry("more than 50 characters", strings.Repeat("a", 51)),
	)

	DescribeTable("rejects an invalid cluster name",
		func(name string) {
			err := admitted(name)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected an Invalid error, got %v", err)
			Expect(err).To(MatchError(ContainSubstring("spec.clusterName")))
		},
		Entry("empty", ""),
		Entry("the current directory", "."),
		Entry("the parent directory", ".."),
		Entry("a leading dot", ".cluster"),
		Entry("a leading underscore", "_cluster"),
		Entry("a leading hyphen", "-cluster"),
		Entry("a non-ASCII initial letter", "équipe"),
		Entry("a non-ASCII letter after the first character", "clusté"),
		Entry("a non-ASCII number", "teamⅢ"),
		Entry("a slash", "my/cluster"),
		Entry("a percent sign", "my%cluster"),
		Entry("a space", "my cluster"),
		Entry("a single-token wildcard", "my*cluster"),
		Entry("a multi-token wildcard", "my>cluster"),
	)
})

var _ = Describe("PluginConfiguration retention validation", func() {
	ctx := context.Background()

	admitted := func(tier retentionTier, policy *kliov1alpha1.RetentionPolicy) error {
		pc := validPluginConfiguration()
		switch tier {
		case tier1Retention:
			pc.Spec.Tier1 = &kliov1alpha1.Tier1PluginConfiguration{RetentionPolicy: policy}
		case tier2Retention:
			pc.Spec.Tier2 = &kliov1alpha1.Tier2PluginConfiguration{EnableBackup: true, RetentionPolicy: policy}
		}

		return k8sClient.Create(ctx, pc, client.DryRunAll)
	}

	DescribeTable("accepts a valid retention policy",
		func(tier retentionTier, policy *kliov1alpha1.RetentionPolicy) {
			Expect(admitted(tier, policy)).To(Succeed())
		},
		Entry("an empty policy on tier1", tier1Retention, &kliov1alpha1.RetentionPolicy{}),
		Entry("latest on tier1", tier1Retention, &kliov1alpha1.RetentionPolicy{Latest: new(int32(5))}),
		Entry("latest: 0 on tier1", tier1Retention, &kliov1alpha1.RetentionPolicy{Latest: new(int32(0))}),
		Entry("a one-day window on tier1", tier1Retention, &kliov1alpha1.RetentionPolicy{RecoveryWindowDays: new(int32(1))}),
	)

	DescribeTable("rejects an invalid retention policy",
		func(tier retentionTier, policy *kliov1alpha1.RetentionPolicy) {
			err := admitted(tier, policy)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected an Invalid error, got %v", err)
		},
		Entry("latest and a window on tier1", tier1Retention,
			&kliov1alpha1.RetentionPolicy{Latest: new(int32(1)), RecoveryWindowDays: new(int32(1))}),
		Entry("a zero window", tier1Retention, &kliov1alpha1.RetentionPolicy{RecoveryWindowDays: new(int32(0))}),
		Entry("a negative window", tier2Retention, &kliov1alpha1.RetentionPolicy{RecoveryWindowDays: new(int32(-1))}),
	)
})
