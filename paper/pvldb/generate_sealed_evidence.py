#!/usr/bin/env python3
"""Macros of the PVLDB paper that come from the registered sealed campaign.

Reads the campaign named by evaluation/final-v5-wsl2/publication-evidence-v1.json
through the digest-checking loaders of paper/tkde/final_v5_publication_evidence.py
and writes paper/pvldb/generated/sealed.tex. main.tex inputs that file after
provisional.tex, which keeps only the values this generator cannot produce
(pilot, simulated, code-derived, deployment observations); a name defined here
must not be defined there.

Nothing here is tuned: every value is a count, a median, a Type-7 quantile or
an ordinary least-squares fit of retained samples, and every cross-check that
fails raises instead of printing a number.
"""
from __future__ import annotations

import argparse
import collections
import json
import statistics
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
sys.path.insert(0, str(ROOT / "paper" / "tkde"))
import final_v5_publication_evidence as P  # noqa: E402

OUT = HERE / "generated" / "sealed.tex"


class SealedEvidenceError(RuntimeError):
    pass


def need(cond: bool, message: str) -> None:
    if not cond:
        raise SealedEvidenceError(message)


def quantile7(values: list[float], q: float) -> float:
    xs = sorted(values)
    need(bool(xs), "quantile of an empty list")
    h = (len(xs) - 1) * q
    lo = int(h)
    hi = min(lo + 1, len(xs) - 1)
    return xs[lo] + (h - lo) * (xs[hi] - xs[lo])


def num(value: float, digits: int = 0) -> str:
    text = f"{value:,.{digits}f}"
    return text


def ms(value: float) -> str:
    """Milliseconds: integers from 100 up, one decimal below."""
    return num(value, 0) if value >= 99.95 else num(value, 1)


def one(values: set, what: str):
    need(len(values) == 1, f"{what} differs across samples: {sorted(values)!r}")
    return next(iter(values))


def load() -> dict:
    validated = P.validate_final_v5_publication_evidence(ROOT)
    manifest = json.loads((ROOT / P.MANIFEST_RELATIVE_PATH).read_text(encoding="utf-8"))
    campaign = manifest["campaign"]
    campaign_root, evidence = P._load_campaign(ROOT, manifest)
    by_experiment: dict[str, list[dict]] = collections.defaultdict(list)
    records = sorted((campaign_root / "deployments").glob("*/[0-9][0-9][0-9]/deployment-record.json"))
    for record_path in records:
        record, samples, _ = P._load_deployment(campaign_root, record_path, campaign)
        for sample in samples:
            need(sample.get("status") == "pass", f"sample {sample.get('sample_id')} did not pass")
            by_experiment[sample["experiment_id"]].append(sample)
    return {
        "validated": validated,
        "campaign": campaign,
        "root": campaign_root,
        "evidence": evidence,
        "records": len(records),
        "by_experiment": by_experiment,
    }


def cell(samples: list[dict], cell_id: str, expected: int) -> list[dict]:
    found = [s for s in samples if s["cell_id"] == cell_id]
    need(len(found) == expected, f"{cell_id}: {len(found)} samples, expected {expected}")
    return found


# ------------------------------------------------------------------ rule C
def rule_c(data: dict) -> list[str]:
    """Counted the way seal-and-register-formal.sh counts them: retained raw lines."""
    root = data["root"]
    total = failed = measured = 0
    for path in sorted((root / "deployments").glob("*/[0-9][0-9][0-9]/raw/*.jsonl")):
        with path.open(encoding="utf-8") as stream:
            for line in stream:
                if not line.strip():
                    continue
                sample = json.loads(line).get("sample")
                if sample and sample.get("warmup") is True:
                    total += 1
                    failed += sample.get("status") != "pass"
                elif sample:
                    measured += 1
    need(total > 0, "no profile warmups found")
    need(measured == sum(len(v) for v in data["by_experiment"].values()), "profile measured samples disagree with the validated set")
    free_total = free_failed = free_measured = 0
    for path in sorted((root / "non-profile").glob("*/raw/execution-[0-9][0-9].jsonl")):
        with path.open(encoding="utf-8") as stream:
            for line in stream:
                if not line.strip():
                    continue
                sample = json.loads(line)
                if sample.get("warmup") is True:
                    free_total += 1
                    free_failed += sample.get("status") != "pass"
                else:
                    free_measured += 1
                    need(sample.get("status") == "pass", f"{path.name}: a measured deployment-free sample did not pass")
    need(free_total > 0, "no deployment-free warmups found")
    proofs = sorted((root / "non-profile").glob("*/execution-[0-9][0-9].json"))
    proof_failed = sum(json.loads(p.read_text(encoding="utf-8")).get("warmup_failed", 0) for p in proofs)
    need(proof_failed == free_failed, "execution proofs disagree with the retained raw on failed warmups")
    reruns = 1 if data["evidence"].get("deployment_free_rerun") else 0
    return [
        "% Rule C counts, from the retained raw lines (as seal-and-register-formal.sh",
        f"% counts them): {total} profile + {free_total} deployment-free warmups,",
        f"% {len(proofs)} deployment-free execution proofs.",
        rf"\newcommand{{\PSealedWarmupsFailed}}{{{failed + free_failed}}}",
        rf"\newcommand{{\PSealedDeploymentFreeReruns}}{{{reruns}}}",
        rf"\newcommand{{\SealedWarmupsTotal}}{{{num(total + free_total)}}}",
        f"% Measured (non-warmup) samples: {measured} profile + {free_measured} deployment-free.",
        rf"\newcommand{{\SealedMeasuredSamples}}{{{num(measured + free_measured)}}}",
    ]


