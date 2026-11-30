---
sidebar_position: 6
---

# The Klio Server

The Klio server is a central component of the Klio backup solution. It is
defined as the `Server` custom resource in Kubernetes, which creates a
StatefulSet running the Klio server application.

The Klio server runs as a single `server` container. On startup, it first
initializes the Kopia repository, then starts serving both base backups
(using Kopia) and the incoming stream of PostgreSQL Write-Ahead Logs (WAL).

All of the server's persistent state lives on a single
PersistentVolumeClaim (PVC): see
[Storage Requirements](#storage-requirements) for the layout.

To set up a new Klio server, start from the [Quickstart](quickstart.mdx),
which walks through a complete minimal setup. This page is the reference
for the `Server` resource.

## Storage Tiers

### Tier 1: Persistent Volume Storage

Tier 1 uses a `PersistentVolume` in the same Kubernetes cluster for
immediate data access.
This is the primary landing zone for backups and WAL files,
providing the fastest recovery times. See
[Running Klio in Production](production.md) for the storage to use.

### Tier 2: Remote Object Storage

Tier 2 offloads data to object storage for long-term retention and disaster
recovery. When Tier 2 is enabled alongside Tier 1, the server uses a work
queue to manage the asynchronous transfer of data from local storage to object
storage.

Alternatively, you can deploy a **read-only server** with only Tier 2
configured. This is useful for disaster recovery sites that need to restore
from object storage without the overhead of local storage. See the
[Read-Only Mode](#read-only-mode) section for details.

Klio supports only Amazon S3 and S3-compatible storage providers.
See the [Object Store](#object-store) section for configuration details.

### The Work Queue

When Tier 1 is configured, the Klio server uses a work queue.
The work queue is backed by NATS JetStream with file storage in the
`/klio/queue` directory, on the same PVC as everything else.
The queue serves three purposes:

- **Backup verification**: Verifies each Tier 1 base backup after it
  completes
- **Tier 2 replication**: When Tier 2 is enabled, manages asynchronous
  transfer to object storage
- **WAL retention**: When Tier 2 is enabled, tells the retention sweep
  which WAL files are still waiting for relay to Tier 2, so it keeps
  them on Tier 1

Tasks that exhaust their attempts are moved to a dead-letter queue; see
[Managing the Work Queue](managing_queue.md) for how to monitor and handle
them.

## Network Ports

Clients connect to the Klio server on the ports below. The operator
manages the server Service and the generated client configuration of
every `PluginConfiguration` together with them, so they never get out
of sync:

| Port    | Name         | Transport                | Purpose              |
|---------|--------------|--------------------------|----------------------|
| `11515` | `base`       | HTTPS (Kopia repository server) | Tier 1 base backups |
| `12000` | `wal`        | gRPC over TLS            | Tier 1 WAL streaming |
| `11516` | `tier2-base` | HTTPS (Kopia repository server) | Tier 2 base backups |
| `12001` | `tier2-wal`  | gRPC over TLS            | Tier 2 WAL streaming |

The two `tier2-*` ports exist only when Tier 2 is configured.

The port numbers are fixed defaults set by the operator through the
server pod's environment, not fields of the `Server` resource. You only
need to reference them when writing a NetworkPolicy or firewall rule,
or a manually written client configuration — see
[the WAL player](walplayer.md) for an example.

## Storage Requirements

The Klio Server uses a single PersistentVolumeClaim (PVC), mounted at
`/klio`, for all of its persistent state. There is one size and one
`storageClassName` for the whole volume, set via
`spec.storage.pvcTemplate` on the `Server` resource; backups, caches, and
the queue share that single size. For guidance on resizing this PVC and
recovering from a full disk, see [Managing Storage](managing_storage.md).

On startup, the server creates the subdirectories it needs under
`/klio`:

- **`data`** — base backups and the WAL archive for Tier 1 storage
- **`queue`** — the NATS JetStream work queue (Tier 1 only)
- **`cache_tier1`** — the Kopia cache for Tier 1
- **`cache_tier2`** — the Kopia cache for Tier 2

A read-only (Tier 2-only) server still gets the PVC and the `/klio`
mount; it only ever creates `cache_tier2`, since it has no Tier 1 data
or queue to manage.

The sections below cover what drives the size of each subdirectory, so
you can size the single PVC to hold all of them.

### Base Backups and WAL Archive (`data`)

The `data` subdirectory holds the base backups (`data/base`) and the WAL
archive (`data/wal`) of all the clusters that are backed up by this Klio
server. The following
factors should be considered when sizing for it:

1. WAL file production rate
1. Base backup size
1. Retention policies

### Kopia Caches (`cache_tier1`, `cache_tier2`)

The Tier 1 and Tier 2 caches are used by Kopia for its
[caching operations](https://kopia.io/docs/advanced/caching/).
They are used to speed up snapshot operations.

:::warning
Klio uses Kopia's default cache size when creating a repository: 5GB for
content and 5GB for metadata.
The cache sizes are not hard limits, as the cache is swept periodically,
so users should have a space buffer to account for this additional space.
:::

### The Work Queue (`queue`) {#queue-sizing}

The `queue` subdirectory is created when Tier 1 is configured. It holds
[the work queue](#the-work-queue).

#### Queue Sizing Guidelines

The queue stores only task metadata (cluster name and WAL filename), not the
actual WAL content. This means the space it needs depends on the **number of
WAL segments** generated, not the size of your database.

**Sizing formula:**

```
Queue Size = WAL_segments_per_hour × max_backlog_hours × 300 bytes × 2
```

Where:

- **WAL_segments_per_hour**: How many WAL segments your database generates per
  hour. Estimate it by sampling `pg_current_wal_lsn()` at two points in
  time, computing the difference with `pg_wal_lsn_diff()`, then dividing by
  `wal_segment_size`, scaling the results to one hour.
- **max_backlog_hours**: Maximum duration the Tier 2 WAL replication backlog
  can grow before the queue fills up and tasks are lost. Backlog builds up
  when Tier 2 replication falls behind Tier 1 ingestion — for example,
  during Tier 2 outages or when object storage uploads are slower than
  local disk writes.
- **300 bytes**: Approximate storage per WAL task (message + JetStream
  overhead)
- **2**: Safety factor

**Recommended headroom:**

| Workload | WAL Rate | Recommended Headroom |
|----------|----------|------------------|
| Low write (OLTP) | ~60 segments/hour | **10 MiB** |
| Medium write | ~120 segments/hour | **25 MiB** |
| High write | ~360 segments/hour | **50 MiB** |
| Very high write | >500 segments/hour | **100 MiB** |

These recommendations assume a 24-hour backlog tolerance and include an
additional **~10x safety margin** beyond the formula result. This margin
accounts for:

- **Burst workloads**: WAL production can spike significantly above
  average rates
- **Multiple clusters**: A single Klio server may handle several CNPG clusters
- **Low cost of headroom**: Storage is cheap relative to the risk of queue
  overflow, which causes WAL loss

For shorter tolerance windows, you can reduce this headroom proportionally, but
keep the safety margin.

:::tip
Budget at least 50 MiB of headroom in the PVC for the queue as a
conservative default. Monitor queue usage with the
`klio admin queue status` command and adjust based on actual WAL production
rates in your environment.
:::

:::note
Large transactions that modify significant amounts of data will automatically
generate multiple WAL segments (PostgreSQL rotates WAL files at ~16 MB by
default). Account for this when estimating your WAL segment rate.
:::

## Repository Initialization

On its first start, the server creates the Kopia repository and the WAL
archive: in `data/base` and `data/wal` for Tier 1, and under the `base` and
`wals` paths of the bucket prefix for Tier 2. Each of them writes one file
last, and the server looks for it on every start to decide whether the
repository exists: `repository.config` for the WAL archive, and
`kopia.repository.f` for Kopia (`kopia.repository` on Tier 2).

### Interrupted Initialization

If the server stops while it is creating a repository, for example because
its Pod is deleted, the next start removes the partial files and creates the
repository again. These are the partial files:

- in the Kopia directory, `.shards` and files whose names start with
  `kopia.blobcfg` or `kopia.repository`
- in the WAL directory, `repository.config.tmp`

A [read-only server](#read-only-mode) never removes partial files from
Tier 2. It refuses to start with an error saying that the repository
initialization was interrupted. A server with Tier 1 enabled that uses the
same prefix removes them on its next start, and the read-only server starts
after that. Otherwise, delete the partial files with your object storage
tools, for example `aws s3 rm s3://<bucket>/<prefix>/base/kopia.blobcfg`,
then restart the server.

### Unknown Files in a Repository Directory

If a repository directory holds other files and no completed repository, the
server refuses to start and logs:

```text
directory is not empty but contains no initialized repository
```

The server does not delete those files. Move or remove them, from a temporary
Pod that mounts the same PVC for Tier 1 or with your object storage tools for
Tier 2, then restart the server. It removes any remaining partial files on
that start.

## Read-Only Mode

Klio servers can operate in read-only mode, allowing them to serve backups and
WAL files from Tier 2 object storage without accepting new backup writes. This
is useful for disaster recovery sites, cost-optimized restore-only deployments,
and multi-region architectures.

### When to Use Read-Only Mode

Use read-only mode when you need:

- **Disaster recovery sites**: Deploy in secondary regions to restore from
  shared S3 storage without duplicating backup writes
- **Geographic distribution**: Multiple read-only servers in different regions
  can all restore from a single S3 bucket populated by one primary server
- **Read-only access control**: Prevent accidental backup modifications at
  certain sites

### Configuration

A read-only server requires:

- `mode: read-only` field in the spec
- `tier2` configuration (S3 object storage)
- **No** `tier1` configuration

:::note
The `mode` field is immutable. Once a Server is created, its mode
cannot be changed. To operate in a different mode, you would need
another Klio server with a different mode.
:::

<!-- x-release-please-start-version -->
```yaml
apiVersion: klio.cnpg.io/v1alpha1
kind: Server
metadata:
  name: dr-server
  namespace: default
spec:
  # Set mode to read-only
  mode: read-only

  # Container image for the Klio server
  image: ghcr.io/cloudnative-pg/klio:v0.0.21
  imagePullPolicy: IfNotPresent

  # TLS identity presented to clients. Both files come from a
  # single volume so the pair always belongs together — never
  # split across volumes.
  tls:
    serverIdentity:
      volume:
        secret:
          secretName: dr-server-tls
      certPath: tls.crt
      keyPath: tls.key
    # CA bundle used to verify client certificates. Only the
    # referenced key is mounted, never the whole secret.
    clientCa:
      volume:
        secret:
          secretName: klio-client-ca
          items:
            - key: ca.crt
              path: ca.crt
      path: ca.crt

  # The single PVC, mounted at /klio. In read-only mode the
  # server only ever populates the cache_tier2 subdirectory, but the
  # PVC and mount are the same for every server regardless of mode.
  storage:
    pvcTemplate:
      storageClassName: standard
      accessModes:
        - ReadWriteOnce
      resources:
        requests:
          storage: 10Gi

  # Tier 2 configuration (required for read-only mode)
  tier2:
    # Age-encrypted encryption key file and Age identity file for
    # decryption, read from a single volume
    encryption:
      volume:
        projected:
          sources:
            - secret:
                name: dr-server-encryption-key
            - secret:
                name: dr-server-age-identity
      keyPath: encryption-key.age
      identityPath: identity.txt

    # S3 access configuration
    # See Object Store section for authentication options
    s3:
      bucketName: klio-backups
      region: us-east-1
      accessKeyId:
        name: s3-credentials
        key: ACCESS_KEY_ID
      secretAccessKey:
        name: s3-credentials
        key: SECRET_ACCESS_KEY
```
<!-- x-release-please-end -->

Apply the read-only server:

```bash
kubectl apply -f dr-server.yaml
```

### Using a Read-Only Server for Recovery

Once deployed, PostgreSQL clusters can use the read-only server as a restore
source through a PluginConfiguration. The server will fetch backups and WAL
files from Tier 2 object storage transparently.

See the Read-Only Server Mode section in the
[Architectures](concepts/architectures.md) documentation for detailed use
cases and architectural patterns.

### Restrictions

In read-only mode, the following operations are **not available**:

- Creating new backups
- Sending WAL files to the server
- Applying retention policies
- Any write operations

## Compression

By default, Kopia stores base backup data uncompressed. You can set a
repository-wide compression policy per tier on the `Server`. This becomes the
default for every cluster that backs up to this server; individual clusters can
override it through their
[PluginConfiguration](./plugin_configuration.md#compression-policies).

```yaml
apiVersion: klio.cnpg.io/v1alpha1
kind: Server
metadata:
  name: klio-server
spec:
  # ...
  tier1:
    # ...
    compression:
      algorithm: zstd
  tier2:
    # ...
    compression:
      algorithm: zstd-better-compression
```

The `algorithm`, `minSize` and `maxSize` fields accept the same values as
the per-cluster policy: see
[Compression policies](./plugin_configuration.md#compression-policies) for
the list of algorithms and for how a policy change affects existing
backups. The global policy is applied to the repository when the server
starts. `tier2.compression` cannot be set on a
[read-only server](#read-only-mode).

## Advanced Configuration

The `.spec.template` field allows you to customize the Klio server's pod
template. You can add additional containers, volumes, or modify existing
settings.

:::warning Advanced Users Only
The `.spec.template` field is primarily designed for advanced configurations.
While powerful, improper modifications can affect server functionality.
Always test changes in a non-production environment first.
:::

:::note
The `containers` field within `.spec.template.spec` is mandatory but will be
merged with the default Klio `server` container. If you do not need to add
containers or modify the default one, you must still include an empty list.
:::

### Node Affinity and Tolerations

To dedicate specific nodes for Klio workloads (e.g., for performance isolation
or to separate backup workloads from application workloads), you can use the
`template` field to define affinity and toleration rules.

```yaml
spec:
  template:
    spec:
      # Mandatory field; merged with default containers
      containers: []
      tolerations:
        # Allow scheduling on nodes tainted for Klio
        - key: node-role.kubernetes.io/klio
          operator: Exists
          effect: NoSchedule
      affinity:
        # Require nodes labeled for Klio
        nodeAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            nodeSelectorTerms:
              - matchExpressions:
                  - key: node-role.kubernetes.io/klio
                    operator: Exists
```

See [Reserving Nodes for Klio
Workloads](concepts/architectures.md#reserving-nodes-for-klio-workloads)
for details on node tainting.

### Monitoring

Refer to the [OpenTelemetry](./opentelemetry.md#klio-server)
documentation for setting up monitoring and telemetry for the Klio server.

## Object Store

Klio uses object storage for Tier 2, providing durable, cost-effective
long-term backup storage. Klio supports Amazon S3 and S3-compatible storage
providers.

### S3

Tier 2 is configured using the `tier2.s3` field in the Server spec. The
configuration is the same for both AWS S3 and S3-compatible providers.

#### Basic Configuration with Credentials

```yaml
tier2:
  s3:
    bucketName: klio-backups
    region: us-east-1
    accessKeyId:
      name: s3-credentials
      key: ACCESS_KEY_ID
    secretAccessKey:
      name: s3-credentials
      key: SECRET_ACCESS_KEY
```

#### Credentials from a File

Instead of `accessKeyId` and `secretAccessKey`, you can mount an
[AWS shared credentials
file](https://docs.aws.amazon.com/sdkref/latest/guide/file-format.html)
(INI format) from a volume:

```yaml
tier2:
  s3:
    bucketName: klio-backups
    region: us-east-1
    credentialsFile:
      volume:
        secret:
          secretName: s3-credentials-file
      path: credentials
    profile: default
```

The file is exposed to the server through `AWS_SHARED_CREDENTIALS_FILE`
(and `AWS_PROFILE` when `profile` is set). `credentialsFile` cannot be
combined with `accessKeyId`, `secretAccessKey` or `sessionToken`.

Unlike the static keys, a changed credentials file is used without
restarting the server: see [Rotating Credentials](#rotating-credentials).

#### S3-Compatible Storage with Custom Endpoint

For S3-compatible providers, add the `endpoint` field:

```yaml
tier2:
  s3:
    bucketName: klio-backups
    endpoint: https://<endpoint>:<port>
    region: us-east-1  # May be required depending on provider
    accessKeyId:
      name: s3-credentials
      key: ACCESS_KEY_ID
    secretAccessKey:
      name: s3-credentials
      key: SECRET_ACCESS_KEY
```

#### Custom CA Certificates

For providers using self-signed certificates or custom CAs, reference the
PEM-encoded CA bundle as a file. Like every other file reference, it can
come from a `secret`, `configMap`, `projected` or `csi` volume:

```yaml
tier2:
  s3:
    bucketName: klio-backups
    endpoint: https://<endpoint>:<port>
    customCaBundle:
      volume:
        secret:
          secretName: custom-ca-crt
      path: ca.crt
    accessKeyId:
      name: s3-credentials
      key: ACCESS_KEY_ID
    secretAccessKey:
      name: s3-credentials
      key: SECRET_ACCESS_KEY
```

A changed bundle takes effect only after a server restart: see
[Rotating Credentials](#rotating-credentials).

#### AWS IAM Roles (IRSA/Pod Identity)

For AWS EKS clusters, using
[IAM Roles for Service Accounts (IRSA)](https://docs.aws.amazon.com/eks/latest/userguide/iam-roles-for-service-accounts.html)
or [EKS Pod
Identity](https://docs.aws.amazon.com/eks/latest/userguide/pod-identities.html)
is the recommended approach. This provides better security through automatic
credential rotation, reduced secret sprawl, and fine-grained IAM policies.

To use IAM role-based authentication:

1. Create an IAM role with appropriate S3 permissions
1. Create a Kubernetes ServiceAccount with the IAM role annotation (for IRSA)
   or Pod Identity association (for Pod Identity)
1. Reference the ServiceAccount in the Server spec and omit credentials:

```yaml
spec:
  tier2:
    s3:
      bucketName: klio-backups
      region: us-east-1
      # No accessKeyId or secretAccessKey - use IAM role

  template:
    spec:
      serviceAccountName: klio-s3-access
      containers: []  # Mandatory but merged with defaults
```

The AWS SDK will automatically use the pod's IAM role credentials when
`accessKeyId` and `secretAccessKey` are omitted.

## Encryption

Klio implements encryption at rest for both base backups and WAL files to
ensure data security throughout the backup lifecycle.

### Base Backups Encryption

Base backups are encrypted by Kopia using the encryption key
decrypted from the Age-encrypted key file. Kopia handles
encryption transparently.

The encryption key is set during repository initialization and is required
for all subsequent backup and restore operations.

:::warning Critical
Store the encryption key securely. Loss of this key means permanent
loss of access to all backup data. There is no key recovery mechanism.
:::

### WAL Files Encryption

WAL files are encrypted using an enveloped master key with authenticated
encryption. The encryption process works as follows:

1. **Master Key Generation**: Klio derives a 32-byte master key from the
   encryption key using PBKDF2 and a random salt when it initializes the WAL
   repository
1. **Key Enveloping**: The master key is stored encrypted with AES-256-GCM.
   The wrapping key is derived from the encryption key using PBKDF2
1. **Per-File Encryption**: Each WAL file is compressed and then encrypted using
   the master key with authenticated encryption before being stored

WAL files are first compressed using Snappy S2 compression,
then encrypted to ensure both space efficiency and security.

The same encryption key used for base backups protects the WAL files,
ensuring a unified security model across all backup artifacts.

### Encryption Credential Rotation

The underlying encryption key (used by Kopia and the WAL keychain)
cannot be changed once set. However, you can rotate the Age identity,
which only changes how the encryption key is protected, not the key
itself. See [Rotating Age Credentials](#rotating-age-credentials) for
step-by-step instructions.

:::tip
Choose a strong encryption key from the start. Use a password
manager or key management system to generate and store a
cryptographically secure key (recommended: 32+ random characters).
:::

### Encryption in Transit

In addition to encryption at rest, Klio protects both base backups and WAL files
during transmission using TLS (Transport Layer Security).

All communication between a Klio client and the Klio server is secured
with TLS:

- **Base Backup Traffic**: Kopia client connections to the base backup server
  are encrypted using TLS, protecting backup data as it transfers to the Klio
  server
- **WAL Streaming**: PostgreSQL instances streaming WAL files to the Klio server
  use gRPC over TLS, ensuring WAL data is encrypted during transmission

The server TLS identity is configured via the `.spec.tls.serverIdentity`
field in the Server resource: a single volume holding both the
certificate and its matching private key, referenced by `certPath`
and `keyPath`. This provides end-to-end encryption, ensuring that backup
data is protected both at rest and in transit.

### Rotating Credentials

Most credentials are read again when Klio next needs them: after a
change, the next connection or request uses the current files.
Connections already established keep what they negotiated. The table
lists which credentials need a restart instead.

| Credential | Picked up | Restart needed |
|---|---|---|
| `tls.serverIdentity`, `tls.clientCa` | on the next TLS handshake | no |
| `tier1`/`tier2` Age files | not read again (key already in memory) | no |
| `credentialsFile` | on the next request (within a minute for the server's own client) | no |
| `accessKeyId`, `secretAccessKey`, `sessionToken` | at pod start only | yes |
| `customCaBundle` | at pod start only | yes |

Klio only sees a change once the volume shows it. Secret, ConfigMap and
projected volumes are refreshed by the kubelet. A Secrets Store CSI
volume changes only when the driver's secret rotation is enabled.

### Age Encryption

[Age](https://github.com/FiloSottile/age) is a modern file
encryption tool that Klio supports for protecting the encryption
key. Instead of storing the plaintext encryption key in a
Kubernetes Secret, you encrypt it with an Age public key and
provide the corresponding Age identity (private key) to Klio.

This enables:

- **Credential rotation** without touching the Kopia repository
  or WAL data.
- **Multiple recipients** for disaster recovery or team access.
- **Offline operations** — re-encryption can be done with the
  standard `age` CLI.

#### Referencing the key files

To generate the Age key pair and the encrypted encryption key, see
[Create the encryption key](quickstart.mdx#create-the-encryption-key).

Once the Secret exists, reference it in the Server spec:

```yaml
tier1:
  encryption:
    volume:
      secret:
        secretName: klio-age
    keyPath: encryption-key.age
    identityPath: identity.txt
```

The key and the identity are read from a single volume, referenced by
`keyPath` and `identityPath`. The same configuration applies to `tier2`;
both tiers can point at the same volume when they share the same key.

:::note
Only standard Age identities (X25519 keys) are supported.
Age plugins (e.g., `age-plugin-yubikey`) are not supported
directly, but you can encrypt the key file to both a
plugin-based recipient and a standard X25519 recipient.
:::

#### Using External Secret Managers

Every volume reference, including `tier1.encryption` and
`tier2.encryption`, accepts exactly one of four volume sources:
`secret`, `configMap`, `projected` or `csi`. A `csi` volume enables
integration with external secret management systems:

```yaml
tier1:
  encryption:
    volume:
      csi:
        driver: secrets-store.csi.k8s.io
        readOnly: true
        volumeAttributes:
          secretProviderClass: klio-secrets
    keyPath: encryption-key.age
    identityPath: identity.txt
```

The `secretProviderClass` above is a `SecretProviderClass` resource
of the Secrets Store CSI driver. Its `parameters` are specific to
the provider: see the
provider's documentation for the exact fields, and keep the object
names in sync with the `volumeAttributes` of each volume reference.
The driver mounts one file per secret, and Klio reads the file named
by `keyPath` and `identityPath` — no Kubernetes Secret is created.

#### Rotating Age Credentials

To rotate the Age identity without touching the encryption key
or the repository:

1. Generate a new Age key pair:

   ```bash
   age-keygen -o new-identity.txt
   ```

2. Re-encrypt the key file with the new public key:

   ```bash
   age -d -i identity.txt encryption-key.age | \
       age -r <new-public-key> -o encryption-key-new.age
   ```

3. Update the Kubernetes Secret holding both files:

   ```bash
   kubectl create secret generic klio-age \
       --from-file=encryption-key.age=encryption-key-new.age \
       --from-file=identity.txt=new-identity.txt \
       --dry-run=client -o yaml | kubectl apply -f -
   ```

4. Optionally, restart the Klio server pod to check the new files. The
   running server decrypts the key once at startup and does not read these
   files again, so it keeps working without a restart. A restart makes sure
   the new identity decrypts the new key file before you delete the old ones.

5. Securely delete the old identity and plaintext files.

## Authentication

Klio uses mTLS Authentication for securing access to both the base backup server
and the WAL streaming server. Authentication is handled by verifying the client
certificates against the CA certificate which has been created when configuring
the Klio server.

### Creating a client-side certificate

A client certificate is accepted by the Klio server when it satisfies
all of the following:

- It is signed by the CA referenced by `.spec.tls.clientCa` on the
  `Server`.
- It carries the `client auth` usage.
- Its Common Name has the form `userName@hostName`. The host part
  identifies the cluster whose backups and WAL archive the client may
  access, and must match the `clusterName` of the
  `PluginConfiguration` using it.

A mismatch between the host part of the Common Name and `clusterName` is
rejected: the Kopia client refuses to connect, and the WAL server answers
`PermissionDenied`. See
[Cluster name override](plugin_configuration.md#cluster-name-override).

For a worked example creating the CA, the CA-backed issuer and a client
certificate together, see
[Create the certificates](quickstart.mdx#create-the-certificates).
