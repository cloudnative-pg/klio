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
	"os"
	"path/filepath"
	"testing"
	"time"

	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/cloudnative-pg/klio/core/internal/supervisor"
)

// TestReconcileRecordsStopAfterExit checks that a demotion prevents the
// automatic restart of a send-wal process that has already exited, and that
// a new promotion starts it again.
func TestReconcileRecordsStopAfterExit(t *testing.T) {
	const (
		podName   = "cluster-example-1"
		otherName = "cluster-example-2"
	)

	scheme := runtime.NewScheme()
	require.NoError(t, cnpgv1.AddToScheme(scheme))

	cluster := &cnpgv1.Cluster{
		Name: "cluster-example", Namespace: "default",
	}
	k8sClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(cluster).
		WithStatusSubresource(cluster).
		Build()

	// Every run of the process adds one byte to this file.
	runs := filepath.Join(t.TempDir(), "runs")
	sendWAL := supervisor.NewService(&supervisor.Definition{
		Exec:        "sh",
		Args:        []string{"-c", `echo >> "$0"; exit 1`, runs},
		AutoRestart: true,
	})
	go func() { _ = sendWAL.Start(t.Context()) }()

	r := &SendWalClusterReconciler{
		Client:             k8sClient,
		PodName:            podName,
		supervisor:         sendWAL,
		setRetentionPolicy: func(context.Context, string) error { return nil },
	}
	reconcileWithPrimary := func(current, target string) {
		cluster.Status.CurrentPrimary = current
		cluster.Status.TargetPrimary = target
		require.NoError(t, k8sClient.Status().Update(t.Context(), cluster))

		_, err := r.Reconcile(t.Context(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(cluster)})
		require.NoError(t, err)
	}
	exitedAfterRuns := func(count int) func() bool {
		return func() bool {
			info, err := os.Stat(runs)
			return err == nil && info.Size() == int64(count) && !sendWAL.IsProcessRunning()
		}
	}

	reconcileWithPrimary(podName, podName)
	require.Eventually(t, exitedAfterRuns(1), 5*time.Second, 10*time.Millisecond)
	assert.Zero(t, sendWAL.StopRequestTime)

	reconcileWithPrimary(otherName, otherName)
	assert.NotZero(t, sendWAL.StopRequestTime, "the supervisor would restart send-wal on a replica")

	reconcileWithPrimary(podName, podName)
	require.Eventually(t, exitedAfterRuns(2), 5*time.Second, 10*time.Millisecond)
	assert.Zero(t, sendWAL.StopRequestTime, "the supervisor would not restart send-wal on a primary")

	// The next reconcile may already see another switchover in progress.
	reconcileWithPrimary(otherName, "cluster-example-3")
	assert.NotZero(t, sendWAL.StopRequestTime, "the supervisor would restart send-wal during a switchover")
}

// TestReconcileRecordsStopWhenClusterNotFound checks that a deleted cluster
// prevents the automatic restart of a send-wal process that is not running.
func TestReconcileRecordsStopWhenClusterNotFound(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, cnpgv1.AddToScheme(scheme))

	sendWAL := supervisor.NewService(&supervisor.Definition{Exec: "false", AutoRestart: true})
	r := &SendWalClusterReconciler{
		Client:     fake.NewClientBuilder().WithScheme(scheme).Build(),
		PodName:    "cluster-example-1",
		supervisor: sendWAL,
	}

	_, err := r.Reconcile(t.Context(), reconcile.Request{Namespace: "default", Name: "cluster-example"})
	require.NoError(t, err)
	assert.NotZero(t, sendWAL.StopRequestTime, "the supervisor would restart send-wal without a cluster")
}
