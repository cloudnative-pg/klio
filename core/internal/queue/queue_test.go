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
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// startNATSServer starts an embedded NATS server for testing.
func startNATSServer(t *testing.T) (*server.Server, string) {
	t.Helper()

	opts := &server.Options{
		Host:      "127.0.0.1",
		Port:      -1, // random port
		JetStream: true,
		StoreDir:  t.TempDir(),
	}

	ns, err := server.NewServer(opts)
	require.NoError(t, err, "failed to create NATS server")

	go ns.Start()

	if !ns.ReadyForConnections(4 * time.Second) {
		t.Fatal("NATS server not ready")
	}

	return ns, ns.ClientURL()
}

// streamHandle returns a jetstream.Stream for the named stream.
//
//nolint:ireturn // mirrors the third-party jetstream.Stream interface by design
func streamHandle(ctx context.Context, t *testing.T, nc *nats.Conn, name string) jetstream.Stream {
	t.Helper()

	js, err := jetstream.New(nc)
	require.NoError(t, err)

	stream, err := js.Stream(ctx, name)
	require.NoError(t, err)

	return stream
}

func TestNew(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	conn, err := New(context.Background(), nc)
	require.NoError(t, err)
	assert.NotNil(t, conn)
}

func TestNewRemovesEmptyLegacyStream(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	ctx := context.Background()

	js, err := jetstream.New(nc)
	require.NoError(t, err)

	_, err = js.CreateStream(ctx, jetstream.StreamConfig{
		Name:      legacyKlioStreamName,
		Retention: jetstream.WorkQueuePolicy,
		Subjects:  []string{"klio.*.wal", "klio.*.backup"},
		Storage:   jetstream.FileStorage,
	})
	require.NoError(t, err)

	_, err = New(ctx, nc)
	require.NoError(t, err)

	_, err = js.Stream(ctx, legacyKlioStreamName)
	require.ErrorIs(t, err, jetstream.ErrStreamNotFound,
		"empty legacy KLIO stream should be deleted on startup")
}

func TestNewMigratesNonEmptyLegacyStream(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	ctx := context.Background()

	js, err := jetstream.New(nc)
	require.NoError(t, err)

	_, err = js.CreateStream(ctx, jetstream.StreamConfig{
		Name:      legacyKlioStreamName,
		Retention: jetstream.WorkQueuePolicy,
		Subjects:  []string{"klio.*.wal", "klio.*.backup"},
		Storage:   jetstream.FileStorage,
	})
	require.NoError(t, err)

	walPayload, err := json.Marshal(WALTask{
		ClusterName: "leftover",
		WALName:     "000000010000000000000001",
	})
	require.NoError(t, err)
	_, err = js.Publish(ctx, "klio.leftover.wal", walPayload)
	require.NoError(t, err)

	backupPayload, err := json.Marshal(BackupTask{ClusterName: "leftover"})
	require.NoError(t, err)
	_, err = js.Publish(ctx, "klio.leftover.backup", backupPayload)
	require.NoError(t, err)

	conn, err := New(ctx, nc)
	require.NoError(t, err)

	_, err = js.Stream(ctx, legacyKlioStreamName)
	require.ErrorIs(t, err, jetstream.ErrStreamNotFound,
		"legacy KLIO stream must be removed after migration")

	walMsg, err := streamHandle(ctx, t, conn.conn, klioWalStreamName).GetLastMsgForSubject(ctx, walSubject("leftover"))
	require.NoError(t, err, "migrated WAL task must land on the new WAL stream")
	assert.JSONEq(t, string(walPayload), string(walMsg.Data))

	backupStream := streamHandle(ctx, t, conn.conn, klioBackupStreamName)
	backupMsg, err := backupStream.GetLastMsgForSubject(ctx, backupSubject("leftover"))
	require.NoError(t, err, "migrated backup task must land on the new backup stream")
	assert.JSONEq(t, string(backupPayload), string(backupMsg.Data))
}