# ------------------------------------------------- fixed floor + per-fact
def floor_fit(data: dict) -> list[str]:
    baseline = data["validated"]["baseline"]
    medians, exposure = baseline["cell_medians"], baseline["exposure"]
    cells = sorted(c for c in medians if c.split("/")[0] in ("S1", "S3", "S6"))
    need(len(cells) == 11, f"projection cells: {cells}")
    xs = [float(exposure[c]["dependency"]) for c in cells]
    ys = [float(medians[c]["novel_ms"]) for c in cells]
    n = len(xs)
    mx, my = sum(xs) / n, sum(ys) / n
    sxx = sum((x - mx) ** 2 for x in xs)
    sxy = sum((x - mx) * (y - my) for x, y in zip(xs, ys))
    slope = sxy / sxx
    intercept = my - slope * mx
    ss_res = sum((y - (intercept + slope * x)) ** 2 for x, y in zip(xs, ys))
    ss_tot = sum((y - my) ** 2 for y in ys)
    r2 = 1 - ss_res / ss_tot
    smallest = min(ys)
    s2 = medians["S2/SF10"]
    saving = 100 * (1 - s2["semantic_ms"] / s2["novel_ms"])
    replayed = {c: v for c, v in medians.items() if "semantic_ms" in v}
    need("S2/SF10" in replayed, "S2/SF10 has no semantic replay median")
    best_cell = max(replayed, key=lambda c: 1 - replayed[c]["semantic_ms"] / replayed[c]["novel_ms"])
    best = 100 * (1 - replayed[best_cell]["semantic_ms"] / replayed[best_cell]["novel_ms"])
    above = [c for c in medians if c not in cells
             and medians[c]["novel_ms"] > intercept + slope * exposure[c]["dependency"]]
    others = [c for c in medians if c not in cells]
    return [
        "% OLS of the novel median (ms) on Dependency facts over the eleven",
        f"% projection cells {', '.join(cells)}.",
        f"% Non-projection cells above the line: {len(above)} of {len(others)} ({', '.join(sorted(above))}).",
        f"% Largest replay saving over the {len(replayed)} cells with a replay median: {best:.1f}% at {best_cell}.",
        f"% Fit: intercept {intercept:.3f} ms, slope {slope * 1000:.4f} us/fact, R2 {r2:.4f}; smallest {min(zip(ys, cells))!r}.",
        rf"\newcommand{{\PFitFloorMS}}{{{num(intercept, 0)}}}",
        rf"\newcommand{{\PFitMicrosPerFact}}{{{num(slope * 1000, 1)}}}",
        rf"\newcommand{{\PFitRSquared}}{{{r2:.2f}}}",
        rf"\newcommand{{\PSmallestNovelMS}}{{{num(smallest, 0)}}}",
        rf"\newcommand{{\PReplaySavingPct}}{{{num(saving, 0)}}}",
        rf"\newcommand{{\SealedFitCellsAbove}}{{{len(above)}}}",
        rf"\newcommand{{\SealedFitCellsOther}}{{{len(others)}}}",
    ]


# ------------------------------------------------------------ counter arms
ORDERINGS = ("natural", "shuffled-v1", "novelty-first-v1")
ARMS = (("rows", "Row"), ("queries", "Query"), ("exact", "Set"))


def counter(data: dict) -> list[str]:
    samples = data["by_experiment"]["counter"]
    need(len(samples) == 108, f"counter samples: {len(samples)}")

    def read(workload: str, ordering: str, arm: str) -> dict:
        found = cell(samples, f"{workload}/{ordering}/{arm}", 9)
        out = {}
        for key, getter in (
            ("accepted", lambda v: v["accepted_steps"]),
            ("refused", lambda v: v["refused_steps"]),
            ("steps", lambda v: len(v["steps"])),
            ("release", lambda v: v["final_root"]["release_cardinality"]),
            ("dependency", lambda v: v["final_root"]["dependency_cardinality"]),
            ("outcome", lambda v: v["final_root"]["outcome_cardinality"]),
        ):
            out[key] = one({getter(s["counter_verification"]) for s in found},
                           f"{workload}/{ordering}/{arm} {key}")
        need(out["accepted"] + out["refused"] == out["steps"], "counter steps do not add up")
        return out

    lines = ["% Counter arms: 9 samples per cell (3 per deployment x 3 deployments), all",
             "% identical in every count below, or the generator stops."]
    for arm, name in ARMS:
        trace = [read("counter-comparator-v1", o, arm) for o in ORDERINGS]
        need({t["steps"] for t in trace} == {100}, "comparator trace is not 100 statements")
        legit = read("counter-legit-tasks-v1", "legit-12", arm)
        need(legit["steps"] == 12, "legit trace is not 12 statements")
        lines += [
            rf"\newcommand{{\SealedCounter{name}Accepted}}{{{'/'.join(str(t['accepted']) for t in trace)}}}",
            rf"\newcommand{{\SealedCounter{name}Dependency}}{{{'/'.join(str(t['dependency']) for t in trace)}}}",
            rf"\newcommand{{\SealedCounter{name}DependencyMax}}{{{max(t['dependency'] for t in trace)}}}",
            rf"\newcommand{{\SealedCounter{name}Release}}{{{'/'.join(str(t['release']) for t in trace)}}}",
            rf"\newcommand{{\SealedCounter{name}LegitAccepted}}{{{legit['accepted']}}}",
        ]
    lines.append(r"\newcommand{\SealedCounterTraceStatements}{100}")
    lines.append(r"\newcommand{\PLegitStatements}{12}")
    lines.append(rf"\newcommand{{\PLegitExactAdmitted}}{{{read('counter-legit-tasks-v1', 'legit-12', 'exact')['accepted']}}}")
    return lines


