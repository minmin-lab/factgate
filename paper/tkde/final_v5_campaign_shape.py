#!/usr/bin/env python3
"""The Final-V5 publication campaign shape, as the frozen protocol derives it.

``final-v5-campaign-plan -write-shape`` derives the shape from the frozen
protocol (``protocol/protocol-v1.yaml``, ``protocol/workloads-v1.yaml``), the
Contract Index release and the profile registry, and commits it as
``evaluation/final-v5-wsl2/profiles/publication-campaign-shape-v1.json``;
``final-v5-campaign-plan -verify-shape`` (run by ``validate.sh``) proves the
committed copy regenerates byte-for-byte. This module is the single Python
reader of that derivation, so the macro pipeline never carries its own copy of
a cell list, a fresh-execution count or a denominator.
"""

from __future__ import annotations

import json
from pathlib import Path

SHAPE_RELATIVE_PATH = "evaluation/final-v5-wsl2/profiles/publication-campaign-shape-v1.json"
SHAPE_RECORD = "taskgate-final-v5-publication-campaign-shape-v1"
REPOSITORY_ROOT = Path(__file__).resolve().parents[2]


class CampaignShapeError(RuntimeError):
    """Raised when the committed campaign shape is absent or malformed."""


def load_shape(root: Path = REPOSITORY_ROOT, relative_path: str = SHAPE_RELATIVE_PATH) -> dict:
    path = Path(root) / relative_path
    try:
        shape = json.loads(path.read_text())
    except (OSError, ValueError) as error:
        raise CampaignShapeError(f"cannot read the publication campaign shape {path}: {error}") from error
    if shape.get("schema_version") != 1 or shape.get("record") != SHAPE_RECORD:
        raise CampaignShapeError(f"{path} is not a {SHAPE_RECORD} record")
    if not isinstance(shape.get("fresh_executions"), int) or shape["fresh_executions"] < 1:
        raise CampaignShapeError(f"{path} declares no fresh executions")
    return shape


def experiment_cells(shape: dict, experiment_id: str) -> tuple:
    """Protocol cells of one experiment without the experiment prefix, in
    protocol order (workload, then scale, then mode, as workloads-v1.yaml lists
    them)."""
    prefix = experiment_id + "/"
    cells = []
    for experiment in shape["experiments"]:
        if experiment["experiment_id"] != experiment_id:
            continue
        for cell in experiment["cells"]:
            if not cell.startswith(prefix):
                raise CampaignShapeError(f"cell {cell} does not belong to experiment {experiment_id}")
            cells.append(cell[len(prefix):])
    if not cells:
        raise CampaignShapeError(f"the frozen protocol has no {experiment_id} cells")
    return tuple(cells)


def unique_in_order(values) -> tuple:
    seen = []
    for value in values:
        if value not in seen:
            seen.append(value)
    return tuple(seen)


def workload_scales(cells) -> tuple:
    """Distinct ``workload/scale`` prefixes of ``workload/scale/mode`` cells, in order."""
    return unique_in_order("/".join(cell.split("/")[:2]) for cell in cells)


def modes(cells, workload_scale: str | None = None) -> tuple:
    return unique_in_order(
        cell.split("/")[2] for cell in cells
        if workload_scale is None or "/".join(cell.split("/")[:2]) == workload_scale
    )