func TestNotifyWALReceived(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	ctx := context.Background()
	conn, err := New(ctx, nc)
	require.NoError(t, err)

	// Test sending a notification
	task := &WALTask{
		ClusterName: "test-cluster",
		WALName:     "000000010000000000000001",
	}

	err = conn.NotifyWALReceived(ctx, task)
	require.NoError(t, err, "NotifyWALReceived should succeed")
}

func TestWALTaskSerialization(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	ctx := context.Background()
	conn, err := New(ctx, nc)
	require.NoError(t, err)

	task := &WALTask{
		ClusterName: "serialization-cluster",
		WALName:     "000000010000000000000001",
	}

	err = conn.NotifyWALReceived(ctx, task)
	require.NoError(t, err)

	// Read the message back from the WAL stream and verify its payload.
	msg, err := streamHandle(ctx, t, conn.conn, klioWalStreamName).GetLastMsgForSubject(ctx, walSubject(task.ClusterName))
	require.NoError(t, err)
	assert.Contains(t, string(msg.Data), "serialization-cluster")
	assert.Contains(t, string(msg.Data), "000000010000000000000001")
}

func TestNotifyBackupReceived(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	ctx := context.Background()
	conn, err := New(ctx, nc)
	require.NoError(t, err)

	task := &BackupTask{
		ClusterName: "test-cluster",
	}

	err = conn.NotifyBackupReceived(ctx, task)
	require.NoError(t, err)
}

func TestBackupTaskSerialization(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	ctx := context.Background()
	conn, err := New(ctx, nc)
	require.NoError(t, err)

	task := &BackupTask{
		ClusterName: "serialization-cluster",
		SendToTier2: true,
	}

	err = conn.NotifyBackupReceived(ctx, task)
	require.NoError(t, err)

	backupStream := streamHandle(ctx, t, conn.conn, klioBackupStreamName)
	msg, err := backupStream.GetLastMsgForSubject(ctx, backupSubject(task.ClusterName))
	require.NoError(t, err)
	assert.Contains(t, string(msg.Data), "serialization-cluster")

	var decoded BackupTask
	require.NoError(t, json.Unmarshal(msg.Data, &decoded))
	assert.Equal(t, "serialization-cluster", decoded.ClusterName)
	assert.True(t, decoded.SendToTier2, "SendToTier2 should round-trip through the queue")
}

func TestStreamIsolation(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	ctx := context.Background()
	conn, err := New(ctx, nc)
	require.NoError(t, err)

	require.NoError(t, conn.NotifyWALReceived(ctx, &WALTask{
		ClusterName: "iso-cluster",
		WALName:     "000000010000000000000001",
	}))
	require.NoError(t, conn.NotifyBackupReceived(ctx, &BackupTask{
		ClusterName: "iso-cluster",
	}))

	walInfo, err := streamHandle(ctx, t, conn.conn, klioWalStreamName).Info(ctx)
	require.NoError(t, err)
	assert.Equal(t, uint64(1), walInfo.State.Msgs, "WAL stream should have exactly 1 message")

	backupInfo, err := streamHandle(ctx, t, conn.conn, klioBackupStreamName).Info(ctx)
	require.NoError(t, err)
	assert.Equal(t, uint64(1), backupInfo.State.Msgs, "backup stream should have exactly 1 message")
}

// TestNewDeletesObsoleteLatestUploadedStream verifies that New deletes the
// latest-uploaded-WAL stream left by earlier versions, which nothing reads.
func TestNewDeletesObsoleteLatestUploadedStream(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	ctx := t.Context()
	js, err := jetstream.New(nc)
	require.NoError(t, err)

	_, err = js.CreateStream(ctx, jetstream.StreamConfig{
		Name:     obsoleteLatestUploadedWalStreamName,
		Subjects: []string{"klio.latest-uploaded-wal.*"},
	})
	require.NoError(t, err)

	_, err = New(ctx, nc)
	require.NoError(t, err)

	_, err = js.Stream(ctx, obsoleteLatestUploadedWalStreamName)
	require.ErrorIs(t, err, jetstream.ErrStreamNotFound)
}

