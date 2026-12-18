---
sidebar_position: 3
---

# Testing and deploying the OLM bundle

This guide explains how to build and test the Klio OLM (Operator
Lifecycle Manager) bundle, and how to install the operator through OLM on
a local Kind cluster to work with it. The tasks come from
[`ci-machinery`](https://github.com/cloudnative-pg/ci-machinery),
which `Taskfile.yml` includes twice, as `ci-machinery-infra` and
`ci-machinery-olm`.

## Prerequisites

- [Docker](https://docs.docker.com/get-docker/) with the `buildx` plugin
- [Task](https://taskfile.dev/installation/)
- [Dagger](https://docs.dagger.io/install/)

Kind, `kubectl`, `operator-sdk` and `opm` run inside the Dagger engine,
so they don't need to be installed.

## Running the tests

```bash
task olm:test
```

This command will, in order:

- Start a local container registry, `registry.cnpg:5000`
- Build and push the operator and operand images for the host platform
  (`olm:containerize`)
- Render the OLM manifests (`olm:kustomization`), then generate the
  bundle and build and push its image
- Validate the bundle with `operator-sdk bundle validate`, including
  the OperatorHub checks
- Create a Kind cluster with OLM installed, install the operator from a
  catalog holding only the bundle, wait for the CSV to succeed and
  uninstall it
- Run `operator-sdk scorecard` on the Kind cluster
- Run the OperatorHub fruit tests (see below)

Everything runs internally: the registry, the Docker builder, the
Dagger engine and the Kind cluster are created by the task itself, and
removed when it ends, whether it succeeds or fails, together with the
generated manifests, bundle and kubeconfig. Nothing is pushed to an
external registry.

The teardown removes the `ci-machinery` infrastructure, which other
projects using the `ci-machinery` defaults share.

### CloudNativePG dependency

The bundle requires the `postgresql.cnpg.io/v1` `Cluster` and `Backup`
APIs, declared as group/version/kind dependencies in
`operator/config/olm/metadata/dependencies.yaml`, so OLM also installs a
CloudNativePG package providing them from the OperatorHub catalog.

### Running locally

```bash
task olm:test SKIP_FRUIT_TESTS=true
```

The OperatorHub [operator test suite][opp] (kiwi, lemon and orange)
installs tools on the machine it runs on and changes its
configuration, so it is only meant to run on a disposable GitHub
Actions runner, and refuses to run anywhere else. Outside GitHub
Actions, set `SKIP_FRUIT_TESTS=true`, otherwise the task fails at that
last step.

### Options

- `SKIP_CONTAINERS_BUILD=true` skips building the operator and operand
  images. The local registry starts empty on every run, because the
  task removes it at the end, so set `OPERATOR_IMAGE` and
  `SIDECAR_IMAGE` to images already pushed to a registry the cluster
  can pull from.
- `OPERATOR_IMAGE` and `SIDECAR_IMAGE` set the operator and operand
  images the bundle references. They default to
  `registry.cnpg:5000/klio-operator-testing:<version>` and
  `registry.cnpg:5000/klio-testing:<version>`, where `<version>` is
  derived from `git describe`.
- `PLATFORMS` sets the platforms of the bundle and catalog images,
  `linux/<host architecture>` by default.

## Deploying through OLM for development

```bash
task olm:deploy-to-kind
```

This command will, in order:

- Start the local container registry, `registry.cnpg:5000`
- Build and push the operator and operand images, render the OLM
  manifests, then generate the bundle and build and push its image
- Create the Kind cluster `klio.olm-dev` with OLM installed, or reuse it
  if it exists
- Remove the operator a previous run installed, if any, and install the
  operator from a catalog holding only the bundle
- Write the kubeconfig of the cluster to `operator/olm-dev-kubeconfig`

It runs the same build and install steps as `olm:test`, but it doesn't
validate the bundle, and it doesn't run `operator-sdk scorecard` or the
fruit tests.
The operator, the cluster and the `ci-machinery` infrastructure keep
running, and the task prints the command to point `kubectl` at the
cluster:

```bash
export KUBECONFIG=operator/olm-dev-kubeconfig
kubectl get csv -n operators
```

To deploy a new build, run `task olm:deploy-to-kind` again. The cluster
is reused and the operator is replaced.

If a step fails, nothing is removed, so you can look at the cluster, for
example at why a CSV didn't reach the `Succeeded` phase. Run the task
again once fixed, or remove everything as described below.

To remove everything, run:

```bash
task olm:teardown
```

The deployment shares the `ci-machinery` infrastructure with `olm:test`.
Run `olm:teardown` before `olm:test`: the end of `olm:test` removes the
registry, the builder and the Dagger engine the deployment uses, then
fails to remove the Docker network the Kind cluster is still attached to.

### Options

- `SKIP_CONTAINERS_BUILD=true` skips building the operator and operand
  images. Set `OPERATOR_IMAGE` and `SIDECAR_IMAGE` to images already
  pushed to a registry the cluster can pull from.
- `OPERATOR_IMAGE` and `SIDECAR_IMAGE` set the operator and operand
  images, `registry.cnpg:5000/klio-operator-testing:<version>` and
  `registry.cnpg:5000/klio-testing:<version>` by default.
- `PLATFORMS` sets the platforms of the images,
  `linux/<host architecture>` by default.
- `OLM_DEV_CLUSTER_NAME` sets the name of the Kind cluster,
  `klio.olm-dev` by default. It must contain a `.`. Pass the same value
  to `olm:teardown`.
- `OLM_DEV_KUBECONFIG_PATH` sets the path of the kubeconfig, relative to
  `operator/`, `olm-dev-kubeconfig` by default. Pass the same value to
  `olm:teardown`. The default is ignored by Git: a path that doesn't end
  in `-kubeconfig` is not.

## CI

The `olm` job in `.github/workflows/ci.yml` runs `task olm:test`,
fruit tests included, whenever the core or the operator module
changes.

[opp]:
https://k8s-operatorhub.github.io/community-operators/operator-test-suite/