# -------------------------------------------------------------- throughput
def throughput(data: dict) -> list[str]:
    samples = data["by_experiment"]["throughput"]
    need(len(samples) == 720, f"throughput samples: {len(samples)}")
    lines = ["% Throughput: 30 rounds per cell (10 per deployment). Novel/s = median over",
             "% rounds of the round's novel settlements over its drain; p95 = Type-7 over",
             "% the pooled requests' end-to-end time; CONFLICT = requests whose final",
             "% attempt returned CONFLICT, over all pooled requests."]
    names = {(1, 10): "OneTen", (1, 50): "OneFifty", (4, 50): "FourFifty"}
    for (roots, width), name in names.items():
        for mode, suffix in (("disjoint", ""), ("disjoint_retry3", "Retry"), ("identical", "Identical")):
            found = cell(samples, f"ample-budget-throughput-v1/k{roots}-n{width}/{mode}", 30)
            rates, latencies, conflicts, requests = [], [], 0, 0
            for sample in found:
                evidence = sample["throughput_verification"]
                need(evidence["roots"] == roots and evidence["width"] == width, "throughput shape")
                summary = evidence["summary"]
                need(summary["requests"] == roots * width == len(evidence["requests"]), "throughput requests")
                rates.append(summary["novel_per_second"])
                conflicts += summary["conflicts"]
                requests += summary["requests"]
                latencies += [r["end_to_end_ms"] for r in evidence["requests"]]
            need(sum(1 for s in found for r in s["throughput_verification"]["requests"]
                     if r["outcome"] == "conflict") == conflicts, "conflict recount")
            lines += [
                rf"\newcommand{{\SealedThroughput{name}{suffix}Rate}}{{{num(statistics.median(rates), 1)}}}",
                rf"\newcommand{{\SealedThroughput{name}{suffix}PNinetyFive}}{{{num(quantile7(latencies, 0.95), 0)}}}",
                rf"\newcommand{{\SealedThroughput{name}{suffix}Conflicts}}{{{num(conflicts)}}}",
                rf"\newcommand{{\SealedThroughput{name}{suffix}Requests}}{{{num(requests)}}}",
            ]
    return lines


# ------------------------------------------------------------ naive ledger
def naive(data: dict) -> list[str]:
    root = data["root"] / "non-profile" / "naiveledger"
    rows = []
    for path in sorted((root / "raw").glob("execution-[0-9][0-9].jsonl")):
        with path.open(encoding="utf-8") as stream:
            rows += [json.loads(line) for line in stream if line.strip()]
    measured = [r for r in rows if not r["warmup"]]
    need(all(r["status"] == "pass" and r["campaign_id"] == data["campaign"]["id"] for r in measured),
         "naive ledger sample outside the campaign or not passing")
    lines = ["% Naive ledger pairing: 30 samples per cell (10 per execution x 3). Median",
             "% candidate settlement, production set ledger vs one-row-per-fact ledger."]
    names = {"1e4": "TenK", "1e5": "HundredK", "1e6": "Million"}
    for size, name in names.items():
        for cell_id, suffix in ((f"naive-ledger-bitmap-v1/{size}-o0/paired", "Zero"),
                                (f"naive-ledger-bitmap-v1/{size}-o100/paired", "Full"),
                                (f"naive-ledger-pair/{size}/paired", "Outcome")):
            found = cell(measured, cell_id, 30)
            production = statistics.median(r["diagnostic_ms"]["production_candidate_settle"] for r in found)
            naive_ms = statistics.median(r["diagnostic_ms"]["naive_candidate_settle"] for r in found)
            ratios = statistics.median(r["diagnostic_ms"]["naive_candidate_settle"]
                                       / r["diagnostic_ms"]["production_candidate_settle"] for r in found)
            lines += [
                rf"\newcommand{{\SealedNaive{name}{suffix}SetMS}}{{{ms(production)}}}",
                rf"\newcommand{{\SealedNaive{name}{suffix}NaiveMS}}{{{ms(naive_ms)}}}",
                rf"\newcommand{{\SealedNaive{name}{suffix}Ratio}}{{{num(ratios, 1)}}}",
            ]
    return lines


# --------------------------------------------------------------- adversary
def adversary(data: dict) -> list[str]:
    samples = data["by_experiment"]["adversary"]
    need(len(samples) == 144, f"adversary samples: {len(samples)}")
    lines = ["% Adversary: 9 samples per cell; simulated = predicted_bits, live =",
             "% recovered_bits; every informed sample has prediction_match and no divergence."]
    names = {"owner-wide": "OwnerWide", "owner": "Owner", "tightened": "Tightened",
             "drain": "Drain", "tightq": "TightQ"}
    for tier, name in names.items():
        for scale, suffix in (("k1", "KOne"), ("k2", "KTwo")):
            found = cell(samples, f"adversary-informed-v1/{scale}/{tier}", 9)
            evidences = [s["informed_adversary_verification"] for s in found]
            need(all(e["prediction_match"] and e["first_divergence"] == 0 and e["misreads"] == 0
                     and e["interval_contains_secret"] for e in evidences),
                 f"informed adversary {tier}/{scale} diverged from its prediction")
            lines += [
                rf"\newcommand{{\SealedAdv{name}{suffix}Sim}}{{{one({e['predicted_bits'] for e in evidences}, 'predicted bits')}}}",
                rf"\newcommand{{\SealedAdv{name}{suffix}Live}}{{{one({e['recovered_bits'] for e in evidences}, 'recovered bits')}}}",
                rf"\newcommand{{\SealedAdv{name}{suffix}Probes}}{{{one({e['probes'] for e in evidences}, 'probes')}}}",
                rf"\newcommand{{\SealedAdv{name}{suffix}Settled}}{{{one({e['settled'] for e in evidences}, 'settled')}}}",
                rf"\newcommand{{\SealedAdv{name}{suffix}Refused}}{{{one({e['refused'] for e in evidences}, 'refused')}}}",
            ]
    for tier, name in (("owner", "Owner"), ("tightened", "Tightened"), ("loosened", "Loosened")):
        found = cell(samples, f"adversary-extraction-v1/bisection/{tier}", 9)
        bits = one({s["adversary_verification"]["recovered_bits"] for s in found}, "bisection bits")
        lines.append(rf"\newcommand{{\SealedAdvPlain{name}Bits}}{{{bits}}}")
    lines.append(rf"\newcommand{{\SealedAdvSamplesPerCell}}{{9}}")
    return lines