// TestConsumerRetryConfig pins the bounded-retry configuration of the
// production WAL and backup consumers so that accidental regressions
// (e.g. dropping MaxDeliver or BackOff) are caught.
func TestConsumerRetryConfig(t *testing.T) {
	walQueue := newWALQueue()
	walConfig := walQueue.consumerConfig("cluster-a")
	assert.Equal(t, "klio-wal-consumer-cluster-a", walConfig.Durable)
	assert.Equal(t, "klio.wal.cluster-a", walConfig.FilterSubject)
	assert.Equal(t, 1, walConfig.MaxAckPending, "WAL consumer must relay a cluster's WALs in order")
	assert.Equal(t, 10, walConfig.MaxDeliver, "WAL consumer must bound retries")
	assert.Equal(t, []time.Duration{
		30 * time.Second,
		1 * time.Minute,
		2 * time.Minute,
		5 * time.Minute,
	}, walConfig.BackOff)

	backupQueue := newBackupQueue()
	backupConfig := backupQueue.consumerConfig("cluster-a")
	assert.Equal(t, "klio-backup-consumer-cluster-a", backupConfig.Durable)
	assert.Equal(t, "klio.backup.cluster-a", backupConfig.FilterSubject)
	assert.Equal(t, 1, backupConfig.MaxAckPending, "backup consumer must process a cluster's tasks one at a time")
	assert.Equal(t, 5, backupConfig.MaxDeliver, "backup consumer must bound retries")
	assert.Equal(t, []time.Duration{
		5 * time.Minute,
		10 * time.Minute,
		30 * time.Minute,
		1 * time.Hour,
	}, backupConfig.BackOff)
}

// newTestConsumer creates a dedicated work-queue stream and a durable consumer
// with a short AckWait and a small MaxDeliver, so retry/termination behavior
// can be exercised quickly without the long production backoff schedule.
//
//nolint:ireturn // mirrors the jetstream API surface
func newTestConsumer(
	t *testing.T,
	nc *nats.Conn,
	subject string,
	maxDeliver int,
	ackWait time.Duration,
) (jetstream.JetStream, jetstream.Consumer) {
	t.Helper()

	ctx := context.Background()

	js, err := jetstream.New(nc)
	require.NoError(t, err)

	_, err = js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:      "test-stream",
		Retention: jetstream.WorkQueuePolicy,
		Subjects:  []string{subject},
		Storage:   jetstream.MemoryStorage,
	})
	require.NoError(t, err)

	consumer, err := js.CreateOrUpdateConsumer(ctx, "test-stream", jetstream.ConsumerConfig{
		Name:          "test-consumer",
		Durable:       "test-consumer",
		AckPolicy:     jetstream.AckExplicitPolicy,
		MaxAckPending: 1,
		MaxDeliver:    maxDeliver,
		AckWait:       ackWait,
	})
	require.NoError(t, err)

	return js, consumer
}

func TestInternalConsumeMessagesAcksOnSuccess(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	const subject = "test.success"
	js, consumer := newTestConsumer(t, nc, subject, 5, 500*time.Millisecond)

	var calls atomic.Int32
	handler := func(_ context.Context, _ *WALTask, _ nats.Header, _ uint64) error {
		calls.Add(1)

		return nil
	}

	ctx := t.Context()
	go func() {
		_ = internalConsumeMessages(ctx, handler, consumer, klioDLQWalStreamName)
	}()

	payload, err := json.Marshal(WALTask{ClusterName: "c", WALName: "w"})
	require.NoError(t, err)
	_, err = js.Publish(ctx, subject, payload)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		return calls.Load() == 1
	}, 2*time.Second, 20*time.Millisecond)

	// Give a redelivery window a chance to (incorrectly) fire, then assert the
	// handler was invoked exactly once because the message was acked.
	time.Sleep(time.Second)
	assert.Equal(t, int32(1), calls.Load(), "successful message must be acked, not redelivered")
}

