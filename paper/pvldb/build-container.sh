#!/bin/sh
set -eu

paper_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repository_root=$(CDPATH= cd -- "$paper_dir/../.." && pwd)
image_name=${TASKGATE_PVLDB_PAPER_IMAGE:-taskgate-pvldb-paper:local}

if [ "$#" -gt 1 ]; then
    printf 'usage: %s [final]\n' "$0" >&2
    exit 2
fi

build_mode=${1:-compile}
evidence_mode=draft
case "$build_mode" in
    compile)
        ;;
    final)
        evidence_mode=final
        ;;
    *)
        printf 'usage: %s [final]\n' "$0" >&2
        exit 2
        ;;
esac

docker build \
    --file "$paper_dir/Dockerfile" \
    --tag "$image_name" \
    "$repository_root"

docker run --rm \
    --user "$(id -u):$(id -g)" \
    --env HOME=/tmp \
    --env TEXMFCONFIG=/tmp/texmf-config \
    --env TEXMFVAR=/tmp/texmf-var \
    --volume "$repository_root:/workspace" \
    "$image_name" "$evidence_mode"
