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
	"strings"
	"sync"
	"time"

	"github.com/ccoveille/go-safecast/v2"
	"github.com/cloudnative-pg/machinery/pkg/log"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/metric"

	"github.com/cloudnative-pg/klio/core/internal/opentelemetry"
)

// Conn is a work queue as used by Klio.
type Conn struct {
	*StreamManager

	conn *nats.Conn

	// walQueue and backupQueue describe the two work queues, each consumed
	// by one consumer per cluster.
	walQueue    clusterQueue
	backupQueue clusterQueue
}

const (
	klioBackupStreamName = "klio-backup-stream"
	klioWalStreamName    = "klio-wal-stream"

	klioDLQBackupStreamName = "klio-dlq-backup-stream"
	klioDLQWalStreamName    = "klio-dlq-wal-stream"

	// klioBackupConsumerName and klioWalConsumerName are the prefixes of the
	// per-cluster consumer names (see clusterQueue.consumerName). They are
	// also the names of the single unfiltered consumers used by earlier
	// versions, which New deletes.
	klioBackupConsumerName = "klio-backup-consumer"
	klioWalConsumerName    = "klio-wal-consumer"

	// legacyKlioStreamName is the name of the single combined stream used by
	// Klio before the WAL/backup split. It is removed automatically on
	// startup when empty so the queue volume does not accumulate stale
	// streams across upgrades.
	legacyKlioStreamName = "KLIO"

	// obsoleteLatestUploadedWalStreamName is the name of the stream that
	// earlier versions used to record the latest WAL relayed to tier2 for
	// each cluster. Nothing reads it, so it is deleted on startup.
	obsoleteLatestUploadedWalStreamName = "klio-latest-uploaded-wal-per-cluster-stream"
)

// ErrPermanent marks a task handler failure that retrying cannot fix. A
// handler returns an error wrapping it to have the message redelivered at
// once instead of following the BackOff schedule, so that the task reaches
// the dead-letter queue right away.
var ErrPermanent = errors.New("permanent task failure")

// heartbeatInterval is how often the consumer sends an InProgress ack while
// a handler is still working. It must be lower than the smallest backoff
// configured on the WAL and backup consumers, so JetStream never times out
// AckWait and redelivers a message that is still being processed.
const heartbeatInterval = 15 * time.Second

const (
	// TaskOriginHeaderKey is the NATS message header describing the provenance
	// of a task.
	TaskOriginHeaderKey = "Klio-Task-Origin"
	// TaskOriginDLQRetry marks a task that was manually re-enqueued from the
	// dead-letter queue.
	TaskOriginDLQRetry = "dlq-retry"
)

// isDLQRetry reports whether the message was manually re-enqueued from the
// dead-letter queue.
func isDLQRetry(headers nats.Header) bool {
	return headers.Get(TaskOriginHeaderKey) == TaskOriginDLQRetry
}

const (
	// backupSubjectPrefix and walSubjectPrefix are the subject prefixes of
	// the backup and WAL tasks, followed by the cluster name.
	backupSubjectPrefix = "klio.backup."
	walSubjectPrefix    = "klio.wal."
)

func backupSubject(clusterName string) string {
	return backupSubjectPrefix + clusterName
}

func walSubject(clusterName string) string {
	return walSubjectPrefix + clusterName
}

// defaultDiscoveryInterval is how often a queue is checked for clusters whose
// tasks have no consumer yet. It bounds the delay before the first task of a
// new cluster is handled.
const defaultDiscoveryInterval = 5 * time.Second

// errConsumerStopped reports a consumer that stopped while its context was
// still active, for example because it was deleted.
var errConsumerStopped = errors.New("queue consumer stopped unexpectedly")

// New creates a new queue client.
func New(ctx context.Context, natsConnection *nats.Conn) (*Conn, error) {
	result := &Conn{
		conn:        natsConnection,
		walQueue:    newWALQueue(),
		backupQueue: newBackupQueue(),
	}

	streamManager, err := NewStreamManager(natsConnection)
	if err != nil {
		return nil, fmt.Errorf("while creating stream manager: %w", err)
	}
	result.StreamManager = streamManager
	js := streamManager.js

	// Drain and delete the legacy single KLIO stream before creating the
	// new ones, because its subjects (klio.*.wal, klio.*.backup) overlap
	// with the new layout (klio.wal.*, klio.backup.*).
	pending, err := drainLegacyStream(ctx, js)
	if err != nil {
		return nil, err
	}

	if err := js.DeleteStream(ctx, obsoleteLatestUploadedWalStreamName); err != nil &&
		!errors.Is(err, jetstream.ErrStreamNotFound) {
		return nil, fmt.Errorf("while deleting the obsolete %q stream: %w", obsoleteLatestUploadedWalStreamName, err)
	}

	if err := result.walQueue.configureStreams(ctx, js, "WAL"); err != nil {
		return nil, err
	}

	if err := result.backupQueue.configureStreams(ctx, js, "Backup"); err != nil {
		return nil, err
	}

	if err := republishLegacyMessages(ctx, js, pending); err != nil {
		return nil, err
	}

	return result, nil
}

