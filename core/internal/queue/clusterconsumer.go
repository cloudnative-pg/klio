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
	"fmt"
	"strings"
	"time"

	"github.com/cloudnative-pg/machinery/pkg/log"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/metric"

	"github.com/cloudnative-pg/klio/core/internal/opentelemetry"
)

type taskHandler[T clusterTask] func(ctx context.Context, t *T, headers nats.Header, streamSeq uint64) error

// clusterQueue shares one work stream and one dead-letter stream across
// clusters for a single task type (WAL or backup).
type clusterQueue struct {
	// configureStreams opens the named streams and retains their handles for polling.
	streamName string
	dlqName    string
	stream     jetstream.Stream
	dlq        jetstream.Stream
	// Work subjects end in the cluster name; advisory subjects end in the
	// durable consumer name. The old unfiltered consumer used consumerPrefix alone.
	subjectPrefix  string
	consumerPrefix string
	// Each cluster inherits the same delivery and retry policy.
	template jetstream.ConsumerConfig
	// How often to discover clusters with pending work and restart stopped workers.
	discoveryInterval time.Duration
}

func (cq *clusterQueue) configureStreams(ctx context.Context, js jetstream.JetStream, kind string) error {
	var err error
	cq.stream, err = js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:        cq.streamName,
		Retention:   jetstream.WorkQueuePolicy,
		Description: "Klio " + kind + " Stream",
		Subjects:    []string{cq.subjectPrefix + "*"},
		Storage:     jetstream.FileStorage,
	})
	if err != nil {
		return fmt.Errorf("while creating or updating JetStream stream %q: %w", cq.streamName, err)
	}
	cq.dlq, err = js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:        cq.dlqName,
		Retention:   jetstream.LimitsPolicy,
		Description: "Klio Dead Letter Queue " + kind + " Stream",
		Subjects:    []string{cq.advisoryPrefix() + "*"},
		Storage:     jetstream.FileStorage,
	})
	if err != nil {
		return fmt.Errorf("while creating or updating JetStream stream %q: %w", cq.dlqName, err)
	}

	// Work queues reject filters overlapping the old unfiltered consumer.
	if err := cq.stream.DeleteConsumer(ctx, cq.consumerPrefix); err != nil &&
		!errors.Is(err, jetstream.ErrConsumerNotFound) {
		return fmt.Errorf("while deleting the obsolete %q consumer: %w", cq.consumerPrefix, err)
	}

	// The new consumers replay the original messages. An old advisory would
	// let DLQ cleanup delete a message still awaiting replay. Purge only the
	// old consumer's exact subject, even if a previous startup already
	// deleted that consumer and stopped before reaching this step.
	subject := cq.advisoryPrefix() + cq.consumerPrefix
	if err := cq.dlq.Purge(ctx, jetstream.WithPurgeSubject(subject)); err != nil {
		return fmt.Errorf("while purging legacy advisories for %q: %w", subject, err)
	}

	return nil
}

func (cq *clusterQueue) advisoryPrefix() string {
	return fmt.Sprintf("%s.%s.", server.JSAdvisoryConsumerMaxDeliveryExceedPre, cq.streamName)
}

func (cq *clusterQueue) consumerName(clusterName string) string {
	return cq.consumerPrefix + "-" + clusterName
}

// MaxAckPending is one per consumer. Filtering by cluster lets other clusters
// progress while this one waits for its current task to finish or exhaust retries.
func (cq *clusterQueue) consumerConfig(clusterName string) jetstream.ConsumerConfig {
	cfg := cq.template
	cfg.Name = cq.consumerName(clusterName)
	cfg.Durable = cfg.Name
	cfg.FilterSubject = cq.subjectPrefix + clusterName

	return cfg
}