func TestInternalConsumeMessagesTerminatesInvalidMessage(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	const subject = "test.invalid"
	js, consumer := newTestConsumer(t, nc, subject, 5, 500*time.Millisecond)

	var calls atomic.Int32
	handler := func(_ context.Context, _ *WALTask, _ nats.Header, _ uint64) error {
		calls.Add(1)

		return nil
	}

	ctx := t.Context()
	go func() {
		_ = internalConsumeMessages(ctx, handler, consumer, klioDLQWalStreamName)
	}()

	_, err = js.Publish(ctx, subject, []byte("not-json"))
	require.NoError(t, err)

	stream, err := js.Stream(ctx, "test-stream")
	require.NoError(t, err)

	// The invalid message must be terminated and removed from the work queue.
	require.Eventually(t, func() bool {
		info, infoErr := stream.Info(ctx)
		require.NoError(t, infoErr)

		return info.State.Msgs == 0
	}, 2*time.Second, 20*time.Millisecond)

	assert.Equal(t, int32(0), calls.Load(), "handler must not run for an invalid message")
}

func TestInternalConsumeMessagesRetriesPermanentFailureAtOnce(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	// An AckWait far longer than the test: only an immediate redelivery can
	// use up the attempts in time.
	const subject = "test.permanent"
	const maxDeliver = 5
	js, consumer := newTestConsumer(t, nc, subject, maxDeliver, time.Minute)

	var calls atomic.Int32
	handler := func(_ context.Context, _ *WALTask, _ nats.Header, _ uint64) error {
		calls.Add(1)

		return fmt.Errorf("%w: file is gone", ErrPermanent)
	}

	ctx := t.Context()
	go func() {
		_ = internalConsumeMessages(ctx, handler, consumer, klioDLQWalStreamName)
	}()

	payload, err := json.Marshal(WALTask{ClusterName: "c", WALName: "w"})
	require.NoError(t, err)
	_, err = js.Publish(ctx, subject, payload)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		return calls.Load() == int32(maxDeliver)
	}, 5*time.Second, 20*time.Millisecond, "a permanently failed message must use up its attempts at once")

	// Once the attempts are used up the message is not delivered again.
	time.Sleep(500 * time.Millisecond)
	assert.Equal(t, int32(maxDeliver), calls.Load())
}

func TestInternalConsumeMessagesRetriesUntilMaxDeliver(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	const subject = "test.retry"
	const maxDeliver = 3
	js, consumer := newTestConsumer(t, nc, subject, maxDeliver, 300*time.Millisecond)

	var calls atomic.Int32
	handler := func(_ context.Context, _ *WALTask, _ nats.Header, _ uint64) error {
		calls.Add(1)

		return errors.New("boom")
	}

	ctx := t.Context()
	go func() {
		_ = internalConsumeMessages(ctx, handler, consumer, klioDLQWalStreamName)
	}()

	payload, err := json.Marshal(WALTask{ClusterName: "c", WALName: "w"})
	require.NoError(t, err)
	_, err = js.Publish(ctx, subject, payload)
	require.NoError(t, err)

	// The handler is retried exactly MaxDeliver times and then no more: the
	// consumer stops redelivering once the attempt budget is exhausted.
	require.Eventually(t, func() bool {
		return calls.Load() == int32(maxDeliver)
	}, 5*time.Second, 50*time.Millisecond)

	// Give a further redelivery window a chance to fire and confirm the count
	// stays put.
	time.Sleep(time.Second)
	assert.Equal(t, int32(maxDeliver), calls.Load(),
		"a permanently failing message must be retried exactly MaxDeliver times")

	// Note: the message is neither acked nor terminated, so on a WorkQueue
	// stream it remains stored after the retry budget is spent. This documents
	// current behavior rather than asserting it is desirable.
	stream, err := js.Stream(ctx, "test-stream")
	require.NoError(t, err)
	info, err := stream.Info(ctx)
	require.NoError(t, err)
	assert.Equal(t, uint64(1), info.State.Msgs,
		"poison message is retained in the work queue after MaxDeliver")
}

