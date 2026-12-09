# Result object store: built from source since 2026-12-01

## What changed

Compose files used to pull two upstream images, pinned by tag or by digest:

- `minio/minio:RELEASE.2025-04-22T22-12-26Z` (`sha256:a1ea29fa…`)
- `minio/mc:RELEASE.2025-04-16T18-13-26Z` (`sha256:aead63c7…`)

On 2026-12-01 both Docker Hub repositories returned 404 and a pull failed with
"repository does not exist". MinIO now distributes the community edition as
source only. A deployment that follows this repository could no longer be
brought up from a clean machine, which also breaks the reproducibility of the
public artifact.

The same two releases are now built from source:

| | Release tag | Upstream commit | Local image |
|---|---|---|---|
| server | `RELEASE.2025-04-22T22-12-26Z` | `0d7408fc9969caf07de6a8c3a84f9fbb10a6739e` | `taskgate-object-store:RELEASE.2025-04-22T22-12-26Z` |
| client | `RELEASE.2025-04-16T18-13-26Z` | `b00526b153a31b36767991a4f5ce2cced435ee8e` | `taskgate-object-store-mc:RELEASE.2025-04-16T18-13-26Z` |

Build them with `make object-store-images` (`scripts/build-object-store-images.sh`,
`Dockerfile.objectstore`) before `docker compose up`. The script checks that
each binary reports its release tag and upstream commit.

## What pins the content now

A registry digest no longer exists to pin. The build is fixed by the release
tag, by the upstream commit (the Go module pseudo-versions
`v0.0.0-20250422221226-0d7408fc9969` and `v0.0.0-20250416181326-b00526b153a3`
name the same commits), by the Go checksum database, which verifies every
module the build downloads, and by the digest-pinned builder and runtime base
images. The image ID of a local build is not reproducible bit for bit across
machines and is recorded per run, as for the other locally built images.

## What did not change

The software versions are the ones the sealed campaign
`formal-v113-publication-05` ran with. The server image carries `mc` as the
upstream image did, because the Compose health check is `mc ready local`. The
init job runs the same commands. Checked on 2026-12-01: health check, bucket
creation, private access, user creation, policy creation and attachment, and a
write and list with the gateway credentials.

Differences from the upstream images: the base is `debian:bookworm-slim`
instead of UBI micro, the entrypoint is the binary itself instead of
`docker-entrypoint.sh`, and the binaries are built with Go 1.25 from the
pinned builder image rather than the Go version upstream used.

## Files

`Dockerfile.objectstore`, `scripts/build-object-store-images.sh`, `Makefile`
(`object-store-images`), `compose.yaml`,
`evaluation/daily-publication-online/compose.yaml`,
`offline/nas/build-bundle.sh`, and the pin test in
`evaluation/cmd/rq5-sequential-driver/main_test.go`.

Not changed: `evaluation/kb-formal/compose.kb.yaml` and the `demo/` Compose
files still name the withdrawn images, and `evaluation/v5-outcome/compose-receipt.json`
is a historical record. Evidence under `evaluation/final-v5-wsl2/raw/` records
the upstream image IDs of the runs that produced it and stays as it is.

## For the next sealed campaign

This is a change to the deployment a campaign runs on, so the next campaign's
environment manifest must record the two local image IDs, and the experiment
contract needs an amendment that names this file.
