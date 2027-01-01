---
sidebar_position: 7
---

# The Klio Plugin

The Klio plugin for CloudNativePG allows you to leverage the backup and WAL
streaming capabilities of Klio for your PostgreSQL clusters managed by
CloudNativePG. It adds a `klio-plugin` container to each PostgreSQL instance
pod, handling both backup creation/management and WAL streaming to the Klio
server in real-time.

The same container serves the restore hooks while a cluster bootstraps from
a Klio backup, so a backup requested during recovery is served as well.

The plugin integrates with CloudNativePG through the CNPG-I (CloudNativePG
Interface) specification.

## Prerequisites

Before configuring a cluster to use the Klio plugin you need a running
Klio `Server`, a client TLS certificate and the CA bundle that signed
the server's TLS certificate. The [Quickstart](quickstart.mdx) creates
all three.

## Creating a PluginConfiguration resource

The `PluginConfiguration` custom resource defines how the Klio plugin connects
to and communicates with the Klio server. This resource contains connection
details, authentication credentials, and optional configuration for metrics,
profiling, and backup retention policies.

Use a DNS label of at most 50 characters for `metadata.name`, for example
`my-plugin`. Dots are not allowed because the operator appends `-client-certs`
and `-server-certs` to this name to form the Pod's TLS volume names.
This restriction does not apply to
[`spec.clusterName`](#cluster-name-override), which can contain dots.

A minimal `PluginConfiguration` requires only `serverAddress`,
`tls.clientIdentity`, `tls.serverCa` and `clusterName` — see
[Configure the PostgreSQL
cluster](quickstart.mdx#configure-the-postgresql-cluster)
for an example. The sections below document each field and the
optional settings.

### Client identity

The client identity is the TLS identity the PostgreSQL instances
present to the Klio server: the client certificate and its matching
private key. Both files come from a single volume — referenced by
`certPath` and `keyPath`. A cert-manager `Certificate` secret
exposes them as `tls.crt` and `tls.key`:

```yaml
tls:
  clientIdentity:
    volume:
      secret:
        secretName: cluster-example-klio-user
    certPath: tls.crt
    keyPath: tls.key
```

The identity can also come from a CSI volume that mints it per
mount.

See
[Creating a client-side
certificate](klio_server.md#creating-a-client-side-certificate)
for what the server requires of this certificate.

### Server Address

The `serverAddress` field specifies where the Klio server can be reached. This
can be:

- A Kubernetes service name: `klio-server.default` (within the same namespace)
- A fully qualified domain name: `klio-server.default.svc.cluster.local`
- An external address: `klio.example.com`

Connections are made to the Klio server's default listening ports. See
[Network Ports](klio_server.md#network-ports) for the full list.

### TLS configuration

The `tls.serverCa` field references the CA bundle used to verify the Klio
server for both base backups (Kopia) and WAL streaming (gRPC). It is a
file reference, so the bundle can come from a `Secret` (e.g. the
`ca.crt` key of a cert-manager TLS secret), a `ConfigMap` (e.g. a
trust-manager `Bundle`), or a CSI volume.

## Configuring a Cluster to use the Klio plugin

Once you have created a `PluginConfiguration`, reference it from the
`plugins` section of your CloudNativePG `Cluster` resource. See
[Configure the PostgreSQL
cluster](quickstart.mdx#configure-the-postgresql-cluster)
for a complete `Cluster` manifest.

To be able to stream WAL files, ensure that your PostgreSQL configuration
allows local replication connections. You can do this by adding an entry to the
`pg_hba` section:

```yaml
spec:
  postgresql:
    pg_hba:
      - local replication all peer map=local
```

### Plugin parameters

The `plugins` section in the `Cluster` specification accepts:

- **name**: Must be set to `klio.cnpg.io` to identify the Klio plugin
- **enabled**: Optional, defaults to `true`. Set to `false` to
  [disable the plugin](#disabling-the-plugin).
- **parameters.pluginConfigurationRef**: The name of your
  `PluginConfiguration` resource

:::note
Even though the Klio plugin is used to archive WAL files on the Klio server,
it does not use the `archiveCommand` parameter in the PostgreSQL configuration,
as the WALs are streamed directly to the Klio server. Thus, you must not set
`isWALArchiver: true` in the plugin configuration.
:::

:::warning
The `PluginConfiguration` resource referenced in the `Cluster` should exist
before creating or updating the cluster. If it doesn't exist, the Klio plugin
uses the PreReconcile hook to gate reconciliation, causing the cluster to wait
at the start of the reconciliation loop (before any object creation or status
changes) until the `PluginConfiguration` is created. This avoids unrecoverable
error states, but the cluster will not progress until the dependency is
satisfied. Ensure the `PluginConfiguration` is created with the correct name.
:::

## Applying configuration changes

Most changes to the `PluginConfiguration` resource are applied
automatically. When you update a `PluginConfiguration`, the Klio
operator detects the change and updates the Secret holding the
generated client configuration, named after the `PluginConfiguration`.
The Klio sidecar containers monitor their
configuration file for changes and **restart automatically** to apply
the new configuration. This restart is intentional and expected.

**What to expect during configuration updates:**

- The `klio-plugin` sidecar container will restart to pick up the new
  configuration
- Container restart counts will increment - this is normal behavior and
  indicates the configuration was successfully applied
- Restarts are graceful and brief (typically 5-10 seconds)
- No data loss occurs - PostgreSQL continues running and WAL streaming
  resumes automatically after restart
- You can verify the configuration was applied by checking the
  `ConfigurationApplied` condition in the PluginConfiguration status

This automatic propagation applies to all configuration fields
stored in the config file, including:

- Server address
- Tier 1 and Tier 2 settings (backup, recovery, retention)
- Cluster name override
- WAL prefetch configuration

:::note
Changes to container customizations (such as `image`,
`resources`, or `securityContext`) and the `pprof` setting are
not applied automatically. These fields affect the pod spec,
which is managed by CloudNativePG. To apply these changes, use
`kubectl cnpg restart` to roll the cluster pods.
:::

## Disabling the plugin

To disable the Klio plugin for a CloudNativePG Cluster, set `enabled: false`
in the plugin reference inside the `Cluster` resource:

```yaml
spec:
  plugins:
    - name: klio.cnpg.io
      enabled: false
      parameters:
        pluginConfigurationRef: klio-plugin-config
```

After applying this change, a Pods rollout will be triggered by
CloudNativePG to remove the Klio sidecar containers.

:::warning Replication slot cleanup
When the Klio plugin is active, the `klio-plugin` sidecar creates
a physical replication slot named `klio` on the PostgreSQL
primary. Disabling the plugin does **not** automatically remove
this replication slot. An orphaned replication slot will cause
PostgreSQL to retain WAL files indefinitely, eventually leading
to disk exhaustion.

After disabling the plugin, connect to the primary instance and
drop the replication slot manually:

```sql
SELECT pg_drop_replication_slot('klio');
```

You can verify the slot exists beforehand with:

```sql
SELECT slot_name, active
FROM pg_replication_slots
WHERE slot_type = 'physical';
```

:::

## Advanced configuration options

The `PluginConfiguration` resource supports several advanced options to
customize the plugin's behavior.

### Retention policies

Define how many backups to keep by configuring retention policies for Tier 1
and Tier 2 storage. Retention policies can be configured independently for
each tier:

```yaml
apiVersion: klio.cnpg.io/v1alpha1
kind: PluginConfiguration
metadata:
  name: klio-plugin-config
spec:
  serverAddress: klio-server.default
  tls:
    clientIdentity:
      volume:
        secret:
          secretName: cluster-example-klio-user
      certPath: tls.crt
      keyPath: tls.key
    serverCa:
      volume:
        secret:
          secretName: klio-server-ca
          items:
          - key: ca.crt
            path: ca.crt
      path: ca.crt
  clusterName: cluster-example
  tier1:
    retention:
      latest: 5
  tier2:
    enableBackup: true
    enableRecovery: true
    retention:
      latest: 10
```

Each tier sets one of two retention options, `latest` or
`recoveryWindowDays`.
Setting both on the same tier is rejected.

`latest` keeps the N most recent backups on that tier and deletes the rest.
`latest: 0` disables retention on that tier, the same as not setting
`retention` at all: no backup is ever automatically deleted on that tier.

`recoveryWindowDays` keeps the backups needed to recover to any point in time
within the last N days: every backup completed within the window, plus the
newest backup completed before it. Older backups are deleted. N must be at
least 1. This is the behavior of the `retentionPolicy` of the
[Barman Cloud Plugin](https://cloudnative-pg.io/plugin-barman-cloud/docs/retention/),
with the window written as a number of days: `30d` becomes `30`, `2w`
becomes `14`, and `3m` becomes `93` (Barman counts a month as 31 days).

```yaml
spec:
  tier1:
    retention:
      recoveryWindowDays: 7
  tier2:
    enableBackup: true
    retention:
      recoveryWindowDays: 93
```

Retention is evaluated periodically by the Klio server, not only right after
a backup completes, so out-of-retention backups are removed even if no new
backup is taken for a while.

When `tier2.retention` is set, Tier 1 retention never deletes a backup
that has not yet been copied to Tier 2, unless Tier 2 retention would not
keep it: see
[Protecting backups pending migration to Tier
2](./concepts/architectures.md#protecting-backups-pending-migration-to-tier-2).

A backup that is missing part of its data on a tier, for example after an
interrupted deletion, is not listed and cannot be restored from that tier.
Retention does not count it among the N backups it keeps, and never deletes
it: see [Incomplete Backups](backup_and_restore.md#incomplete-backups).

The Klio server automatically deletes WAL files that are no longer needed
for recovery by any retained backup on that tier.

To check the retention policy the Klio server applies to a cluster, run
`klio retention get` in the `klio-plugin` sidecar of one of its instances:

```sh
kubectl exec cluster-example-1 -c klio-plugin -- \
  klio retention get --config /var/lib/postgresql/klio/klio-archive
```

```json
{"retention_policy":{"tier1_policy":{"recovery_window_days":7},"tier2_policy":{"recovery_window_days":93}}}
```

The primary sends the retention policy to the Klio server when its
`klio-plugin` sidecar starts, and again every 30 minutes. The sidecar restarts
when the `PluginConfiguration` changes, so a policy change takes effect within
a few minutes, without waiting for a backup. The sidecar then logs the policy
as `Effective retention policy`:

```json
{"level":"info","ts":"2026-12-02T10:44:47.460712196Z","msg":"Effective retention policy","logging_pod":"cluster-example-1","effectivePolicy":"{\"retention_policy\":{\"tier1_policy\":{\"recovery_window_days\":7},\"tier2_policy\":{\"recovery_window_days\":93}}}\n"}
```

### Compression policies

By default, Kopia stores base backup data uncompressed. You can enable
compression for a cluster's base backups by configuring a compression policy
per tier. The policy overrides the repository-wide default configured on the
[Klio server](./klio_server.md#compression):

```yaml
apiVersion: klio.cnpg.io/v1alpha1
kind: PluginConfiguration
metadata:
  name: klio-plugin-config
spec:
  serverAddress: klio-server.default
  tls:
    clientIdentity:
      volume:
        secret:
          secretName: cluster-example-klio-user
      certPath: tls.crt
      keyPath: tls.key
    serverCa:
      volume:
        secret:
          secretName: klio-server-ca
          items:
          - key: ca.crt
            path: ca.crt
      path: ca.crt
  clusterName: cluster-example
  tier1:
    compression:
      algorithm: zstd
  tier2:
    enableBackup: true
    compression:
      algorithm: zstd-better-compression
```

The `algorithm` field accepts one of the following values:

- `none`: explicitly disable compression. This is what a repository with no
  compression policy configured does, and it is also how you turn compression
  back off once a policy has been applied.
- `zstd`, `zstd-fastest`, `zstd-better-compression`: the Zstandard family,
  offering a good balance of ratio and speed.
- `s2-default`, `s2-better`, `s2-parallel-4`, `s2-parallel-8`: the S2
  family, optimized for throughput.
- `gzip`, `gzip-best-compression`, `gzip-best-speed`.
- `pgzip`, `pgzip-best-compression`, `pgzip-best-speed`.
- `deflate-default`, `deflate-best-compression`, `deflate-best-speed`.

You can optionally bound which files are compressed by size, in bytes:

- `minSize`: files smaller than this are stored uncompressed. Useful to skip
  the per-file overhead of compressing very small files.
- `maxSize`: files larger than this are stored uncompressed.

Both default to `0`, which means no limit. For example, to compress only files
of at least 4 KiB:

```yaml
  tier1:
    compression:
      algorithm: zstd
      minSize: 4096
```

Compression only affects backups taken after the policy is applied; existing
backups are not recompressed. WAL files are always compressed independently
and are not affected by this setting.

No manual step is needed for a policy change to take effect: the next backup
picks it up automatically. Because Kopia deduplicates content by hash, a new
algorithm applies only to data that is new or changed in later backups; blocks
already stored uncompressed are reused as they are, so repository savings
appear gradually as data churns rather than all at once.

### Operation Mode

The `mode` field controls whether the plugin can perform both backup and
restore operations (`standard`) or only restore operations (`read-only`).

:::note
The `mode` field is immutable. Once a PluginConfiguration is created,
its mode cannot be changed. To operate in a different mode, you would
need another PluginConfiguration with a different mode.
:::

```yaml
spec:
  mode: standard  # or read-only
```

#### Standard Mode (default)

In standard mode, the plugin can:

- Create backups to Tier 1 (and optionally Tier 2)
- Stream WAL files to the server
- Restore from both Tier 1 and Tier 2

This is the default mode and suitable for most deployments.

#### Read-Only Mode

Use read-only mode when connecting to a read-only Klio server for recovery
operations only. This is useful for disaster recovery scenarios where you want
to restore from a read-only server in a secondary region or datacenter.

```yaml
apiVersion: klio.cnpg.io/v1alpha1
kind: PluginConfiguration
metadata:
  name: dr-restore-config
spec:
  serverAddress: dr-server.default
  tls:
    clientIdentity:
      volume:
        secret:
          secretName: dr-client-credentials
      certPath: tls.crt
      keyPath: tls.key
    serverCa:
      volume:
        secret:
          secretName: dr-server-ca
          items:
          - key: ca.crt
            path: ca.crt
      path: ca.crt
  mode: read-only
  # Must match the name of the original cluster whose backups you are
  # restoring from, not the name of the new cluster being created.
  clusterName: cluster-example

  tier2:
    enableRecovery: true
```

**Restrictions in read-only mode:**

- Tier 2 must be configured with `enableRecovery: true`
- Tier 2 `enableBackup` must be `false` or omitted
- Tier 1 configuration is not allowed
- `tier2.compression` is not allowed
- No backup or WAL streaming operations are performed

See the [Read-Only Server Mode](klio_server.md#read-only-mode) documentation
for details on setting up a read-only Klio server.

### Cluster name override

The `clusterName` field is required and tells Klio which PostgreSQL cluster's
backups and WAL archive to use. In most cases, set it to the name of the
CloudNativePG `Cluster` resource itself:

```yaml
spec:
  clusterName: cluster-example
```

Override it to a different value when the plugin needs to reference a
*different* cluster's data, for example when restoring into a new cluster
from an existing cluster's backups, or when configuring replica clusters:

```yaml
spec:
  clusterName: my-custom-cluster-name
```

:::warning Uniqueness across namespaces
`clusterName` is the sole identity key for a cluster's WAL/backup stream
on the Klio server it is registered with. It must be unique among all
clusters backed by the same Klio server, regardless of the Kubernetes
namespace they live in. Two clusters in different namespaces that share
a `clusterName` on the same server are not a supported configuration:
the second cluster to connect will have its WAL streaming rejected by
the server with an error such as:

```
Error: during server-side replication point validation: rpc error: code = InvalidArgument desc = invalid system ID, expected "<the other cluster's system ID>"
```

This is expected, safe behavior: the server detects the mismatched
system ID and refuses to mix data from the two clusters. If you hit
this error, check whether another cluster on the same server is
already using the same `clusterName`.

If clusters in different namespaces share a name, you can prefix it with the
namespace, as in `my-namespace.my-cluster`.

Deleting a cluster and later reusing its `clusterName` on the same
server hits the same error, since the original cluster backups and
WALs will still exist on the Klio server.
:::

Whichever value you use, it must match the host part of the Common Name
of the client certificate; a mismatch is rejected. See
[Creating a client-side
certificate](klio_server.md#creating-a-client-side-certificate).

### Tier 2 configuration

Tier 2 provides secondary storage (typically object storage like S3) for
long-term backup retention and disaster recovery. Configure Tier 2 using the
`tier2` section:

```yaml
spec:
  tier2:
    enableBackup: true
    enableRecovery: true
    retention:
      latest: 10
```

#### Options

At least one of `enableBackup` or `enableRecovery` must be `true`.

- **`enableBackup`**: When set to `true`, backups and WAL files are
  automatically synchronized to Tier 2 storage after being stored in Tier 1.
  This ensures your backups are available in long-term storage.

- **`enableRecovery`**: When set to `true`, Klio will look for backups and
  WAL files in both Tier 1 and Tier 2 during restore operations, preferring
  Tier 1.

- **`retention`**: Configure a separate retention policy for Tier 2.
  Typically, you would retain backups longer on Tier 2 than on Tier 1 (a
  larger `latest` or a longer `recoveryWindowDays`), since object storage is
  more cost-effective for long-term storage.

See the [Architecture documentation](./concepts/architectures.md#tier-2-secondary-storage-object-storage)
for more details on Tier 2 storage.

### WAL Prefetch Configuration

During recovery operations, Klio can download upcoming WAL files in the
background, ahead of PostgreSQL's requests, to speed up recovery. Configure
this behavior using the `walPrefetch` section:

```yaml
spec:
  walPrefetch:
    count: 8
    maxConcurrentDownloads: 16
```

#### Options

- **`count`**: How many WAL files ahead of the current one to prefetch in
  the background. Set to `0` to disable prefetching. Default is `2`.

- **`maxConcurrentDownloads`**: The maximum number of WAL downloads —
  prefetch and on-demand combined — that can run concurrently. Higher values
  can improve recovery speed on high-bandwidth connections but use more
  resources. Default is `4`.

### Observability

See the [OpenTelemetry observability](./opentelemetry.md) section for more
details on how to monitor the Klio plugin using OpenTelemetry.

### Performance profiling

Enable the pprof HTTP endpoint for performance profiling and troubleshooting:

```yaml
spec:
  pprof: true
```

When enabled, the pprof endpoint is exposed and can be used with Go's profiling
tools to analyze CPU usage, memory allocation, goroutines, and other runtime
metrics.

:::warning
Only enable pprof in development or testing environments, or when actively
troubleshooting performance issues. It should not be enabled in production
unless necessary.
:::

## Container customization

The `PluginConfiguration` resource allows you to customize the Klio sidecar
container by providing a base container specification that is used as the
foundation for the sidecar. This feature enables you to add custom environment
variables, volume mounts, resource limits, and other container settings without
modifying the PostgreSQL container environment.

### Example

The following `PluginConfiguration` customizes the `klio-plugin` sidecar
with extra environment variables and resource limits:

```yaml
apiVersion: klio.cnpg.io/v1alpha1
kind: PluginConfiguration
metadata:
  name: klio-plugin-config
spec:
  serverAddress: klio-server.default
  tls:
    clientIdentity:
      volume:
        secret:
          secretName: cluster-example-klio-user
      certPath: tls.crt
      keyPath: tls.key
    serverCa:
      volume:
        secret:
          secretName: klio-server-ca
          items:
          - key: ca.crt
            path: ca.crt
      path: ca.crt
  clusterName: cluster-example
  containers:
    - name: klio-plugin
      env:
        - name: LOG_LEVEL
          value: "debug"
        - name: OTEL_EXPORTER_OTLP_ENDPOINT
          value: "http://otel-collector:4317"
      resources:
        limits:
          memory: "512Mi"
          cpu: "1"
        requests:
          memory: "256Mi"
          cpu: "500m"
```

### How container merging works

The containers you define serve as the base for the Klio sidecars, with the
following merge behavior:

1. **Your container is the base**: When you define a container
   (e.g., `klio-plugin`), your specification serves as the starting point
1. **Klio enforces required values**: Klio sets its essential configuration,
   overriding any value you set for these fields:
   - Container `name` (`klio-plugin`)
   - Container `args` (the command arguments needed for operation)
   - Container `startupProbe` handler (the timing fields you set, such as
     `failureThreshold`, are kept)
   - `CONTAINER_NAME` environment variable
1. **Your customizations are preserved**: All other fields you define remain
   intact
1. **Template defaults fill gaps**: For fields you don't specify, Klio applies
   sensible defaults (image, security context, standard volume mounts, etc.)

## Plugin configuration selection

When a CloudNativePG `Cluster` references multiple `PluginConfiguration`
resources — one for archiving and one or more for external clusters —
Klio selects which configuration to apply to the sidecar containers
using the following logic:

1. **Archive plugin takes precedence**: if the `Cluster` has a Klio
   plugin declared in `.spec.plugins` (the archive plugin), its
   `PluginConfiguration` is used for the sidecar containers on every
   pod.
1. **Recovery source during bootstrap**: if no archive plugin is
   configured, then while the cluster bootstraps from a Klio backup the
   `PluginConfiguration` of the recovery source is used.
1. **Fallback to replica source**: otherwise, if the cluster is a replica
   (`.spec.replica` is set), the designated primary pod uses the
   `PluginConfiguration` referenced by the external cluster defined as the
   replica source (`.spec.replica.source`). Non-primary pods do not receive a
   Klio sidecar in this case.

For example, consider a replica cluster that does not archive locally
but restores WALs from an external source managed by Klio:

```yaml
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata:
  name: cluster-dc-b
spec:
  instances: 3
  # No archive plugin in .spec.plugins

  replica:
    self: cluster-dc-b
    primary: cluster-dc-a
    source: cluster-dc-a

  externalClusters:
    - name: cluster-dc-a
      plugin:
        name: klio.cnpg.io
        parameters:
          pluginConfigurationRef: source-plugin-config
```

In this setup, only the designated primary of `cluster-dc-b` gets a
Klio sidecar, configured from the `source-plugin-config`
`PluginConfiguration`. The container customizations defined in that
`PluginConfiguration` (image, resources, environment variables, etc.)
are applied to the sidecar following the
[container merging rules](#how-container-merging-works).