// newWALQueue describes the WAL queue. Its consumers relay the WAL files of a
// cluster one at a time, in the order they were received.
func newWALQueue() clusterQueue {
	return clusterQueue{
		streamName:        klioWalStreamName,
		subjectPrefix:     walSubjectPrefix,
		consumerPrefix:    klioWalConsumerName,
		dlqName:           klioDLQWalStreamName,
		discoveryInterval: defaultDiscoveryInterval,
		template: jetstream.ConsumerConfig{
			AckPolicy:     jetstream.AckExplicitPolicy,
			MaxAckPending: 1,
			MaxDeliver:    10,
			// BackOff drives both the redelivery delay and the per-delivery
			// AckWait, so we do not set AckWait explicitly: it would be
			// ignored. The effective ceiling is the last BackOff entry.
			BackOff: []time.Duration{
				30 * time.Second,
				1 * time.Minute,
				2 * time.Minute,
				5 * time.Minute,
			},
		},
	}
}

// newBackupQueue describes the backup queue. Its consumers process the backup
// tasks of a cluster one at a time, so two relays never run for one cluster.
func newBackupQueue() clusterQueue {
	return clusterQueue{
		streamName:        klioBackupStreamName,
		subjectPrefix:     backupSubjectPrefix,
		consumerPrefix:    klioBackupConsumerName,
		dlqName:           klioDLQBackupStreamName,
		discoveryInterval: defaultDiscoveryInterval,
		template: jetstream.ConsumerConfig{
			AckPolicy:     jetstream.AckExplicitPolicy,
			MaxAckPending: 1,
			// Each backup task processes the full set of backups for a cluster,
			// so a failed task is naturally retried by the next one. Fewer attempts
			// here are acceptable.
			MaxDeliver: 5,
			// BackOff drives both the redelivery delay and the per-delivery
			// AckWait, so we do not set AckWait explicitly: it would be
			// ignored. The effective ceiling is the last BackOff entry.
			BackOff: []time.Duration{
				5 * time.Minute,
				10 * time.Minute,
				30 * time.Minute,
				1 * time.Hour,
			},
		},
	}
}

// legacyMessage holds a message read from the pre-split KLIO stream so
// it can be republished to the new per-purpose streams after they are
// created.
type legacyMessage struct {
	subject string
	data    []byte
}

// drainLegacyStream reads any pending messages from the pre-split KLIO
// stream and then deletes the stream so the new streams (whose subjects
// overlap) can be created. The drained messages are returned so the
// caller can republish them once the new streams exist.
func drainLegacyStream(ctx context.Context, js jetstream.JetStream) ([]legacyMessage, error) {
	logger := log.FromContext(ctx)

	stream, err := js.Stream(ctx, legacyKlioStreamName)
	if err != nil {
		if errors.Is(err, jetstream.ErrStreamNotFound) {
			return nil, nil
		}

		return nil, fmt.Errorf("while looking up legacy KLIO stream: %w", err)
	}

	info, err := stream.Info(ctx)
	if err != nil {
		return nil, fmt.Errorf("while getting legacy KLIO stream info: %w", err)
	}

	var pending []legacyMessage
	if info.State.Msgs > 0 {
		pending, err = readLegacyMessages(ctx, js, info.State.Msgs)
		if err != nil {
			return nil, fmt.Errorf("while reading legacy KLIO stream: %w", err)
		}
	}

	if err := js.DeleteStream(ctx, legacyKlioStreamName); err != nil {
		return nil, fmt.Errorf("while deleting legacy KLIO stream: %w", err)
	}

	if len(pending) > 0 {
		logger.Info(
			"Drained legacy KLIO stream, messages will be republished to the new streams",
			"pendingMessages", len(pending),
		)
	} else {
		logger.Info("Removed empty legacy KLIO stream from the queue volume")
	}

	return pending, nil
}