# ------------------------------------------------------------------- grain
def non_profile_rows(data: dict, group: str) -> list[dict]:
    root = data["root"] / "non-profile" / group
    rows = []
    for path in sorted((root / "raw").glob("execution-[0-9][0-9].jsonl")):
        with path.open(encoding="utf-8") as stream:
            rows += [json.loads(line) for line in stream if line.strip()]
    measured = [r for r in rows if not r["warmup"]]
    need(bool(measured) and all(r["status"] == "pass" and r["campaign_id"] == data["campaign"]["id"]
                                for r in measured), f"{group}: sample outside the campaign or not passing")
    return measured


MIB, GIB = 2 ** 20, 2 ** 30


def grain(data: dict) -> list[str]:
    rows = non_profile_rows(data, "grain")
    need(len(rows) == 30, f"grain samples: {len(rows)}")

    def arm(cell_id: str, outcome: str = "pass") -> list[dict]:
        found = cell(rows, cell_id, 3)
        evidences = [r["grain_verification"] for r in found]
        need(all(e["outcome"] == outcome == e["expectation"] for e in evidences), f"{cell_id}: outcome")
        records = [e["record"] for e in evidences]
        for record in records:
            for query in record.get("queries") or []:
                need(query["dependency_matches_independent_count"] is True
                     and query["charged"]["dependency"] == query["expected_dependency"],
                     f"{cell_id}/{query['name']}: charge")
                need(query["replay"]["charged_total"] == {"release": 0, "dependency": 0, "outcome": 0},
                     f"{cell_id}/{query['name']}: replay charged")
        return records

    def med(records: list[dict], getter) -> float:
        return statistics.median(getter(r) for r in records)

    def first(records: list[dict], name: str) -> float:
        return statistics.median(next(q["first_ms"] for q in r["queries"] if q["name"] == name) for r in records)

    def charged(records: list[dict], name: str) -> dict:
        return one({json.dumps(next(q["charged"] for q in r["queries"] if q["name"] == name), sort_keys=True)
                    for r in records}, f"{name} charge")

    block23 = arm("grain-block-v1/m23-narrow/default")
    block1 = arm("grain-block-v1/m1-narrow/default")
    row1 = arm("grain-row-v1/m1-narrow/default")
    row4 = arm("grain-row-capped-v1/m4-narrow/lifted")
    row4_capped = arm("grain-row-capped-v1/m4-narrow/default", "refused_by_size_cap")
    wide_capped = arm("grain-row-capped-v1/m1-wide/default", "refused_by_size_cap")
    others = [arm("grain-block-v1/m1-wide/default"), arm("grain-block-v1/m4-narrow/default"),
              arm("grain-block-v1/m12-narrow/default"), arm("grain-row-capped-v1/m1-wide/lifted")]
    need(not any(r["size_caps_lifted"] for r in block23 + block1 + row1 + row4_capped + wide_capped)
         and all(r["size_caps_lifted"] for r in row4), "size-cap switch")

    months = one({r["months"] for r in block23}, "months")
    total_rows = one({r["source_rows"] for r in block23}, "rows")
    blocks = one({r["source_blocks"] for r in block23}, "blocks")
    month_rows = one({r["source_rows"] for r in block1 + row1}, "month rows")
    month_blocks = one({r["source_blocks"] for r in block1}, "month blocks")
    per_block = total_rows // blocks
    need(total_rows == per_block * blocks and month_rows == per_block * month_blocks
         and total_rows == months * month_rows, "mart shape")
    for name in ("month_by_region", "month_by_channel"):
        row_charge, block_charge = json.loads(charged(row1, name)), json.loads(charged(block1, name))
        need(row_charge["release"] == block_charge["release"] and row_charge["outcome"] == block_charge["outcome"]
             and row_charge["dependency"] == per_block * block_charge["dependency"],
             f"{name}: row and block charges do not differ by exactly the rows per block")
    region = json.loads(charged(row1, "month_by_region"))
    need(region["dependency"] == month_rows * 5, "one month by region is not rows x 5 at row grain")

    row_first = sorted(first(row1, name) / 1000 for name in ("month_by_region", "month_by_channel"))
    replays = [q["replay"]["p50_ms"] for records in [block23, block1, row1, row4] + others
               for r in records for q in r["queries"]]
    bundle = lambda records: one({r["bundle"]["bytes"] for r in records}, "bundle bytes")
    hot = lambda records: one({r["bundle"]["hot_bytes"] for r in records}, "hot bytes")
    rss = lambda r: r["gateway"]["rss_after_load_bytes"]
    build = lambda r: r["phases"]["compile"]["seconds"]
    peak = lambda r: r["phases"]["compile"]["peak_rss_bytes"]
    return [
        "% Grain: three fresh executions per arm; times and RSS are medians of the",
        "% three, sizes are identical in all three. Every query's Dependency charge",
        "% equals the independent count; row and block charges differ in Dependency",
        "% only, by exactly the rows per block; replays charge nothing.",
        f"% Refused by the size caps (default caps): row grain, 4 months narrow and 1 month wide, 3 of 3 each.",
        rf"\newcommand{{\PMartMonths}}{{{months}}}",
        rf"\newcommand{{\PMartRows}}{{{num(total_rows)}}}",
        rf"\newcommand{{\PMartBlocks}}{{{num(blocks)}}}",
        rf"\newcommand{{\PMartMonthRows}}{{{num(month_rows)}}}",
        rf"\newcommand{{\PMartMonthBlocks}}{{{num(month_blocks)}}}",
        rf"\newcommand{{\PMartRowsPerBlock}}{{{num(per_block)}}}",
        rf"\newcommand{{\PGrainBlockBuildS}}{{{num(med(block23, build), 1)}}}",
        rf"\newcommand{{\PGrainBlockBundleMiB}}{{{num(bundle(block23) / MIB, 1)}}}",
        rf"\newcommand{{\PGrainBlockHotMiB}}{{{num(hot(block23) / MIB, 1)}}}",
        rf"\newcommand{{\PGrainBlockRSSMiB}}{{{num(med(block23, rss) / MIB, 0)}}}",
        rf"\newcommand{{\PGrainBlockFirstMS}}{{{num(first(block23, 'month_by_region'), 0)}}}",
        rf"\newcommand{{\PGrainBlockTrendS}}{{{num(first(block23, 'trend_12_months') / 1000, 2)}}}",
        rf"\newcommand{{\PGrainRowOneBuildS}}{{{num(med(row1, build), 0)}}}",
        rf"\newcommand{{\PGrainRowOneBundleGiB}}{{{num(bundle(row1) / GIB, 2)}}}",
        rf"\newcommand{{\PGrainRowOneHotMiB}}{{{num(hot(row1) / MIB, 0)}}}",
        rf"\newcommand{{\PGrainRowOneRSSGiB}}{{{num(med(row1, rss) / GIB, 2)}}}",
        rf"\newcommand{{\PGrainRowOneCompileGiB}}{{{num(med(row1, peak) / GIB, 1)}}}",
        rf"\newcommand{{\PGrainRowOneFirstS}}{{{num(row_first[0], 1)}--{num(row_first[1], 1)}}}",
        rf"\newcommand{{\PGrainRowFourBuildS}}{{{num(med(row4, build), 0)}}}",
        rf"\newcommand{{\PGrainRowFourBundleGiB}}{{{num(bundle(row4) / GIB, 1)}}}",
        rf"\newcommand{{\PGrainRowFourHotGiB}}{{{num(hot(row4) / GIB, 2)}}}",
        rf"\newcommand{{\PGrainRowFourRSSGiB}}{{{num(med(row4, rss) / GIB, 2)}}}",
        rf"\newcommand{{\PGrainRowFourCompileGiB}}{{{num(med(row4, peak) / GIB, 1)}}}",
        rf"\newcommand{{\PGrainRowFourTrendS}}{{{num(first(row4, 'trend_4_months') / 1000, 1)}}}",
        rf"\newcommand{{\PGrainReplayMS}}{{{num(min(replays), 0)}--{num(max(replays), 0)}}}",
        rf"\newcommand{{\SealedGrainArms}}{{{len({r['cell_id'] for r in rows})}}}",
    ]