// TestRunHeartbeatPreventsRedelivery verifies that the heartbeat keeps an
// in-flight message alive past its AckWait, and that redelivery resumes once
// the heartbeat stops.
func TestRunHeartbeatPreventsRedelivery(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	const subject = "test.heartbeat"
	const ackWait = 500 * time.Millisecond
	js, consumer := newTestConsumer(t, nc, subject, 5, ackWait)

	ctx := context.Background()
	_, err = js.Publish(ctx, subject, []byte("payload"))
	require.NoError(t, err)

	// Fetch the message so it becomes in-flight with its AckWait timer running.
	batch, err := consumer.Fetch(1)
	require.NoError(t, err)
	var msg jetstream.Msg
	for m := range batch.Messages() {
		msg = m
	}
	require.NoError(t, batch.Error())
	require.NotNil(t, msg)

	meta, err := msg.Metadata()
	require.NoError(t, err)
	require.Equal(t, uint64(1), meta.NumDelivered)

	// Run the heartbeat with an interval well below AckWait.
	heartbeatCtx, heartbeatCancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		runHeartbeat(heartbeatCtx, msg, 150*time.Millisecond)
		close(done)
	}()

	// While the heartbeat runs, the message must not be redelivered even though
	// we hold it for longer than AckWait.
	time.Sleep(3 * ackWait)
	emptyBatch, err := consumer.Fetch(1, jetstream.FetchMaxWait(200*time.Millisecond))
	require.NoError(t, err)
	for range emptyBatch.Messages() {
		t.Fatal("message was redelivered while the heartbeat was active")
	}
	require.NoError(t, emptyBatch.Error())

	// Stop the heartbeat and let AckWait expire: the message is now redelivered.
	heartbeatCancel()
	<-done

	require.Eventually(t, func() bool {
		redelivered, fetchErr := consumer.Fetch(1, jetstream.FetchMaxWait(200*time.Millisecond))
		require.NoError(t, fetchErr)
		for m := range redelivered.Messages() {
			redeliveredMeta, metaErr := m.Metadata()
			require.NoError(t, metaErr)
			if redeliveredMeta.NumDelivered >= 2 {
				return true
			}
		}

		return false
	}, 3*time.Second, 50*time.Millisecond)
}

// TestDLQStreamsConfig verifies that New provisions the two dead-letter queue
// streams subscribed to the MAX_DELIVERIES advisory of their source consumers,
// with a retain-only (LimitsPolicy) retention so captured advisories are kept
// rather than consumed.
func TestDLQStreamsConfig(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	ctx := context.Background()
	conn, err := New(ctx, nc)
	require.NoError(t, err)

	walInfo, err := streamHandle(ctx, t, conn.conn, klioDLQWalStreamName).Info(ctx)
	require.NoError(t, err)
	assert.Equal(t, klioDLQWalStreamName, walInfo.Config.Name)
	assert.Equal(t, jetstream.LimitsPolicy, walInfo.Config.Retention,
		"DLQ must retain advisories, not consume them like a work queue")
	assert.Equal(t, []string{
		server.JSAdvisoryConsumerMaxDeliveryExceedPre + "." + klioWalStreamName + ".*",
	}, walInfo.Config.Subjects,
		"WAL DLQ must subscribe to the MAX_DELIVERIES advisory of every per-cluster WAL consumer")

	backupInfo, err := streamHandle(ctx, t, conn.conn, klioDLQBackupStreamName).Info(ctx)
	require.NoError(t, err)
	assert.Equal(t, klioDLQBackupStreamName, backupInfo.Config.Name)
	assert.Equal(t, jetstream.LimitsPolicy, backupInfo.Config.Retention)
	assert.Equal(t, []string{
		server.JSAdvisoryConsumerMaxDeliveryExceedPre + "." + klioBackupStreamName + ".*",
	}, backupInfo.Config.Subjects,
		"backup DLQ must subscribe to the MAX_DELIVERIES advisory of every per-cluster backup consumer")
}

