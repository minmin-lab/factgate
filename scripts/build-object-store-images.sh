#!/bin/sh
# Build the result object store images from source (see Dockerfile.objectstore)
# and check that each binary reports the release and upstream commit it was
# built from. Compose files reference the two tags this script produces.
#
# usage: scripts/build-object-store-images.sh
#   GOPROXY may be set in the environment to choose the module transport.
set -eu
repo="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
cd "$repo"

minio_release=RELEASE.2025-04-22T22-12-26Z
minio_commit=0d7408fc9969caf07de6a8c3a84f9fbb10a6739e
mc_release=RELEASE.2025-04-16T18-13-26Z
mc_commit=b00526b153a31b36767991a4f5ce2cced435ee8e
server_image="taskgate-object-store:$minio_release"
client_image="taskgate-object-store-mc:$mc_release"

set -- --file Dockerfile.objectstore
[ -z "${GOPROXY:-}" ] || set -- "$@" --build-arg "GOPROXY=$GOPROXY"
docker build "$@" --target server --tag "$server_image" .
docker build "$@" --target mc --tag "$client_image" .

check() { # image, entrypoint, release, commit
  out="$(docker run --rm --entrypoint "$2" "$1" --version)"
  printf '%s\n' "$out" | grep -F "$3" >/dev/null || { echo "$1: $2 does not report $3" >&2; exit 1; }
  short="$(printf '%s' "$4" | cut -c1-12)"
  printf '%s\n' "$out" | grep -F "$short" >/dev/null || { echo "$1: $2 does not report commit $short" >&2; exit 1; }
}
check "$server_image" minio "$minio_release" "$minio_commit"
check "$server_image" mc "$mc_release" "$mc_commit"
check "$client_image" mc "$mc_release" "$mc_commit"

docker image inspect --format '{{index .RepoTags 0}} {{.Id}}' "$server_image" "$client_image"
