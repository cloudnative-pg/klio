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

package queue

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func startBackupConsumer(t *testing.T, conn *Conn, handler BackupTaskHandler) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = conn.ConsumeBackupReceivedMessages(ctx, handler)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

func TestUpgradeReplaysDeadLetteredBackup(t *testing.T) {
	conn, js := newDLQTestConn(t)
	ctx := t.Context()
	useLegacyDLQ(t, js, conn.backupQueue)
	// Simulate an interrupted migration: the old consumer is already gone.
	for _, relay := range []bool{false, true} {
		seq := publishBackupTask(t, js, BackupTask{ClusterName: "cluster-a", SendToTier2: relay})
		seedDLQAdvisory(t, js, klioBackupStreamName, klioBackupConsumerName, seq)
	}
	upgraded, err := New(ctx, conn.conn)
	require.NoError(t, err)
	require.Zero(t, dlqMsgCount(t, upgraded.backupQueue.dlq))

	handled := make(chan bool, 2)
	startBackupConsumer(t, upgraded, func(_ context.Context, task *BackupTask) error {
		handled <- task.SendToTier2

		return nil
	})
	for _, relay := range []bool{false, true} {
		select {
		case got := <-handled:
			assert.Equal(t, relay, got)
		case <-time.After(5 * time.Second):
			t.Fatal("verification must not discard the later relay")
		}
	}
}

func TestBackupSerializesOnlyWithinCluster(t *testing.T) {
	conn, js := newDLQTestConn(t)
	conn.backupQueue.discoveryInterval = 50 * time.Millisecond
	publishBackupMessage(t, js, "a")
	started := make(chan string, 3)
	release := make(chan struct{})
	startBackupConsumer(t, conn, func(ctx context.Context, task *BackupTask) error {
		started <- task.ClusterName
		if task.ClusterName == "a" && !task.SendToTier2 {
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}

		return nil
	})
	expectStart := func(cluster string) {
		t.Helper()
		select {
		case got := <-started:
			require.Equal(t, cluster, got)
		case <-time.After(5 * time.Second):
			t.Fatalf("backup of %s did not start", cluster)
		}
	}
	expectStart("a")
	publishBackupTask(t, js, BackupTask{ClusterName: "a", SendToTier2: true})
	publishBackupMessage(t, js, "b")
	expectStart("b")
	require.Eventually(t, func() bool {
		info, err := conn.backupQueue.stream.Info(t.Context(), jetstream.WithSubjectFilter(backupSubject("*")))
		return err == nil && info.State.Subjects[backupSubject("a")] == 2 && info.State.Subjects[backupSubject("b")] == 0
	}, 5*time.Second, 20*time.Millisecond)
	require.Empty(t, started)
	close(release)
	expectStart("a")
}
