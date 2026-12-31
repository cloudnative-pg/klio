---
sidebar_position: 2
---

# Running E2E tests

This guide explains how to run the end-to-end (E2E) tests for the
Klio project. The E2E tests validate the integration between Klio
components and CloudNativePG in a real Kubernetes environment.

## Prerequisites

Before running E2E tests, ensure you have the following tools installed:

- [Docker](https://docs.docker.com/get-docker/) - Container runtime
- [Kind](https://kind.sigs.k8s.io/docs/user/quick-start/) - Kubernetes in
  Docker
- [Task](https://taskfile.dev/installation/) - Task runner
- [Dagger](https://docs.dagger.io/install/) - Runs the build and test
  pipelines
- [Go](https://golang.org/doc/install) - Go programming language
- [kubectl](https://kubernetes.io/docs/tasks/tools/) - Kubernetes
  command-line tool

## Required Setup

:::info
Before running any E2E tests, you must first set up the CloudNativePG
environment.
:::

### 1. Clone CloudNativePG Repository

```bash
git clone https://github.com/cloudnative-pg/cloudnative-pg.git
cd cloudnative-pg
```

### 2. Create Kind Cluster with CloudNativePG

```bash
# Create, load, and deploy the CloudNativePG environment
hack/setup-cluster.sh create load deploy
cd ..
```

This script will:

- Create a Kind cluster with the correct configuration
- Load the CloudNativePG operator images
- Deploy the CloudNativePG operator to the cluster

### Choosing the CloudNativePG and PostgreSQL versions

By default the script builds the CloudNativePG operator from the checked
out branch (`main` after a fresh clone). To test against a published
operator instead, set `OPERATOR` to a release or a branch and skip
`load`, which only applies to a local build:

```bash
# A release
OPERATOR=1.28.1 hack/setup-cluster.sh create deploy
# The latest snapshot of a branch
OPERATOR=release-1.28 hack/setup-cluster.sh create deploy
```

The tests leave `imageName` unset on their CloudNativePG Clusters, so
PostgreSQL defaults to the image of the installed operator. To use a
different PostgreSQL image, set `POSTGRES_IMG` when running the tests, or
`postgresImage` in the [test configuration](#test-configuration):

```bash
POSTGRES_IMG=ghcr.io/cloudnative-pg/postgresql:17-minimal-trixie \
  task integration:e2e
```

The tests are built against the CloudNativePG API version in
`operator/go.mod` and need an operator with CNPG-I plugin support, so
old operator releases are not expected to work.

## Test Environment Setup

The E2E tests require a specific environment setup that includes:

1. **Kind cluster** with CloudNativePG operator installed (see
   [Required Setup](#required-setup))
1. **Klio operator** deployed to the cluster
1. **cert-manager** for TLS certificate management

### Automated Setup with Task

After completing the required setup above, you can use the Task
runner to deploy Klio and run tests:

```bash
# Set the Kind cluster name (must match the pattern used by CloudNativePG)
export KIND_CLUSTER_NAME=pg-operator-e2e-v1-33-1

# Run the complete E2E test suite
task integration:e2e
```

This command will:

- Deploy cert-manager to the existing Kind cluster
- Build and deploy the Klio operator
- Run all E2E tests

### Manual Setup

If you prefer to set up the environment manually or need more
control, after completing the required CloudNativePG setup above:

#### 1. Deploy Klio Operator

```bash
# Set the cluster name (check with: kind get clusters)
export KIND_CLUSTER_NAME=pg-operator-e2e-v1-33-1

# Deploy the operator to the Kind cluster
task integration:deploy-to-kind
```

#### 2. Run E2E Tests

```bash
# Run the tests
cd operator/test/e2e
go test -v ./...
```

## Test Structure

The E2E tests are located in `operator/test/e2e/` and include:

- **`main_test.go`** - Test setup, configuration, and feature
  registration
- **`common_test.go`** - Shared test utilities and helpers
- **`backup_test.go`** - Backup functionality tests:
   - `BackupFromPrimary`: backup from a single-instance cluster
   - `BackupFromStandby`: backup from a standby in a multi-instance
    cluster
- **`backup_from_replica_cluster_test.go`** - Immediate backup from a
  freshly-created replica cluster: verifies the backup completes even
  when the WAL streamer and `pg_backup_start` disagree on the starting
  WAL (`BackupFromReplicaCluster`)
- **`maintenance_test.go`** - Server-side maintenance on a tier1-only
  deployment: verifies the server's periodic retention sweep applies
  tier1 WAL retention even when tier2 is not configured
  (`Tier1ServerSideMaintenance`)
- **`recovery_test.go`** - Cluster recovery tests:
   - `RecoverClusterFromBackupID`: recovery using a specific backup ID
   - `RecoverClusterFromLatestBackup`: recovery from the latest backup
   - `RecoverClusterFromPitr`: point-in-time recovery (tier1)
   - `RecoverReplicaCluster`: replica cluster creation from backup
- **`tablespace_recovery_test.go`** - Recovery preserving PostgreSQL
  tablespaces (`RecoverClusterWithTablespaces`)
- **`tier2_s3_recovery_test.go`** - Recovery from tier2 S3 storage
  (RustFS): the S3 scenario, which recovers through a second read-only
  Server (`RecoverClusterFromTier2OnS3`)
- **`tier2_pitr_test.go`** - Point-in-time recovery from tier2 storage,
  run on the S3 scenario (`RecoverClusterFromTier2Pitr`)
- **`tier2_recovery_common_test.go`** - Tier2 recovery helpers and
  resources that do not depend on the storage backend, used by the tier2
  recovery tests of every backend, the tier2 PITR test and the
  compression test; also asserts that the read-only (tier2-only)
  recovery Server gets the unified `klio` PVC/mount, same as a tier1
  server
- **`tier2_gcs_recovery_test.go`** - Recovery from a tier2 stored on
  Google Cloud Storage: relays a base backup and its WAL files to a GCS
  emulator and recovers a cluster reading tier2 only. The `Server`
  resource cannot configure GCS yet, so the test enables it through the
  pod template (`RecoverClusterFromTier2OnGCS`)
- **`retention_test.go`** - Combined tier1/tier2 retention tests:
   - `LatestRetention`: with `latest: 1` on tier1 and `latest: 2` on tier2,
    verifies both tiers converge to their configured backup count and
    that each tier's oldest remaining WAL segment matches what its
    surviving backups require. It then lowers tier2 to `latest: 1` on the
    `PluginConfiguration` and verifies tier2 converges without a new backup
   - `RelayTighterTier2Retention`: with a tier2 `latest` tighter than
    tier1's (`latest: 2` on tier1, `latest: 1` on tier2), verifies that
    the relay does not copy back the backups that tier2 retention
    removed, that it still completes a backup that tier2 holds only in
    part, and that tier1 retention still deletes the backups that tier2
    no longer holds
   - `RecoveryWindowRetention`: with a `recoveryWindowDays` of 1 on tier1
    and 7 on tier2, verifies that the windows reach the Klio server.
    It then plants backups completed 10 and 5 days ago on both tiers, and
    verifies that tier1 deletes only the 10-day-old one while tier2 keeps
    both
- **`incomplete_backup_test.go`** - Backups missing one of their
  snapshots: verifies such a backup is not listed; that one damaged on
  both tiers is reported `UNRECOVERABLE` by
  `klio admin list-backups --incomplete`, survives the retention sweep,
  and can be deleted with `klio admin delete-backup`; that one damaged
  on tier2 only is reported `RECOVERABLE` and rebuilt by the next relay;
  and that tier1 WAL retention moves past the deleted backup
  (`IncompleteBackup`)
- **`compression_test.go`** - Kopia compression policies: verifies the
  repository-wide policy set on the Server applies globally and that the
  per-cluster policy set on the PluginConfiguration overrides it, on both
  tier1 and tier2, by inspecting `kopia policy show` for the `--global`
  and `user@host` targets; also takes two backups per tier under
  different algorithms and recovers the latest one from each tier,
  verifying data integrity (`Compression`)
- **`wal_retention_test.go`** - WAL retention queue-awareness: verifies
  server-side tier1 retention prunes old WALs only after they reach tier2,
  driven by the server's periodic retention sweep rather than a client
  command
  (`WALRetentionQueueAwareness`)
- **`server_reconfig_test.go`** - Adding tier2 to an existing tier1-only
  server: verifies the single unified `klio` PVC is retained (same UID,
  no new PVC created) since the StatefulSet's VolumeClaimTemplates are
  unaffected by tier1/tier2 changes (`ServerTierReconfiguration`)
- **`missing_pluginconfiguration_test.go`** - Cluster created before its
  PluginConfiguration: verifies the cluster does not become unrecoverable
  while the PluginConfiguration is missing, and becomes healthy once it is
  created (`MissingPluginConfiguration`)
- **`pluginconfiguration_update_test.go`** - PluginConfiguration updates
  and sidecar restart behavior (`PluginConfigurationUpdate`)
- **`pvc_resize_test.go`** - Resize of the single unified `klio` PVC
  backing `/klio` (`PVCResize`)
- **`otel_test.go`** - OpenTelemetry metrics, traces and logs export:
  deploys an OTEL Collector and verifies that backup lifecycle, WAL, queue
  and server backup metrics, traces and log records are correctly exported
  via OTLP. It also runs the
  `restore_command` in the primary to check that WAL restores are recorded
  in `klio.plugin.wal.restore_duration`. After the success-path
  assertions it deletes the Klio server and triggers a failing backup to
  verify the `failure_category=repository_error` attribute on
  `klio.plugin.backup.runs` (`OTELMetricsAndTraces`)
- **`operator_otel_test.go`** - Operator OpenTelemetry metrics:
  patches the operator deployment with OTEL env vars and verifies
  that controller-runtime metrics are bridged to an OTLP collector
  (`OperatorOTELMetrics`, serial)

Klio-specific feature types, reused by the tests above, live in
`operator/test/klio/features/`:

- **`simple.go`** - `NewSimpleFeature`
- **`incomplete_backup.go`** - `NewIncompleteBackupFeature`
- **`pvc_resize.go`** - `NewPVCResizeFeature`
- **`retention.go`** - `NewRetentionFeature`
- **`recovery_window_retention.go`** -
  `NewRecoveryWindowRetentionFeature`

## Test Configuration

The e2e tests are configured through a YAML file located at
`operator/test/e2e/e2e-config.yaml`. The file is not committed: copy
`e2e-config.yaml.example` to create it. Without a file, the built-in
defaults apply.

Available options:

```yaml
# Klio server container image used in e2e tests.
serverImage: "registry.dev:5000/klio-testing:dev"

# Directory where pod logs are streamed during the test run.
logDir: "e2e_cluster_logs"

# Kubernetes storage class used for all PVC templates in the tests.
# Empty by default: the cluster's default storage class is used.
storageClass: "csi-hostpath-sc"

# Namespace where the Klio operator runs. Defaults to cnpg-system (Helm/Kind);
# set to openshift-operators for the OLM-based OpenShift install.
operatorNamespace: "cnpg-system"

# Label selector for identifying the Klio operator deployment. Must match
# the labels applied in the operator deployment manifest.
operatorAppLabel: "app.kubernetes.io/name=klio"

# Name of the OLM Subscription managing the operator (in operatorNamespace).
# Set it on OpenShift so tests that change the operator environment patch the
# Subscription (which OLM propagates to the Deployment) rather than the
# Deployment, which OLM reverts. Leave empty for the Helm/Kind install.
operatorSubscription: ""

# PostgreSQL image used by every CNPG Cluster in the tests. Empty by
# default: the installed CloudNativePG operator's default image is used.
# The POSTGRES_IMG environment variable overrides this value.
postgresImage: ""
```

To use a custom configuration, either edit `e2e-config.yaml` directly
or point the `E2E_CONFIG_FILE` environment variable at an alternative
file:

```bash
E2E_CONFIG_FILE=/path/to/my-config.yaml go test -v ./...
```

Configuration is resolved in layers: built-in defaults, then the
config file, then the `POSTGRES_IMG` environment variable (for
`postgresImage` only). Pointing `E2E_CONFIG_FILE` at a personal file outside the
repository is the recommended way to keep local overrides (including
credentials) out of version control.

## Log Collection

During a test run, the test suite streams logs from all relevant pods in
the cluster using stern. Logs are written to a directory on the local
filesystem. The following components are covered:

- Klio operator
- CNPG operator
- PostgreSQL instances
- RustFS server and init-job pods
- Klio server pods

The log directory is controlled by the `logDir` key in the config file
(default: `e2e_cluster_logs/` relative to the test working directory).

When running via `task integration:e2e`, logs are exported to
`e2e_cluster_logs/` in the repository root after the test run
completes. In CI, that directory is uploaded as a workflow artifact
named `e2e_cluster_logs` and is available for download from the
GitHub Actions run page.

### Namespace object dumps on failure

When a feature fails, its teardown writes a JSON snapshot of the
objects in the test namespace under `<logDir>/<namespace>/`, one
`<Kind>.json` file per resource kind (for example `PodList.json` and
`ClusterList.json`), before the namespace is deleted. It covers the Klio
and CloudNativePG custom resources together with the core workload
objects (Pods, PVCs, Jobs, Events, ServiceAccounts, EndpointSlices,
StatefulSets and Deployments), giving a point-in-time view of the
cluster state at the moment of failure.

## Running on OpenShift

The project includes an OpenShift-based e2e pipeline that validates
Klio on a single-node OpenShift (SNO) cluster. The cluster is
provisioned with [CRC](https://github.com/crc-org/crc-github-action)
(CodeReady Containers) using the `openshift` preset, which already
ships OLM, the operator catalogs, and a default StorageClass. The
pipeline then installs cert-manager, community CNPG, and the Klio
operator via OLM subscriptions and runs the same Go e2e suite as the
Kind path.

### OpenShift prerequisites

CRC runs the cluster inside a KVM virtual machine, so the runner must
expose `/dev/kvm` (nested virtualization). In addition to Go and Task,
the pipeline requires:

- A pre-built Klio OLM catalog artifact
  (`operator/klio-operator-catalog-source.yaml`)
- A Red Hat pull secret (`REDHAT_PULL`) used to start the CRC cluster.
  This is the same secret, under the same name, that `cloudnative-pg`
  uses to install its own OpenShift test clusters.

:::note
The Red Hat pull secret is not available to forks, so the
`openshift-e2e` CI job is gated on the `OPENSHIFT_ENABLED` repository
variable and is skipped unless a repository opts in. To run it on a
fork, set the `OPENSHIFT_ENABLED` variable to `true` and add your own
`REDHAT_PULL` secret. Running the suite locally against your own CRC
cluster needs neither.
:::

### Running locally

Start a CRC `openshift` cluster yourself, then point the tasks at its
kubeconfig (CRC writes it to `~/.kube/config`):

```bash
export EXTERNAL_KUBECONFIG="$HOME/.kube/config"

# Generate the Klio OLM CatalogSource the deploy step requires.
task olm:catalog-source ENVIRONMENT=testing

task integration:e2e-openshift
```

This command will:

- Deploy cert-manager, CNPG, and Klio via OLM subscriptions
- Run the full e2e suite

> **Storage note:** CRC's default StorageClass is hostPath-backed and
> cannot expand volumes, so `task integration:e2e-openshift` deploys
> the upstream `csi-driver-host-path` (the same driver the Kind path
> uses) via its `integration:setup-crc-storage` dependency and points
> `storageClass` at `csi-hostpath-sc`, which has `allowVolumeExpansion`
> enabled for the `PVCResize` feature. This runs the same way in CI and
> locally; override `STORAGE_CLASS` to use another expandable class.

### CI

The OpenShift e2e job does not run on regular pull requests. It runs
on pushes to `main`, on the `release-please--branches--main` release
PR, and on demand via the CI workflow's `workflow_dispatch`
(`run-openshift` input). When it runs, the `core` and `operator` jobs
are forced to build so their images are published to GHCR before the
suite pulls them; the deploy step also consumes the `klio-olm`
CatalogSource artifact produced by the `olm` job. It is
defined in `.github/workflows/openshift-e2e.yml` and provisions the
cluster with the `crc-org/crc-github-action` action.

## Environment Variables

The following environment variables can be used to customize the
tasks execution:

- `KIND_CLUSTER_NAME` - Name of the Kind cluster to use (required
  for the Kind path)
- `E2E_CONFIG_FILE` - Path to a custom test configuration file
  (default: `operator/test/e2e/e2e-config.yaml`)
- `POSTGRES_IMG` - PostgreSQL image for the tests' CNPG Clusters
  (default: the installed CloudNativePG operator's default image)

## Writing New Tests

When adding new E2E tests:

1. Follow the existing patterns in `backup_test.go` or
   `recovery_test.go`
1. Use the machinery framework for test setup
   1. Add new feature types if needed. Everything in the `machinery`
       framework must be plugin-agnostic, and can be tested only through
       CloudNativePG APIs; Klio-specific feature types go in
       `operator/test/klio/features`.
1. Register new features in `main_test.go`
1. Ensure proper cleanup of test resources

## CI Integration

The E2E tests are automatically run in CI when:

- Changes are made to core components
- Changes are made to operator components

The CI environment automatically handles cluster setup and cleanup.
Runs use CloudNativePG `main` and its default PostgreSQL image. A manual
run (`workflow_dispatch`) of the CI workflow can override both with the
`cnpg-version` and `postgres-image` inputs, which accept the same values
as `OPERATOR` and `POSTGRES_IMG`.
After the run, cluster logs are uploaded as a workflow artifact named
`e2e_cluster_logs` and can be downloaded from the GitHub Actions run
page regardless of whether the tests passed or failed.