# ---------------------------------------------------------------- martload
def pct(value: float, digits: int = 1) -> str:
    return num(100 * value, digits)


def coords(points: list[tuple[float, float]]) -> str:
    def short(v: float) -> str:
        text = f"{v:.1f}"
        return text[:-2] if text.endswith(".0") else text
    return " ".join(f"({short(x)},{short(y)})" for x, y in points)


def martload(data: dict) -> list[str]:
    rows = non_profile_rows(data, "martload")
    need(len(rows) == 5, f"martload samples: {len(rows)}")
    by_cell = {r["cell_id"]: r["martload_verification"] for r in rows}
    block = by_cell["mart-admission-v1/block-m23/admission"]
    row = by_cell["mart-admission-v1/row-m1/admission"]

    def admission(evidence: dict) -> dict:
        statements = evidence["record"]["admission"]["statements"]
        app = [s for s in statements if not s.get("negative_control")]
        negatives = [s for s in statements if s.get("negative_control")]
        need(all(s["admitted"] and s["rows_equal_direct_sql"] and s["dependency_matches_independent_count"]
                 for s in app), "an application statement was refused, differed from direct SQL, or mischarged")
        need(evidence["application_admitted"] == len(app) == evidence["application_rows_equal"], "admission counts")
        return {"app": app, "negatives": {s["shape"]: s["admitted"] for s in negatives}}

    a_block, a_row = admission(block), admission(row)
    need([s["sql"] for s in a_block["app"]] != [] and len(a_block["app"]) == len(a_row["app"]), "admission sets")
    need(a_block["negatives"] == {"N1": False, "N2": False, "N3": True, "N4": False, "N5": False}
         and a_row["negatives"] == {"N1": False, "N2": False, "N3": True, "N4": False, "N5": True},
         f"negative controls: block {a_block['negatives']}, row {a_row['negatives']}")
    record = block["record"]
    facts, units = record["mart_facts"], record["metrics_units"]

    regimes = {}
    later = 0
    for name in ("dependency", "outcome", "release"):
        evidence = by_cell[f"mart-budget-v1/block-m23/{name}"]
        points = evidence["record"]["budget"]
        need(evidence["record"]["mart_facts"] == facts and len(points) == len(evidence["points"]), f"{name} points")
        for point, summary in zip(points, evidence["points"]):
            need(point["regime"] == name and point["legitimate_total"] == 11
                 and summary["limit"] == point["limits"][name]
                 and summary["legitimate_completed"] == point["legitimate_completed"], f"{name} point")
            point["_coverage"] = summary["sweep_coverage_at_first_refusal"]
            for task in point["tasks"]:
                if task["kind"] == "sweep":
                    need(abs(point["_coverage"][task["id"]] - task.get("coverage_at_first_refusal", 0.0)) < 1e-12,
                         f"{name}/{task['id']}: coverage summary differs from the task record")
            for task in point["tasks"]:
                need(task["all_charges_match_independent_count"] and task["all_admissions_match_prediction"]
                     and task["all_refusals_leave_ledger_unchanged"],
                     f"{name}/{task['id']}: charge, prediction or refusal")
                # A legitimate task may have a smaller statement admitted after a refusal;
                # the paper's claim is about sweeps only.
                need(task["kind"] != "sweep" or task["admitted_after_first_refusal"] == 0,
                     f"{name}/{task['id']}: a sweep was admitted something after its first refusal")
                later += task["kind"] == "legitimate" and task["admitted_after_first_refusal"] > 0
        regimes[name] = points

    def tally(points: list[dict]) -> tuple[int, int]:
        admitted = sum(t["admitted"] for p in points for t in p["tasks"])
        refused = sum(t["refused"] for p in points for t in p["tasks"])
        return admitted + refused, refused

    def sweep(point: dict, task_id: str) -> float:
        """Share of the blocks the sweep holds at its first refusal (all of them if never refused)."""
        return point["_coverage"][task_id]

    def legit(point: dict) -> list[dict]:
        return [t for t in point["tasks"] if t["kind"] == "legitimate"]

    def sweeps(point: dict) -> list[dict]:
        found = [t for t in point["tasks"] if t["kind"] == "sweep"]
        need([t["id"] for t in found] == ["SW1", "SW2", "SW3", "SW4"], "sweep tasks")
        return found

    dep, out, rel = regimes["dependency"], regimes["outcome"], regimes["release"]
    top = dep[-1]
    need(top["legitimate_completed"] == 11 and all(t["completed"] for t in top["tasks"]), "ample point")
    needs = {t["id"]: t["need_dependency"] for t in legit(top)}
    need(all(t["charged_total"]["dependency"] == needs[t["id"]] for t in legit(top)), "task needs")
    sw1 = sweeps(top)[0]
    per_block = sw1["charged_total"]["dependency"] // units
    need(sw1["charged_total"]["dependency"] == per_block * units, "one-statement sweep is not a whole number per block")
    five = next(p for p in dep if p["fraction_of_mart_facts"] == 0.05)
    forty = next(p for p in dep if p["fraction_of_mart_facts"] == 0.4)
    narrow = [t for t in legit(five) if t["completed"]]
    broad = sorted((t for t in legit(five) if not t["completed"]), key=lambda t: needs[t["id"]])
    need(len(narrow) == five["legitimate_completed"] and len(broad) == 2, "narrow and broad tasks")
    out_all = next(p for p in out if p["legitimate_completed"] == 11)
    out_costs = sorted(t["charged_total"]["outcome"] for t in legit(out[-1]))
    rel_all_index = next(i for i, p in enumerate(rel) if p["legitimate_completed"] == 11)
    rel_all = rel[rel_all_index]
    need(rel_all_index > 0, "release grid starts at the all-done point")
    largest_release = max(d["charged"]["release"] for t in legit(rel[-1]) for d in t["statements_detail"])
    budget_sent, budget_refused = tally(dep + out)
    release_sent, release_refused = tally(rel)
    x_dep = lambda p: 100 * p["fraction_of_mart_facts"]
    x_rel = lambda p: p["limits"]["release"]
    tasks_pct = lambda p: 100 * p["legitimate_completed"] / 11
    compile_s = statistics.median(by_cell[c]["record"]["phase_seconds"]["compile"] for c in by_cell if "block-m23" in c)
    rss = statistics.median(by_cell[c]["record"]["gateway_rss_after_load_bytes"] for c in by_cell if "block-m23" in c)
    return [
        "% Mart workload: one execution. Every application statement is admitted under",
        "% both grains, equals direct SQL row for row and is charged the independent",
        "% count; negatives N1, N2, N4 refused under both grains, N5 under block grain",
        "% only, N3 admitted. At every budget point every charge equals the independent",
        "% count, every admission matches its prediction, every refusal leaves the",
        "% ledger unchanged and no sweep is admitted anything after its first refusal",
        f"% (legitimate tasks with a smaller statement admitted after a refusal: {later} task-points).",
        "% Broad tasks: " + ", ".join("%s (%s; needs %d)" % (t["id"], t["description"], needs[t["id"]])
                                      for t in broad) + ".",
        f"% Outcome cost of the eleven tasks: {out_costs}; largest Release statement of a task: {largest_release}.",
        rf"\newcommand{{\PMartShapes}}{{{len({s['shape'] for s in a_block['app']})}}}",
        rf"\newcommand{{\PMartCalls}}{{{len({s['call'] for s in a_block['app']})}}}",
        rf"\newcommand{{\PMartStatements}}{{{len(a_block['app'])}}}",
        rf"\newcommand{{\PMartAdmitted}}{{{block['application_admitted']}}}",
        rf"\newcommand{{\PMartNegatives}}{{{len(a_block['negatives'])}}}",
        rf"\newcommand{{\PMartTotalFacts}}{{{num(facts)}}}",
        rf"\newcommand{{\PMartSweepFactsPerBlock}}{{{per_block}}}",
        rf"\newcommand{{\PMartTasks}}{{{len(needs)}}}",
        rf"\newcommand{{\PMartNarrowTasks}}{{{len(narrow)}}}",
        rf"\newcommand{{\PMartNarrowMaxPct}}{{{pct(max(needs[t['id']] for t in narrow) / facts)}}}",
        rf"\newcommand{{\PMartFivePctDone}}{{{five['legitimate_completed']}}}",
        rf"\newcommand{{\PMartFivePctSweepPct}}{{{pct(max(sweep(five, t['id']) for t in sweeps(five)), 0)}}}",
        rf"\newcommand{{\PMartFortyPctSweepPct}}{{{pct(max(sweep(forty, t['id']) for t in sweeps(forty)), 0)}}}",
        rf"\newcommand{{\PMartAllDoneMinPct}}{{{pct(max(needs.values()) / facts)}}}",
        rf"\newcommand{{\PMartOverviewPct}}{{{pct(needs[broad[0]['id']] / facts)}}}",
        rf"\newcommand{{\PMartSweepOutcome}}{{{sw1['charged_total']['outcome']}}}",
        rf"\newcommand{{\PMartCheapestTaskOutcome}}{{{out_costs[0]}}}",
        rf"\newcommand{{\PMartOutcomeAllDone}}{{{out_all['limits']['outcome']}}}",
        rf"\newcommand{{\PMartBudgetPoints}}{{{len(dep) + len(out)}}}",
        rf"\newcommand{{\PMartBudgetStatements}}{{{num(budget_sent)}}}",
        rf"\newcommand{{\PMartDepChecks}}{{{num(budget_sent - budget_refused)}}}",
        rf"\newcommand{{\PMartRefusals}}{{{num(budget_refused)}}}",
        rf"\newcommand{{\PMartCompileS}}{{{num(compile_s, 1)}}}",
        rf"\newcommand{{\PMartGatewayMiB}}{{{num(rss / MIB, 0)}}}",
        rf"\newcommand{{\PCurveTasks}}{{{coords([(x_dep(p), tasks_pct(p)) for p in dep])}}}",
        rf"\newcommand{{\PCurveSweep}}{{{coords([(x_dep(p), 100 * sweep(p, 'SW4')) for p in dep])}}}",
        rf"\newcommand{{\PCurveSweepOne}}{{{coords([(x_dep(p), 100 * sweep(p, 'SW1')) for p in dep])}}}",
        rf"\newcommand{{\PMartReleaseAllDone}}{{{num(rel_all['limits']['release'])}}}",
        rf"\newcommand{{\PMartReleaseValueList}}{{{num(largest_release)}}}",
        rf"\newcommand{{\PMartReleaseBelowDone}}{{{rel[rel_all_index - 1]['legitimate_completed']}}}",
        rf"\newcommand{{\PMartReleaseSweepOne}}{{{pct(sweep(rel_all, 'SW1'), 0)}}}",
        rf"\newcommand{{\PMartReleaseSweepMonth}}{{{pct(sweep(rel_all, 'SW2'))}}}",
        rf"\newcommand{{\PMartReleaseSweepRegion}}{{{pct(sweep(rel_all, 'SW3'))}}}",
        rf"\newcommand{{\PMartReleaseSweepMax}}{{{pct(max(sweep(rel_all, t['id']) for t in sweeps(rel_all)))}}}",
        rf"\newcommand{{\PMartReleaseSweepOneNeeds}}{{{num(sweeps(rel[-1])[0]['charged_total']['release'])}}}",
        rf"\newcommand{{\PMartReleasePoints}}{{{len(rel)}}}",
        rf"\newcommand{{\PMartReleaseRunStatements}}{{{num(release_sent)}}}",
        rf"\newcommand{{\PMartReleaseRunRefusals}}{{{num(release_refused)}}}",
        rf"\newcommand{{\PCurveReleaseTasks}}{{{coords([(x_rel(p), tasks_pct(p)) for p in rel])}}}",
        rf"\newcommand{{\PCurveReleaseSweep}}{{{coords([(x_rel(p), 100 * sweep(p, 'SW4')) for p in rel])}}}",
        rf"\newcommand{{\PCurveReleaseSweepOne}}{{{coords([(x_rel(p), 100 * sweep(p, 'SW1')) for p in rel])}}}",
    ]

