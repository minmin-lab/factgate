# Public snapshot branch `pvldb`

This branch is a cleaned snapshot of the private working branch of the PVLDB
manuscript in `paper/pvldb/`. It starts at commit `78764f585d36` and carries no
earlier history.

## What differs from the private tree

- Removed: `docs/patent_*.md`, `docs/handoff_2026-11-05.md`, `demo/kb-demo/`.
- `docs/codex_publication_execution_plan.md` and `docs/agents/environment.md`
  are kept at their frozen public versions (see `docs/LEDGER-MOVED.md`).
- Added: this file.

Everything else is unchanged. Against the sealed campaign's submission commit
`d1f980916be9` (`formal-v114-publication-02`), the following have the same git
object ids, i.e. are byte-identical: `Dockerfile`, `compose.yaml`, `go.mod`,
`go.sum`, `cmd/`, `internal/`, `config/`, `db/`, `evaluation/internal/`,
`evaluation/final-v5-wsl2/contracts/` and `evaluation/final-v5-wsl2/config/`.
Commit ids named in evidence records (`d1f980916be9`, `38a2e5d3e60c`) are
commits of the private history and do not exist in this repository.

## Rebuilding the paper from this branch

1. Extract the raw-evidence archive of this campaign (DOI 10.5281/zenodo.25001909) at the repository root
   (it unpacks under `evaluation/final-v5-wsl2/raw/`); check it with
   `sha256sum -c raw-evidence-manifest-v114.sha256`.
2. `python3 paper/pvldb/generate_sealed_evidence.py` reproduces
   `paper/pvldb/generated/sealed.tex` byte for byte.
3. `cd paper/pvldb && latexmk -pdf main.tex` builds the paper (11 pages).

`paper/pvldb/compile.sh` and `paper/tkde/generate_evidence.py` do not run
here: they verify that the evidence chain's submission commit is an ancestor
of `HEAD`, which needs the private history. The macro file they produce,
`paper/tkde/generated/evidence.tex`, is committed.

Checked on 2026-12-09 in a fresh checkout of this branch: steps 1-3 succeed
and the text of the resulting PDF equals that of the private final-mode build.
