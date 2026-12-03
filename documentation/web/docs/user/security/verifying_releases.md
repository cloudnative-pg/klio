---
sidebar_position: 3
description: >-
  How to check that the Klio images, Helm chart and binaries were built
  and published by the Klio project.
---

# Verifying Releases

The verification steps on this page cover these release artifacts:

| Artifact                   | Reference                                    | Tag                 |
| -------------------------- | -------------------------------------------- | ------------------- |
| Klio (server and sidecar)  | `ghcr.io/cloudnative-pg/klio`                | `v<VERSION>`        |
| Operator (distroless)      | `ghcr.io/cloudnative-pg/klio-operator`       | `v<VERSION>`        |
| Operator (UBI 9)           | `ghcr.io/cloudnative-pg/klio-operator`       | `v<VERSION>-ubi9`   |
| Helm chart                 | `ghcr.io/cloudnative-pg/klio-operator-chart` | `<VERSION>`         |
| `klio` binary and packages | [GitHub releases](https://github.com/cloudnative-pg/klio/releases) | `v<VERSION>` |

The images are multi-architecture indexes for `linux/amd64` and
`linux/arm64`. The binaries come as `.tar.gz` archives and as `.deb` and
`.rpm` packages for the same two architectures.

The release workflow adds the following to each artifact:

| Artifact     | cosign signature | SLSA build provenance | BuildKit SBOM and provenance |
| ------------ | ---------------- | --------------------- | ---------------------------- |
| Images       | yes              | yes                   | yes                          |
| Helm chart   | yes              | yes                   | no                           |
| Binaries     | no               | yes                   | no                           |

## Prerequisites

- [cosign](https://github.com/sigstore/cosign) v3 or later, to verify the
  signatures
- the [GitHub CLI](https://cli.github.com/) (`gh`), logged in with
  `gh auth login`, to verify the SLSA build provenance
- [Docker Buildx](https://docs.docker.com/build/install-buildx/), included
  in Docker Desktop and recent Docker versions, to resolve digests and read
  the BuildKit attestations
- [jq](https://jqlang.org/), to filter the JSON output in the examples

## Verifying the Signatures

The images and the Helm chart are signed with
[cosign](https://github.com/sigstore/cosign), a signature tool from
[Sigstore](https://www.sigstore.dev/). The signing runs in GitHub Actions
and uses
[short-lived tokens issued through OpenID Connect](https://docs.github.com/en/actions/security-for-github-actions/security-hardening-your-deployments/about-security-hardening-with-openid-connect)
instead of a long-lived key.

A valid signature must match two values:

- the OIDC issuer, `https://token.actions.githubusercontent.com`
- the signing identity, the `release-publish.yml` workflow of the
  [Klio repository](https://github.com/cloudnative-pg/klio/) running on
  the Git tag of the release you verify (`refs/tags/v<VERSION>`)

A signature is bound to a digest, while a tag can be moved to a different
image. Resolve the digest of the tag first, then verify the image by
digest.

To verify the Klio image:

<!-- x-release-please-start-version -->
```sh
DIGEST=$(docker buildx imagetools inspect ghcr.io/cloudnative-pg/klio:v0.0.21 \
  --format '{{ .Manifest.Digest }}')

cosign verify "ghcr.io/cloudnative-pg/klio@${DIGEST}" \
  --certificate-identity="https://github.com/cloudnative-pg/klio/.github/workflows/release-publish.yml@refs/tags/v0.0.21" \
  --certificate-oidc-issuer="https://token.actions.githubusercontent.com"
```
<!-- x-release-please-end -->

On success, `cosign` prints the checks it ran to the standard error,
followed by the signature payload in JSON on the standard output:

```console
Verification for ghcr.io/cloudnative-pg/klio@sha256:<DIGEST> --
The following checks were performed on each of these signatures:
  - The cosign claims were validated
  - Existence of the claims in the transparency log was verified offline
  - The code-signing certificate was verified using trusted certificate authority certificates
```

If the image is not signed, or was signed by a different identity,
`cosign` exits with a non-zero status and prints an error.

For the operator images and the Helm chart, use the same commands with
the reference and the tag from the table above. The
`--certificate-identity` value stays the same. For example, for the Helm
chart:

<!-- x-release-please-start-version -->
```sh
DIGEST=$(docker buildx imagetools inspect ghcr.io/cloudnative-pg/klio-operator-chart:0.0.21 \
  --format '{{ .Manifest.Digest }}')

cosign verify "ghcr.io/cloudnative-pg/klio-operator-chart@${DIGEST}" \
  --certificate-identity="https://github.com/cloudnative-pg/klio/.github/workflows/release-publish.yml@refs/tags/v0.0.21" \
  --certificate-oidc-issuer="https://token.actions.githubusercontent.com"
```
<!-- x-release-please-end -->

## Verifying the SLSA Build Provenance

The images, the Helm chart and the binaries come with a
[SLSA](https://slsa.dev/) build provenance attestation (Build Level 2),
generated with
[GitHub artifact attestations](https://docs.github.com/en/actions/concepts/security/artifact-attestations).
It records the repository, the workflow and the commit that produced the
artifact, and is signed with the same keyless identity as the cosign
signatures. Verify it with
[`gh attestation verify`](https://cli.github.com/manual/gh_attestation_verify).

The command checks that the attestation was issued by the
`release-publish.yml` workflow of the Klio repository, for the given
release tag. On success it prints `✓ Verification succeeded!` and exits
with status 0.

To verify the Klio image, pass its digest:

<!-- x-release-please-start-version -->
```sh
DIGEST=$(docker buildx imagetools inspect ghcr.io/cloudnative-pg/klio:v0.0.21 \
  --format '{{ .Manifest.Digest }}')

gh attestation verify "oci://ghcr.io/cloudnative-pg/klio@${DIGEST}" \
  --repo cloudnative-pg/klio \
  --signer-workflow cloudnative-pg/klio/.github/workflows/release-publish.yml \
  --source-ref refs/tags/v0.0.21
```
<!-- x-release-please-end -->

For the operator images and the Helm chart, use the same commands with
the reference and the tag from the table above. The `--source-ref` value
stays the same.

To verify a binary archive or package, download it from the
[GitHub release](https://github.com/cloudnative-pg/klio/releases) and
pass the file. For example, for the `linux/amd64` archive:

<!-- x-release-please-start-version -->
```sh
gh release download v0.0.21 \
  --repo cloudnative-pg/klio \
  --pattern klio_Linux_x86_64.tar.gz

gh attestation verify klio_Linux_x86_64.tar.gz \
  --repo cloudnative-pg/klio \
  --signer-workflow cloudnative-pg/klio/.github/workflows/release-publish.yml \
  --source-ref refs/tags/v0.0.21
```
<!-- x-release-please-end -->

## Inspecting the BuildKit Attestations

BuildKit attaches two
[build attestations](https://docs.docker.com/build/metadata/attestations/)
to each platform of each image: a
[Software Bill of Materials (SBOM)](https://docs.docker.com/build/metadata/attestations/sbom/)
that lists the packages in the image, and a
[build provenance attestation](https://docs.docker.com/build/metadata/attestations/slsa-provenance/)
that records how the image was built.

These attestations describe the image content. To check who built the
image, use the [signatures](#verifying-the-signatures) and the
[SLSA build provenance](#verifying-the-slsa-build-provenance) above.

The examples below read the attestations of the Klio image for
`linux/amd64`. For another image, change the reference as in the table
above. For the other platform, replace `linux/amd64` with `linux/arm64`.

### Software Bill of Materials

To list the name and version of each package in the image:

<!-- x-release-please-start-version -->
```sh
docker buildx imagetools inspect ghcr.io/cloudnative-pg/klio:v0.0.21 \
  --format '{{ json (index .SBOM "linux/amd64").SPDX }}' |
  jq -r '.packages[] | "\(.name) \(.versionInfo)"'
```
<!-- x-release-please-end -->

Without the `jq` filter, the command prints the full SBOM in SPDX JSON
format.

### Build Provenance

To print the source repository and the commit the image was built from:

<!-- x-release-please-start-version -->
```sh
docker buildx imagetools inspect ghcr.io/cloudnative-pg/klio:v0.0.21 \
  --format '{{ json (index .Provenance "linux/amd64").SLSA }}' |
  jq '.runDetails.metadata.buildkit_metadata.vcs'
```
<!-- x-release-please-end -->

Without the `jq` filter, the command prints the full provenance in SLSA
JSON format.
