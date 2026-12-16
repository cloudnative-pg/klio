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
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errTestRelay = errors.New("tier2 unreachable")

// fastConsumers makes the per-cluster consumers of conn, for WALs and
// backups, start within 100ms and dead-letter a task after maxDeliver
// deliveries 200ms apart, instead of following the production schedule.
func fastConsumers(conn *Conn, maxDeliver int) {
	for _, cq := range []*clusterQueue{&conn.walQueue, &conn.backupQueue} {
		cq.discoveryInterval = 100 * time.Millisecond
		cq.template.MaxDeliver = maxDeliver
		cq.template.AckWait = 200 * time.Millisecond
		cq.template.BackOff = nil
	}
}

// walConsumerName is the name of the WAL consumer of clusterName.
func walConsumerName(clusterName string) string {
	cq := newWALQueue()

	return cq.consumerName(clusterName)
}

// handledWALs records the WAL tasks a handler was called with, in order.
type handledWALs struct {
	mu   sync.Mutex
	wals map[string][]string
}

func (h *handledWALs) add(t *WALTask) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.wals == nil {
		h.wals = map[string][]string{}
	}
	h.wals[t.ClusterName] = append(h.wals[t.ClusterName], t.WALName)
}

func (h *handledWALs) of(cluster string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return append([]string(nil), h.wals[cluster]...)
}

func publishWAL(t *testing.T, conn *Conn, cluster, walName string) {
	t.Helper()
	task := WALTask{ClusterName: cluster, WALName: walName}
	require.NoError(t, conn.notifyMessage(t.Context(), walSubject(cluster), task, nil))
}

func startWALConsumer(t *testing.T, conn *Conn, handler WALTaskHandler) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = conn.ConsumeWALReceivedMessages(ctx, handler)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

// TestConsumeWALIsolatesClusters checks that a cluster whose WAL keeps failing
// holds back only its own later WALs, while another cluster's WALs are relayed
// in order.
func TestConsumeWALIsolatesClusters(t *testing.T) {
	conn, _ := newDLQTestConn(t)
	fastConsumers(conn, 1000)

	for _, w := range []string{"000000010000000000000001", "000000010000000000000002"} {
		publishWAL(t, conn, "broken", w)
	}
	healthy := []string{"000000010000000000000001", "000000010000000000000002", "000000010000000000000003"}
	var handled handledWALs
	startWALConsumer(t, conn, func(_ context.Context, task *WALTask) error {
		handled.add(task)
		if task.ClusterName == "broken" {
			return errTestRelay
		}

		return nil
	})

	require.Eventually(t, func() bool {
		return len(handled.of("broken")) >= 2
	}, 5*time.Second, 50*time.Millisecond)
	for _, w := range healthy {
		publishWAL(t, conn, "healthy", w)
	}
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Equal(c, healthy, handled.of("healthy"))
	}, 5*time.Second, 50*time.Millisecond)

	broken := handled.of("broken")
	require.NotEmpty(t, broken)
	for _, w := range broken {
		assert.Equal(t, "000000010000000000000001", w, "a later WAL must wait for the failing one")
	}
}

func TestConsumeWALRestartsDeletedConsumer(t *testing.T) {
	conn, js := newDLQTestConn(t)
	fastConsumers(conn, 10)

	var handled handledWALs
	startWALConsumer(t, conn, func(_ context.Context, task *WALTask) error {
		handled.add(task)
		return nil
	})
	publishWAL(t, conn, "cluster-a", "first")
	stream := streamHandle(t.Context(), t, conn.conn, klioWalStreamName)
	require.Eventually(t, func() bool {
		info, err := stream.Info(t.Context())
		return err == nil && info.State.Msgs == 0 && len(handled.of("cluster-a")) == 1
	}, 5*time.Second, 50*time.Millisecond)

	require.NoError(t, js.DeleteConsumer(t.Context(), klioWalStreamName, walConsumerName("cluster-a")))
	publishWAL(t, conn, "cluster-a", "second")

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Equal(c, []string{"first", "second"}, handled.of("cluster-a"))
	}, 10*time.Second, 50*time.Millisecond)
}

func TestConsumeWALWaitsForHandlerOnCancellation(t *testing.T) {
	conn, _ := newDLQTestConn(t)
	fastConsumers(conn, 10)

	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = conn.ConsumeWALReceivedMessages(ctx, func(context.Context, *WALTask) error {
			close(started)
			<-release
			return nil
		})
	}()

	publishWAL(t, conn, "cluster-a", "first")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	cancel()
	select {
	case <-done:
		t.Fatal("consumer returned before the handler completed")
	case <-time.After(200 * time.Millisecond):
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("consumer did not stop after the handler completed")
	}
}
