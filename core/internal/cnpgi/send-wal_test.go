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
	"errors"
	"testing"
	"time"

	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/cloudnative-pg/klio/core/internal/supervisor"
)

var errTestPush = errors.New("server unreachable")

func TestEnsureRetentionPolicyPushedPeriodically(t *testing.T) {
	var calls []string
	r := &SendWalClusterReconciler{
		KlioConfigFile: "/config/klio-archive",
		setRetentionPolicy: func(_ context.Context, configPath string) error {
			calls = append(calls, configPath)
			return nil
		},
	}

	result := r.ensureRetentionPolicyPushed(t.Context())
	assert.Equal(t, retentionPolicyRefreshInterval, result.RequeueAfter)

	// A reconcile before the refresh interval elapses does not push again.
	result = r.ensureRetentionPolicyPushed(t.Context())
	assert.Positive(t, result.RequeueAfter)
	assert.LessOrEqual(t, result.RequeueAfter, retentionPolicyRefreshInterval)
	assert.Equal(t, []string{"/config/klio-archive"}, calls)

	r.nextRetentionPolicyPush = time.Time{}
	result = r.ensureRetentionPolicyPushed(t.Context())
	assert.Equal(t, retentionPolicyRefreshInterval, result.RequeueAfter)
	assert.Len(t, calls, 2)
}

func TestEnsureRetentionPolicyPushedRetries(t *testing.T) {
	err := errTestPush
	calls := 0
	r := &SendWalClusterReconciler{
		KlioConfigFile: "/config/klio-archive",
		setRetentionPolicy: func(context.Context, string) error {
			calls++
			return err
		},
	}

	result := r.ensureRetentionPolicyPushed(t.Context())
	assert.Equal(t, retentionPolicyRetryInterval, result.RequeueAfter)

	// A reconcile before the retry interval elapses does not push again.
	result = r.ensureRetentionPolicyPushed(t.Context())
	assert.Positive(t, result.RequeueAfter)
	assert.LessOrEqual(t, result.RequeueAfter, retentionPolicyRetryInterval)
	assert.Equal(t, 1, calls)

	err = nil
	r.nextRetentionPolicyPush = time.Time{}
	result = r.ensureRetentionPolicyPushed(t.Context())
	assert.Equal(t, retentionPolicyRefreshInterval, result.RequeueAfter)
	assert.Equal(t, 2, calls)
}

func TestEnsureRetentionPolicyPushedWithoutConfig(t *testing.T) {
	r := &SendWalClusterReconciler{
		setRetentionPolicy: func(context.Context, string) error {
			t.Fatal("must not push without a config file")
			return nil
		},
	}

	assert.Zero(t, r.ensureRetentionPolicyPushed(t.Context()))
}

func TestReconcilePushesRetentionPolicyOnPrimaryOnly(t *testing.T) {
	const podName = "cluster-example-1"

	tests := []struct {
		name           string
		currentPrimary string
		targetPrimary  string
		wantPushes     int
	}{
		{name: "primary", currentPrimary: podName, targetPrimary: podName, wantPushes: 1},
		{name: "replica", currentPrimary: "cluster-example-2", targetPrimary: "cluster-example-2"},
		{name: "switchover in progress", currentPrimary: podName, targetPrimary: "cluster-example-2"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := runtime.NewScheme()
			require.NoError(t, cnpgv1.AddToScheme(scheme))

			cluster := &cnpgv1.Cluster{
				ObjectMeta: metav1.ObjectMeta{Name: "cluster-example", Namespace: "default"},
				Status: cnpgv1.ClusterStatus{
					CurrentPrimary: tt.currentPrimary,
					TargetPrimary:  tt.targetPrimary,
				},
			}

			pushes := 0
			r := &SendWalClusterReconciler{
				Client:         fake.NewClientBuilder().WithScheme(scheme).WithObjects(cluster).Build(),
				PodName:        podName,
				KlioConfigFile: "/config/klio-archive",
				supervisor:     supervisor.NewService(&supervisor.Definition{Exec: "klio"}),
				setRetentionPolicy: func(context.Context, string) error {
					pushes++
					return nil
				},
			}

			request := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(cluster)}
			for range 2 {
				_, err := r.Reconcile(t.Context(), request)
				require.NoError(t, err)
			}

			assert.Equal(t, tt.wantPushes, pushes)
		})
	}
}