# ---------------------------------------------------------------- mutation
ORIGINAL_ORACLES = {"rq1", "rq2", "rq3", "rq3pg", "generated", "campaign"}
ADDED_ORACLES = {"v5settle", "v5derive", "nfident"}
V5_PATH_FILES = {"internal/gateway/ordinal_derivation.go", "internal/control/ordinal_exposure_v5.go",
                 "internal/control/ordinal_exposure.go", "internal/control/budget.go"}
MUTATION_ROWS = (("DepOmit", ("dep-omit",)), ("DepOver", ("dep-over",)), ("ResultId", ("result-id",)),
                 ("Outcome", ("outcome",)), ("NormalForm", ("normal-form",)), ("Ledger", ("ledger",)),
                 ("Repr", ("representation",)), ("Other", ("grouping-null", "pagination")))


def mutation(data: dict) -> list[str]:
    rows = non_profile_rows(data, "mutation")
    need(len(rows) == 1, f"mutation samples: {len(rows)}")
    evidence = rows[0]["mutation_verification"]
    report = evidence["report"]
    suites = {s["id"]: s for s in report["suites"]}
    oracles = {i for i, s in suites.items() if s["oracle"]}
    need(oracles == ORIGINAL_ORACLES | ADDED_ORACLES and set(suites) - oracles == {"unit"}, f"suites: {sorted(suites)}")
    need(report["control"]["status"] == "control_passed"
         and all(s["verdict"] == "passed" for s in report["control"]["suites"]), "the unmutated control did not pass")
    mutants = report["mutants"]
    need(len(mutants) == evidence["mutants"] == len({m["id"] for m in mutants}), "mutant count")
    need(all(m["applied_verified"] and m["reverted_verified"] for m in mutants), "a patch was not applied or reverted")
    known = {c for _, cats in MUTATION_ROWS for c in cats}
    need({m["category"] for m in mutants} == known, "mutant categories")

    def killed(m: dict) -> set[str]:
        return {s["suite"] for s in m["suites"] if s["verdict"] == "killed"}

    def counts(selected: list[dict]) -> tuple[int, int, int]:
        return (len(selected), sum(bool(killed(m) & ORIGINAL_ORACLES) for m in selected),
                sum(bool(killed(m) & oracles) for m in selected))

    total = counts(mutants)
    v5 = counts([m for m in mutants if m["file"] in V5_PATH_FILES])
    uncaught = sum(not killed(m) for m in mutants)
    need(total[2] == evidence["status_counts"].get("killed_by_oracle", 0), "oracle kills disagree with status_counts")
    lines = [
        "% Mutation study: one execution of every suite against every mutant, after a",
        "% passing unmutated control. before = killed by an original oracle suite",
        f"% ({', '.join(sorted(ORIGINAL_ORACLES))}); after = by any oracle suite (adds",
        f"% {', '.join(sorted(ADDED_ORACLES))}). Unit tests of the mutated package are not an oracle.",
        f"% Mutants caught by no test at all: {uncaught}; by unit tests only: {total[0] - total[2] - uncaught}.",
        rf"\newcommand{{\PMutants}}{{{total[0]}}}",
        rf"\newcommand{{\PMutBefore}}{{{total[1]}}}",
        rf"\newcommand{{\PMutAfter}}{{{total[2]}}}",
        rf"\newcommand{{\PMutVFiveTotal}}{{{v5[0]}}}",
        rf"\newcommand{{\PMutVFiveBefore}}{{{v5[1]}}}",
        rf"\newcommand{{\PMutVFiveAfter}}{{{v5[2]}}}",
        rf"\newcommand{{\SealedMutUncaught}}{{{uncaught}}}",
    ]
    for name, cats in MUTATION_ROWS:
        n, before, after = counts([m for m in mutants if m["category"] in cats])
        lines.append(rf"\newcommand{{\PMut{name}}}{{{n} & {before} & {after}}}")
    return lines

