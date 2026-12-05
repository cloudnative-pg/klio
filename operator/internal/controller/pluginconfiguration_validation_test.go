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

// pluginConfigurationWithRetention returns a valid PluginConfiguration whose
// retention policy on the given tier is policy.
func pluginConfigurationWithRetention(
	tier retentionTier,
	policy *kliov1alpha1.RetentionPolicy,
) *kliov1alpha1.PluginConfiguration {
	pc := &kliov1alpha1.PluginConfiguration{
		Name:      "test-pc-retention-validation",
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

	switch tier {
	case tier1Retention:
		pc.Spec.Tier1 = &kliov1alpha1.Tier1PluginConfiguration{RetentionPolicy: policy}
	case tier2Retention:
		pc.Spec.Tier2 = &kliov1alpha1.Tier2PluginConfiguration{EnableBackup: true, RetentionPolicy: policy}
	}

	return pc
}

var _ = Describe("PluginConfiguration retention validation", func() {
	ctx := context.Background()

	admitted := func(tier retentionTier, policy *kliov1alpha1.RetentionPolicy) error {
		return k8sClient.Create(ctx, pluginConfigurationWithRetention(tier, policy), client.DryRunAll)
	}

	DescribeTable("accepts a valid retention policy",
		func(tier retentionTier, policy *kliov1alpha1.RetentionPolicy) {
			Expect(admitted(tier, policy)).To(Succeed())
		},
		Entry("an empty policy on tier1", tier1Retention, &kliov1alpha1.RetentionPolicy{}),
		Entry("latest on tier1", tier1Retention, &kliov1alpha1.RetentionPolicy{Latest: new(int32(5))}),
		Entry("latest: 0 on tier1", tier1Retention, &kliov1alpha1.RetentionPolicy{Latest: new(int32(0))}),
		Entry("a window in days on tier1", tier1Retention, &kliov1alpha1.RetentionPolicy{RecoveryWindow: "7d"}),
		Entry("a window in weeks on tier2", tier2Retention, &kliov1alpha1.RetentionPolicy{RecoveryWindow: "2w"}),
		Entry("a window in months on tier2", tier2Retention, &kliov1alpha1.RetentionPolicy{RecoveryWindow: "12m"}),
	)

	DescribeTable("rejects an invalid retention policy",
		func(tier retentionTier, policy *kliov1alpha1.RetentionPolicy) {
			err := admitted(tier, policy)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected an Invalid error, got %v", err)
		},
		Entry("latest and a window on tier1", tier1Retention,
			&kliov1alpha1.RetentionPolicy{Latest: new(int32(1)), RecoveryWindow: "1d"}),
		Entry("latest: 0 and a window on tier2", tier2Retention,
			&kliov1alpha1.RetentionPolicy{Latest: new(int32(0)), RecoveryWindow: "1d"}),
		Entry("a window in hours", tier1Retention, &kliov1alpha1.RetentionPolicy{RecoveryWindow: "24h"}),
		Entry("a zero window", tier1Retention, &kliov1alpha1.RetentionPolicy{RecoveryWindow: "0d"}),
		Entry("a leading zero", tier2Retention, &kliov1alpha1.RetentionPolicy{RecoveryWindow: "07d"}),
		Entry("a window without unit", tier1Retention, &kliov1alpha1.RetentionPolicy{RecoveryWindow: "7"}),
		Entry("a compound window", tier2Retention, &kliov1alpha1.RetentionPolicy{RecoveryWindow: "1w2d"}),
		Entry("an uppercase unit", tier1Retention, &kliov1alpha1.RetentionPolicy{RecoveryWindow: "7D"}),
	)
})