// readLegacyMessages fetches every message in the legacy stream via an
// ephemeral pull consumer with explicit ack (required by WorkQueue
// streams). Messages are not acked because the stream is deleted
// immediately after, which discards all sequences regardless.
func readLegacyMessages(
	ctx context.Context,
	js jetstream.JetStream,
	numMsgs uint64,
) ([]legacyMessage, error) {
	consumer, err := js.CreateOrUpdateConsumer(ctx, legacyKlioStreamName, jetstream.ConsumerConfig{
		AckPolicy:         jetstream.AckExplicitPolicy,
		InactiveThreshold: 0,
	})
	if err != nil {
		return nil, fmt.Errorf("while creating ephemeral consumer: %w", err)
	}

	fetchCount, err := safecast.Convert[int](numMsgs)
	if err != nil {
		return nil, fmt.Errorf("while converting message count: %w", err)
	}

	batch, err := consumer.FetchNoWait(fetchCount)
	if err != nil {
		return nil, fmt.Errorf("while fetching legacy messages: %w", err)
	}

	pending := make([]legacyMessage, 0, fetchCount)
	for msg := range batch.Messages() {
		pending = append(pending, legacyMessage{
			subject: msg.Subject(),
			data:    msg.Data(),
		})
	}

	if err := batch.Error(); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("while iterating legacy messages: %w", err)
	}

	return pending, nil
}

// republishLegacyMessages re-emits messages drained from the legacy KLIO
// stream onto the new per-purpose subjects.
func republishLegacyMessages(
	ctx context.Context,
	js jetstream.JetStream,
	pending []legacyMessage,
) error {
	if len(pending) == 0 {
		return nil
	}

	logger := log.FromContext(ctx)

	for _, msg := range pending {
		newSubject, err := translateLegacySubject(msg.subject)
		if err != nil {
			logger.Error(err, "Skipping legacy message with unrecognized subject",
				"subject", msg.subject)
			continue
		}

		if _, err := js.Publish(ctx, newSubject, msg.data); err != nil {
			return fmt.Errorf(
				"while republishing legacy message from %q to %q: %w",
				msg.subject, newSubject, err,
			)
		}
	}

	logger.Info("Republished legacy KLIO messages to the new streams",
		"count", len(pending))

	return nil
}

// translateLegacySubject maps an old klio.<cluster>.{wal,backup} subject
// to its new klio.{wal,backup}.<cluster> counterpart.
func translateLegacySubject(subject string) (string, error) {
	parts := strings.Split(subject, ".")
	const expectedTokens = 3
	if len(parts) != expectedTokens || parts[0] != "klio" {
		return "", fmt.Errorf("unrecognized legacy subject %q", subject)
	}

	cluster, kind := parts[1], parts[2]
	switch kind {
	case "wal":
		return walSubject(cluster), nil
	case "backup":
		return backupSubject(cluster), nil
	default:
		return "", fmt.Errorf("unrecognized legacy subject kind %q in %q", kind, subject)
	}
}

// Status contains statistics about the task queue.
type Status struct {
	// PendingBackups is the number of backup synchronization tasks pending in the queue.
	PendingBackups uint64

	// PendingWALs is the number of WAL relay tasks pending in the queue.
	PendingWALs uint64
}

// internalConsumeMessages starts consuming messages and ends
// when the context is canceled. The handler receives the headers of the
// message and its sequence in the stream.
//
// A task failing its last delivery attempt is counted on the
// klio.server.queue.dlq.captured metric against dlqName, the dead-letter queue
// stream JetStream moves it to.
func internalConsumeMessages[T clusterTask](
	ctx context.Context,
	handler func(ctx context.Context, t *T, headers nats.Header, streamSeq uint64) error,
	consumer jetstream.Consumer,
	dlqName string,
) error {
	logger := log.FromContext(ctx)

	// Read once: the attempt budget does not change while consuming.
	info, infoErr := consumer.Info(ctx)
	if infoErr != nil {
		return fmt.Errorf("while reading the queue consumer configuration: %w", infoErr)
	}
	maxDeliver := info.Config.MaxDeliver

	internalConsumer := messageCallback(ctx, handler, maxDeliver, dlqName)

	consumerContext, consumerError := consumer.Consume(internalConsumer, jetstream.ConsumeErrHandler(
		func(_ jetstream.ConsumeContext, err error) {
			logger.Error(err, "Queue consumer error")
		},
	))
	if consumerError != nil {
		return fmt.Errorf("while starting queue consumer: %w", consumerError)
	}

	return waitConsumer(ctx, consumerContext)
}

// waitConsumer waits until ctx is canceled or the consumer stops on its own,
// for example because it was deleted, which is reported as errConsumerStopped.
// In both cases it returns only after the message being handled, if any, is
// settled.
func waitConsumer(ctx context.Context, consumerContext jetstream.ConsumeContext) error {
	closed := consumerContext.Closed()
	select {
	case <-ctx.Done():
		consumerContext.Stop()
		<-closed

		return nil
	case <-closed:
	}

	// A consumer closing as ctx is canceled is a normal shutdown.
	if ctx.Err() == nil {
		return errConsumerStopped
	}

	return nil
}