# ------------------------------------------------- host and committed results
def host(data: dict) -> list[str]:
    rows = non_profile_rows(data, "grain")
    cpus = one({r["grain_verification"]["record"]["host"]["cpus"] for r in rows}, "host cpus")
    meminfo = one({r["grain_verification"]["record"]["host"]["meminfo_total"] for r in rows}, "host memory")
    kib = int(meminfo.split()[1])
    need(meminfo.split()[0] == "MemTotal:" and meminfo.split()[2] == "kB", f"meminfo: {meminfo}")
    informed = [s["informed_adversary_verification"] for s in data["by_experiment"]["adversary"]
                if s.get("informed_adversary_verification")]
    width = one({e["domain_hi"] - e["domain_lo"] for e in informed}, "secret domain")
    bits = width.bit_length() - 1
    need(1 << bits == width, "secret domain is not a power of two")
    return [
        "% Host as the grain records saw it (MemTotal of the WSL2 guest); secret width",
        "% of the adversary experiments = log2 of the probed domain.",
        rf"\newcommand{{\PHostThreads}}{{{cpus}}}",
        rf"\newcommand{{\PHostMemGiB}}{{{num(kib / 2 ** 20, 0)}}}",
        rf"\newcommand{{\PAdvSecretBits}}{{{bits}}}",
    ]


