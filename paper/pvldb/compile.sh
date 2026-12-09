#!/bin/sh
set -eu

paper_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
tkde_dir=$(CDPATH= cd -- "$paper_dir/../tkde" && pwd)

if [ "$#" -gt 1 ]; then
    printf 'usage: %s [draft|final]\n' "$0" >&2
    exit 2
fi

evidence_mode=${1:-draft}
case "$evidence_mode" in
    draft|final)
        ;;
    *)
        printf 'usage: %s [draft|final]\n' "$0" >&2
        exit 2
        ;;
esac

# The evidence macros and the bibliography are shared with paper/tkde; they are
# regenerated there exactly as the TKDE build does, never copied here.
cd "$tkde_dir"
python3 generate_evidence.py --evidence-mode "$evidence_mode"

cd "$paper_dir"
latexmk -g -pdf -interaction=nonstopmode -halt-on-error -file-line-error main.tex
