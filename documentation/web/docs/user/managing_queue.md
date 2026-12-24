---
title: Managing the Work Queue
sidebar_position: 10
---

# Managing the Work Queue

This guide explains how to monitor the Klio server's work queue and how to
handle tasks that failed too many attempts. For what the queue is and where
it is stored, see [the Klio server reference](klio_server.md#the-work-queue);
this page is about operating it.

## How the Queue Works

Queued tasks survive a server restart. The queue runs two task streams,
one per job type:

- **WAL archiving** — for every WAL segment or partial file streamed by a
  cluster with Tier 2 backup enabled, the server enqueues one task that reads
  the segment from its Tier 1 archive and copies it to Tier 2.
- **Backup processing** — when a base backup completes, the server enqueues
  one task that verifies the cluster's Tier 1 backups server-side and, when
  the backup requested Tier 2 relay, migrates the cluster's backups to
  Tier 2 and verifies them there.

Each cluster can run one WAL task and one backup task at the same time.
WAL files are processed in the order received. Backup tasks for the same
cluster never overlap. A slow or failing task delays only later tasks of
the same type for that cluster.

### Capacity and retained consumers

Klio creates a durable consumer for each cluster with work on each task
stream. There is no server-wide concurrency limit, so total concurrent work
can grow with the number of clusters.

Durable consumers are not removed when their queues empty or a cluster is
removed. While the server is running, idle worker subscriptions also stay open
until shutdown. The consumer count and metric cardinality can therefore grow
as clusters use and leave the server. Deleted clusters remain in the
per-cluster Grafana queue panels at zero; see
[Grafana dashboards](grafana-dashboards.md). Consider cluster churn and peak
backlog when sizing the Klio server and its Tier 2 destination.

A task is retried automatically after a failure, with the delay growing
between attempts until they are exhausted:

| Task type | Attempts before dead-letter | Retry delays |
|-----------|-----------------------------|--------------|
| WAL archiving | 10 | 30 s, 1 min, 2 min, 5 min |
| Backup processing | 5 | 5 min, 10 min, 30 min, 1 h |

A running task signals progress to the queue, so a slow WAL archiving or
backup verification is not redelivered just because it takes long. When the
attempts are exhausted, the queue stops delivering the task and files a
dead-letter queue entry for it — see below.

A WAL archiving task whose file is no longer in the Tier 1 archive cannot
succeed, because the file cannot come back. The server uses up its attempts
at once, without waiting for the retry delays, so the task reaches the
dead-letter queue right away, and the file stays missing from Tier 2. The
exception is a `.partial` file whose completed segment is already in Tier 1:
the completed segment replaces it, so nothing is lost and the task ends
without an error.

## Monitoring the Queue

`klio admin queue status` reports how many backup and WAL tasks are pending
on the Klio server:

```bash
kubectl exec -it klio-server-klio-0 -- klio admin queue status
```

Use the [Grafana dashboard](grafana-dashboards.md) or the
[queue metrics](opentelemetry.md#queue-metrics-server) to identify the
affected cluster:

| Grafana panel | What to check |
|---|---|
| WAL tasks in the queue | If the backlog grows, check Tier 2 availability. |
| Backup tasks in the queue | A healthy relay can take hours. |
| WAL tasks in the dead-letter queue | Check for missing WAL files in Tier 2. |
| Backup tasks in the dead-letter queue | Check verification and relay logs. |

The `klio.server.queue.cluster.messages` gauge counts the messages of each
cluster in each stream. A dead-lettered task stays in its work stream until
it is retried or discarded, so the work stream count includes it; the
dashboard subtracts the dead-letter count to show only the pending tasks.
To alert on failures, watch that gauge for a value above zero on either
`klio-dlq-wal-stream` or `klio-dlq-backup-stream`. Confirm outstanding
failures with `list-failed`, which also clears stale entries.

## Failed Tasks and the Dead-Letter Queue

A queued task that exhausts its attempts (retry schedule above) is moved to
a dead-letter queue: the queue stops delivering it, and an operator must
retry or discard it, except for the one-time replay described in the
[upgrade notes](upgrade_notes.md#per-cluster-queue-processing). List failed
tasks with `klio admin queue wal list-failed` and
`klio admin queue backup list-failed`.

If the failure was transient — for example, the Tier 2 object store was
unreachable — re-enqueue the failed tasks with `klio admin queue wal retry`
and `klio admin queue backup retry`. Re-enqueued tasks are delivered like
new ones, with a fresh attempt budget, and when a retried task succeeds the
server removes its dead-letter entries on its own. A retried WAL task has its
earlier entries removed even when it fails again: if it then uses up its
attempts, it is dead-lettered with a single new entry.

A dead-letter entry whose original task no longer exists has nothing to
retry or discard. The server removes such entries on its own the next time
the dead-letter queue is listed, by any of the commands above or by its own
cleanup.

While a WAL task is queued, being retried or in the dead-letter queue, Tier 1
retention keeps that segment and every later one of the same cluster, so they
can still reach Tier 2. A WAL task left in the dead-letter queue therefore
stops the Tier 1 WAL cleanup of its cluster: its Tier 1 WAL archive grows
until you retry or discard the task.

If a task should never run again, remove it with
`klio admin queue wal discard` or `klio admin queue backup discard`.
Discarding is destructive and permanent: a discarded task is never re-run.

- A discarded backup task skips its post-backup processing. The base backup
  is safe in Tier 1, but it stays without server-side verification until the
  next successful backup of the same cluster (which verifies and relays all
  of the cluster's pending backups). Until then, the only copy of that
  backup is on the Klio server's Tier 1 storage.
- A discarded WAL task is never archived to Tier 2. The WAL segment stays in
  the local Tier 1 archive — until Tier 1 retention removes it — but it is
  missing from Tier 2, so a recovery served by a read-only (Tier 2-only)
  server cannot cross the gap: point-in-time recovery to a target after a
  discarded WAL is impossible from Tier 2 alone.