// TestDLQCapturesMaxDeliveryAdvisory exercises the end-to-end capture path: a
// poison message that exhausts MaxDeliver must produce exactly one advisory in
// the DLQ stream, and that advisory's StreamSeq must point back to the original
// payload, which stays retained in the source work queue and can be fetched on
// demand.
func TestDLQCapturesMaxDeliveryAdvisory(t *testing.T) {
	ns, url := startNATSServer(t)
	defer ns.Shutdown()

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	defer nc.Close()

	const subject = "test.dlq"
	const maxDeliver = 3
	js, consumer := newTestConsumer(t, nc, subject, maxDeliver, 300*time.Millisecond)

	// A DLQ stream subscribed to the test consumer's MAX_DELIVERIES advisory,
	// mirroring how New wires the production DLQ streams.
	dlqSubject := server.JSAdvisoryConsumerMaxDeliveryExceedPre + ".test-stream.test-consumer"
	dlqStream, err := js.CreateOrUpdateStream(t.Context(), jetstream.StreamConfig{
		Name:      "test-dlq-stream",
		Retention: jetstream.LimitsPolicy,
		Subjects:  []string{dlqSubject},
		Storage:   jetstream.MemoryStorage,
	})
	require.NoError(t, err)

	handler := func(_ context.Context, _ *WALTask, _ nats.Header, _ uint64) error {
		return errors.New("boom")
	}

	ctx := t.Context()
	go func() {
		_ = internalConsumeMessages(ctx, handler, consumer, klioDLQWalStreamName)
	}()

	payload, err := json.Marshal(WALTask{ClusterName: "c", WALName: "w"})
	require.NoError(t, err)
	_, err = js.Publish(ctx, subject, payload)
	require.NoError(t, err)

	// Exactly one advisory is captured once the delivery budget is spent.
	require.Eventually(t, func() bool {
		info, infoErr := dlqStream.Info(ctx)
		require.NoError(t, infoErr)

		return info.State.Msgs == 1
	}, 5*time.Second, 50*time.Millisecond)

	// Give a further window to confirm no duplicate advisory is captured.
	time.Sleep(time.Second)
	info, err := dlqStream.Info(ctx)
	require.NoError(t, err)
	require.Equal(t, uint64(1), info.State.Msgs,
		"a single poison message must yield exactly one DLQ advisory")

	advMsg, err := dlqStream.GetMsg(ctx, 1)
	require.NoError(t, err)

	var advisory server.JSConsumerDeliveryExceededAdvisory
	require.NoError(t, json.Unmarshal(advMsg.Data, &advisory))
	assert.Equal(t, "test-stream", advisory.Stream)
	assert.Equal(t, "test-consumer", advisory.Consumer)
	assert.Equal(t, uint64(maxDeliver), advisory.Deliveries)

	// The advisory is only a pointer: the payload itself is fetched on demand
	// from the source stream by the StreamSeq it carries.
	origMsg, err := js.Stream(ctx, "test-stream")
	require.NoError(t, err)
	original, err := origMsg.GetMsg(ctx, advisory.StreamSeq)
	require.NoError(t, err)
	assert.JSONEq(t, string(payload), string(original.Data),
		"DLQ advisory StreamSeq must resolve to the retained original payload")
}