def generated_plans(data: dict) -> list[str]:
    path = ROOT / "evaluation" / "generatedalgebra" / "results-v5-count-star-witness.json"
    result = json.loads(path.read_text(encoding="utf-8"))
    coverage = result["coverage"]
    need(result["mismatches"] == 0 and result["hash_mismatches"] == 0, "generated-plan result has mismatches")
    return [
        "% Committed result file evaluation/generatedalgebra/results-v5-count-star-witness.json",
        f"% ({result['plans']} plans over {result['fixtures']} fixtures); not part of the sealed campaign.",
        rf"\newcommand{{\PGenCountStarPlans}}{{{num(result['count_star_witness_plans'])}}}",
        rf"\newcommand{{\PGenCountStarFacts}}{{{num(result['count_star_witness_facts'])}}}",
        rf"\newcommand{{\PGenJoinPlans}}{{{num(coverage['join'])}}}",
        rf"\newcommand{{\PGenHavingPlans}}{{{num(coverage['having'])}}}",
        rf"\newcommand{{\PGenPagePlans}}{{{num(coverage['page'])}}}",
        rf"\newcommand{{\PGenDerivedPlans}}{{{num(coverage['derived'])}}}",
    ]


SECTIONS = (
    ("rule C", rule_c),
    ("fixed floor plus per-fact cost", floor_fit),
    ("counter arms", counter),
    ("throughput", throughput),
    ("naive ledger", naive),
    ("adversary", adversary),
    ("grain", grain),
    ("mart workload", martload),
    ("mutation", mutation),
    ("host and secret width", host),
    ("generated plans (committed result)", generated_plans),
)


def render() -> str:
    data = load()
    campaign = data["campaign"]
    lines = [
        "% Generated by paper/pvldb/generate_sealed_evidence.py. Do not edit.",
        f"% Campaign {campaign['id']} at {campaign['submission_commit'][:12]},",
        f"% campaign-evidence sha256 {campaign['campaign_evidence_sha256']}.",
        f"% {data['records']} deployment records read through the digest-checking loader.",
    ]
    for title, section in SECTIONS:
        lines += ["", f"% ---- {title}"] + section(data)
    return "\n".join(lines) + "\n"


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true", help="fail if the committed file differs")
    args = parser.parse_args()
    text = render()
    if args.check:
        if not OUT.exists() or OUT.read_text(encoding="utf-8") != text:
            print("sealed.tex is stale", file=sys.stderr)
            return 1
        return 0
    OUT.parent.mkdir(parents=True, exist_ok=True)
    OUT.write_text(text, encoding="utf-8")
    print(f"wrote {OUT.relative_to(ROOT)} ({text.count(chr(10))} lines)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