// consumePerCluster polls work subjects for clusters without a running worker.
// It waits for all workers on shutdown. Idle workers stay subscribed until then;
// deleting their durables would reset retries and replay dead-lettered messages.
func consumePerCluster[T clusterTask](
	ctx context.Context,
	cq clusterQueue,
	newHandler func(context.Context) taskHandler[T],
) error {
	workers := make(map[string]chan struct{})
	defer func() {
		for _, done := range workers {
			<-done
		}
	}()

	known := cq.knownClusters(ctx)
	ticker := time.NewTicker(cq.discoveryInterval)
	defer ticker.Stop()

	for {
		tasks, err := subjectsPerCluster(ctx, cq.stream, cq.subjectPrefix)
		if err != nil {
			log.FromContext(ctx).Error(err, "Failed to discover queued tasks", "stream", cq.streamName)
		} else {
			for cluster := range tasks {
				if done := workers[cluster]; done != nil {
					select {
					case <-done:
						// Restart a worker that stopped unexpectedly.
					default:
						continue
					}
				}
				workers[cluster] = startClusterConsumer(ctx, &cq, cluster, newHandler)
			}
			cq.recordMessages(ctx, known, tasks)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// startClusterConsumer runs a cluster's handler until cancellation or failure.
// Closing done signals that the worker can be replaced without overlapping it.
func startClusterConsumer[T clusterTask](
	ctx context.Context, cq *clusterQueue, cluster string, newHandler func(context.Context) taskHandler[T],
) chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		logger := log.FromContext(ctx).WithValues("cluster", cluster, "stream", cq.streamName)
		clusterCtx := log.IntoContext(ctx, logger)
		consumer, err := cq.stream.CreateOrUpdateConsumer(ctx, cq.consumerConfig(cluster))
		if err != nil {
			logger.Error(err, "Failed to create queue consumer, retrying")
			return
		}
		if err := internalConsumeMessages(clusterCtx, newHandler(clusterCtx), consumer, cq.dlqName); err != nil {
			logger.Error(err, "Queue consumer stopped, retrying")
		}
	}()

	return done
}

// knownClusters returns the clusters with a consumer, so that they are
// reported after a restart even when their queues are empty.
func (cq *clusterQueue) knownClusters(ctx context.Context) map[string]struct{} {
	known := make(map[string]struct{})
	names := cq.stream.ConsumerNames(ctx)
	for name := range names.Name() {
		if cluster, ok := strings.CutPrefix(name, cq.consumerPrefix+"-"); ok {
			known[cluster] = struct{}{}
		}
	}
	if err := names.Err(); err != nil {
		log.FromContext(ctx).Error(err, "Failed to list the queue consumers", "stream", cq.streamName)
	}

	return known
}

// subjectsPerCluster reads counts without fetching individual messages.
// The suffix identifies the cluster for work and its consumer for DLQ entries.
func subjectsPerCluster(ctx context.Context, stream jetstream.Stream, prefix string) (map[string]uint64, error) {
	info, err := stream.Info(ctx, jetstream.WithSubjectFilter(prefix+"*"))
	if err != nil {
		return nil, fmt.Errorf("while reading subjects matching %q: %w", prefix+"*", err)
	}

	counts := make(map[string]uint64, len(info.State.Subjects))
	for subject, count := range info.State.Subjects {
		if cluster, ok := strings.CutPrefix(subject, prefix); ok {
			counts[cluster] = count
		}
	}

	return counts, nil
}

// An advisory can outlive its source message. Report the two streams
// independently rather than subtracting unrelated entries from live work.
func (cq *clusterQueue) recordMessages(ctx context.Context, known map[string]struct{}, tasks map[string]uint64) {
	entries, err := subjectsPerCluster(ctx, cq.dlq, cq.advisoryPrefix())
	if err != nil {
		log.FromContext(ctx).Error(err, "Failed to count dead-letter entries", "stream", cq.dlqName)
		return
	}
	for cluster := range tasks {
		known[cluster] = struct{}{}
	}
	for consumer := range entries {
		if cluster, ok := strings.CutPrefix(consumer, cq.consumerPrefix+"-"); ok {
			known[cluster] = struct{}{}
		}
	}

	// Keep reporting zero after the last message leaves a cluster's queue.
	for cluster := range known {
		record := func(stream string, count uint64) {
			opentelemetry.ServerQueue.ClusterMessages.Record(ctx, int64(count), //nolint:gosec
				metric.WithAttributes(opentelemetry.AttributeKeyClusterName.Of(cluster),
					opentelemetry.AttributeKeyStream.Of(stream)))
		}
		record(cq.streamName, tasks[cluster])
		record(cq.dlqName, entries[cq.consumerName(cluster)])
	}
}