func useLegacyDLQ(t *testing.T, js jetstream.JetStream, cq clusterQueue) {
	t.Helper()
	cfg := cq.dlq.CachedInfo().Config
	cfg.Subjects = []string{cq.advisoryPrefix() + cq.consumerPrefix}
	_, err := js.UpdateStream(t.Context(), cfg)
	require.NoError(t, err)
}

func TestUpgradeFromSingleWALConsumer(t *testing.T) {
	conn, js := newDLQTestConn(t)
	ctx := t.Context()
	useLegacyDLQ(t, js, conn.walQueue)

	// Earlier versions: one consumer, without a subject filter, for the WAL
	// tasks of every cluster. newDLQTestConn did not create it, so it is
	// created here with the old name and a short retry schedule.
	legacy, err := js.CreateOrUpdateConsumer(ctx, klioWalStreamName, jetstream.ConsumerConfig{
		Durable:       klioWalConsumerName,
		AckPolicy:     jetstream.AckExplicitPolicy,
		MaxAckPending: 1,
		MaxDeliver:    2,
		AckWait:       200 * time.Millisecond,
	})
	require.NoError(t, err)

	const failing, later = "000000010000000000000001", "000000010000000000000002"
	// A previous manual retry still carries the retry marker. Its first
	// failed replay must not purge the message being processed.
	publishWALMessage(t, js, "cluster-a", true)

	// Let the old consumer fail the task until it is dead-lettered, then stop
	// it, as a server shutting down for the upgrade does. The task stays in
	// the WAL stream: dead-lettering only adds an entry to the DLQ stream.
	legacyCtx, stopLegacy := context.WithCancel(ctx)
	legacyDone := make(chan struct{})
	go func() {
		defer close(legacyDone)
		_ = internalConsumeMessages(legacyCtx, func(context.Context, *WALTask, nats.Header, uint64) error {
			return errTestRelay
		}, legacy, klioDLQWalStreamName)
	}()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		failed, err := conn.ListFailedWALTasks(ctx)
		assert.NoError(c, err)
		assert.Len(c, failed, 1)
	}, 5*time.Second, 50*time.Millisecond)
	stopLegacy()
	<-legacyDone
	old, err := conn.ListFailedWALTasks(ctx)
	require.NoError(t, err)
	require.Len(t, old, 1)

	// A WAL received after the failing one, still waiting in the stream.
	publishWAL(t, conn, "cluster-a", later)

	// Start the new version. New must delete the old consumer: the stream is
	// a work queue, which refuses a per-cluster consumer whose filter overlaps
	// the unfiltered one, so nothing below would be delivered otherwise.
	upgraded, err := New(ctx, conn.conn)
	require.NoError(t, err)
	require.Zero(t, dlqMsgCount(t, upgraded.walQueue.dlq))
	fastConsumers(upgraded, 2)

	// The failing WAL keeps failing after the upgrade, the later one works.
	var handled handledWALs
	startWALConsumer(t, upgraded, func(_ context.Context, task *WALTask) error {
		handled.add(task)
		if task.WALName == failing {
			return errTestRelay
		}

		return nil
	})

	// The new consumer has no memory of the old one's deliveries, so the
	// dead-lettered task is delivered again, twice (MaxDeliver), and only
	// then the later WAL: the order of the cluster's WALs is kept.
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Equal(c, []string{failing, failing, later}, handled.of("cluster-a"))
	}, 5*time.Second, 50*time.Millisecond)

	// Another restart must preserve the new advisory.
	restarted, err := New(ctx, conn.conn)
	require.NoError(t, err)
	failed, err := restarted.ListFailedWALTasks(ctx)
	require.NoError(t, err)
	require.Len(t, failed, 1)
	assert.Equal(t, failing, failed[0].Task.WALName)

	assert.Greater(t, failed[0].Sequence, old[0].Sequence)
}