// messageCallback returns the JetStream callback decoding a message as a T,
// running handler on it and settling it according to the outcome.
func messageCallback[T clusterTask](
	ctx context.Context,
	handler func(ctx context.Context, t *T, headers nats.Header, streamSeq uint64) error,
	maxDeliver int,
	dlqName string,
) func(msg jetstream.Msg) {
	logger := log.FromContext(ctx)

	return func(msg jetstream.Msg) {
		var task T

		if err := json.Unmarshal(msg.Data(), &task); err != nil {
			logger := logger.WithValues("bytes", msg.Data())
			logger.Error(err, "Detected invalid queue message, skipping and removing it from the queue")
			if ackError := msg.TermWithReason("Invalid message data"); ackError != nil {
				logger.Error(ackError, "Failed to terminate invalid queue message")
			}

			return
		}

		meta, err := msg.Metadata()
		if err != nil {
			logger.Error(err, "Error while fetching message metadata")
			if ackError := msg.TermWithReason("Metadata cannot be extracted"); ackError != nil {
				logger.Error(ackError, "Failed to terminate invalid queue message")
			}

			return
		}

		if meta.NumDelivered > 1 {
			logger.Info("Queue message redelivered: previous delivery was not acknowledged",
				"task", &task,
				"numDelivered", meta.NumDelivered,
				"publishedAt", meta.Timestamp)
		}

		err = internalRunTaskHandler(ctx, msg, func() error {
			return handler(ctx, &task, msg.Headers(), meta.Sequence.Stream)
		})
		if err != nil {
			countDLQCapture(ctx, meta.NumDelivered, maxDeliver, dlqName, task.Cluster())
		}
		settleMessage(ctx, msg, &task, err)
	}
}

// countDLQCapture counts a failed delivery on the klio.server.queue.dlq.captured
// metric when it was the last attempt, numDelivered having reached maxDeliver.
// The capture is counted here, when the handler returns an error on the last
// delivery attempt.
func countDLQCapture(ctx context.Context, numDelivered uint64, maxDeliver int, dlqName, clusterName string) {
	if maxDeliver <= 0 || numDelivered < uint64(maxDeliver) {
		return
	}

	opentelemetry.ServerQueue.DLQCaptured.Add(ctx, 1, metric.WithAttributes(
		opentelemetry.AttributeKeyStream.Of(dlqName),
		opentelemetry.AttributeKeyClusterName.Of(clusterName),
	))
}

// settleMessage settles msg according to the outcome handlerErr of its
// handler: acked on success, and otherwise left for redelivery, at once on a
// permanent failure.
func settleMessage(ctx context.Context, msg jetstream.Msg, task any, handlerErr error) {
	logger := log.FromContext(ctx)

	if handlerErr == nil {
		if err := msg.Ack(); err != nil {
			logger.Error(err, "Error while acking queue message, this message will be retried", "task", task)
		}

		return
	}

	logger.Error(handlerErr, "Error while handling queue message, retrying", "task", task)

	// We deliberately do not Nak a message on a transient failure: a plain
	// Nak triggers immediate redelivery and ignores the consumer's BackOff
	// schedule. Letting AckWait expire instead causes the server to use the
	// configured BackOff entry for the current delivery attempt.
	//
	// A permanent failure is the exception. Retrying cannot fix it, and
	// following the BackOff schedule would only hold the consumer before
	// dead-lettering the message. A plain Nak redelivers it at once, so it
	// uses up its attempts quickly and reaches the dead-letter queue, where
	// it is listed with the other failed tasks.
	if errors.Is(handlerErr, ErrPermanent) {
		if err := msg.Nak(); err != nil {
			logger.Error(err, "Failed to nak queue message, this message will be retried", "task", task)
		}
	}
}

// internalRunTaskHandler runs handleMessage while a background goroutine sends
// InProgress acks for msg, and guarantees the goroutine has exited before
// returning so the caller can safely Ack/Term the message.
func internalRunTaskHandler(
	ctx context.Context,
	msg jetstream.Msg,
	handleMessage func() error,
) error {
	// Send InProgress acks while the handler is still working to prevent
	// redeliveries due to AckWait expiration for long-running tasks. The
	// interval is well below every configured consumer backoff.
	heartbeatCtx, heartbeatCancel := context.WithCancel(ctx)
	var heartbeatWG sync.WaitGroup

	// Defers run LIFO: cancel the context first, then wait for the goroutine
	// to drain. Using defers also covers the case where handleMessage panics.
	defer heartbeatWG.Wait()
	defer heartbeatCancel()

	heartbeatWG.Go(func() {
		runHeartbeat(heartbeatCtx, msg, heartbeatInterval)
	})

	return handleMessage()
}

func runHeartbeat(
	ctx context.Context,
	msg jetstream.Msg,
	interval time.Duration,
) {
	if interval <= 0 {
		return
	}

	logger := log.FromContext(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := msg.InProgress(); err != nil {
				logger.Info("InProgress ack failed", "err", err)
			}
		}
	}
}
