# PVLDB version of the FactGate manuscript

This directory holds the PVLDB Vol. 20 (VLDB 2027) submission version of the
FactGate manuscript on the official PVLDB template (`acmart` `sigconf, nonacm` plus
`pvldb.sty`). It began as a format port of `paper/tkde/main.tex`; since the
restructuring of 2026-12-01 (last entry below) it no longer follows that file section
by section. The deviations are listed below in the order they were made.

## Shared with paper/tkde (never copied here)

- Sealed numbers of the v1.14 experiments: `generated/sealed.tex`, written by
  `generate_sealed_evidence.py` (both in this directory); see the last entry below.
- Provisional numbers: `provisional.tex` (this directory) defines every number no
  generator produces, each with its source document and evidence class.
- Evidence macros: `main.tex` inputs `../tkde/generated/evidence.tex` and `p10.tex`
  (`kb.tex` is no longer input since the Knowledge Products material was removed). `compile.sh` regenerates them in `paper/tkde` with
  `python3 generate_evidence.py --evidence-mode draft|final`, exactly as the TKDE build does.
- Bibliography: `\bibliography{../tkde/references}`; the style is
  `ACM-Reference-Format.bst` from the template. The `@IEEEtranBSTCTL` control entry
  in that file is never cited here and does not reach the bibliography.
- Supplement: the companion technical report stays in `paper/tkde/supplement.tex` and is
  built there (`latexmk supplement.tex` in `paper/tkde`). PVLDB counts appendices toward
  the page limit, so it is distributed with the artifact rather than appended to this
  paper. Since 2026-12-02 it follows this paper, not the TKDE file (last entry below).

## Template provenance

`acmart.cls` (v2.19), `pvldb.sty` and `ACM-Reference-Format.bst` are byte-for-byte
copies from https://github.com/vldbproceedings/VLDB-Template at commit
39c95f5c6fcbe652a83be24e4eff8f2134cd3fbc; see `TEMPLATE-SOURCE.md` for the sha256
values. Do not edit them.

## Build

    make paper-pvldb            # draft evidence validation
    ./paper/pvldb/build-container.sh final

`build-container.sh` builds the `taskgate-pvldb-paper:local` image (override with
`TASKGATE_PVLDB_PAPER_IMAGE`) from `paper/pvldb/Dockerfile`, which is the TKDE
Dockerfile plus `texlive-fonts-extra` (Libertine, newtxmath, zi4 for acmart) and
`texlive-plain-generic` (`binhex.tex`, which newtxmath inputs), and runs `compile.sh`
in it. The output is `paper/pvldb/main.pdf` (untracked).

## Page limit

PVLDB research papers are limited to 12 pages excluding references; appendices
count toward the 12 pages. Check the page on which the references start in the
built PDF before every submission.

## Deviations from paper/tkde/main.tex

- Preamble: `acmart` `[sigconf, nonacm]` + `pvldb` instead of IEEEtran; `cite`,
  `hyperref`, `microtype`, `fontenc` and `amsthm` are not loaded (acmart loads
  hyperref, microtype, fontenc and amsthm itself, and uses natbib in place of
  `cite`); `amssymb` is not loaded because acmart's newtxmath already provides
  the AMS symbols and a later amssymb stops with "Command \Bbbk already defined";
  `\lbag`, `\rbag`, `\llbracket`, `\rrbracket` use `\renewcommand` because
  newtxmath already defines them (same definitions as the TKDE file); the TKDE
  `[expansion=false]` microtype option is not carried over (acmart's default
  microtype settings apply); the IEEEtran shims (`\IEEEPARstart`, `IEEEkeywords`,
  `\bstctlcite`, `\IEEEcompsocitemizethanks`, `\date{}`) are removed.
- Theorem environments: acmart defines theorem, proposition and definition (one
  shared counter, numbered within section); only `property` is declared here.
- Front matter: short title for the PVLDB Reference Format block, acmart author
  block, keywords via `\keywords`, `\vldbtopmatter` after `\maketitle`.
- Introduction: `\IEEEPARstart{D}{atabase}` becomes plain `Database`.
- Two added sentences explain that "the supplement" is the companion technical
  report (first mention in Section 2.1; Reproducibility Boundary).
- Bibliography style `ACM-Reference-Format` instead of `IEEEtran`.
- Wording changes made here only (2026-11-15, not carried back to the TKDE file):
  Section 9.1 states that latency is multi-second only in the cells over a million
  Facts, in place of "multi-second latency thus suits batch"; Section 5.1 adds that
  under a daily publication cadence re-accounting of unchanged content is the common
  case; Section 10 states the applicability envelope in Catalog-declared entities, and
  discloses the requester self-confirmation Catalog option that no evaluation enables.
- Readability pass made here only (2026-12-01, not carried back to the TKDE file):
  39 sentence-level rewordings that change no content. They remove the personified
  "asks" framing of Sections 1 and 2.1, every em-dash aside (commas, parentheses or
  semicolons instead), the "X, not Y" tags that were rhetorical rather than scope
  limits (the scope-limiting ones stay), and aphoristic closers in Sections 3, 5, 9.1
  and 9.2 ("ranks nothing", "Settlement is not where exactness is paid", "replay buys
  database silence ... not time"); the second copy of the human-approval sentence in
  Section 5.1 is folded into its consequence; spelling is unified to "equijoin" and
  "pre-registered", and "this article" becomes "this paper". The abstract is
  untouched. `paper/tkde/check-rewording-invariants.py` reports INVARIANTS OK against
  the previous text (evidence macros, citation keys, labels and references, `\code`
  spans, inline math and literal numbers identical), the build keeps the Conclusion
  at the top of page 12 with the references starting on that page, and the overfull
  boxes stay at six, none wider than 5 pt.
- Author block (2026-12-01): Jiayun Xu (China Telecom Global Limited) added as the
  fourth of five authors, after Ronghua Huang and before the corresponding author;
  the affiliation is taken from the e-mail domain and falls under the same
  `TODO(author)` confirmation as the other names. The TKDE file is not changed.
- Knowledge Products removed (2026-12-01, author decision: the paper is positioned as
  a database paper; the retrieval material is kept for later work and stays in the
  TKDE file and the supplement for now). Removed here: the section itself, the last
  sentence of the abstract and "reporting relations and document collections alike",
  contribution (6) (the list is now five), the text-search and pgvector sentences of
  System Realization, the Knowledge Products paragraph of Limitations, the two
  knowledge-product Zenodo DOIs, and the `kb.tex` input. The introduction's
  policy-library example becomes a reporting-mart example. The build is 12 pages with
  the Conclusion and the references starting on page 11.
- Corrections after the 2026-12-01 independent review (this file only; the review is
  outside the repository):
  abstract states the TPC-H and SSB admission counts next to the held-out rate, calls
  the campaign "deterministic replays ... over 172 frozen cells", and drops "exact at
  10^7 facts" (the sealed Scale profile ends near 10^6; the 10^7 figure is a retained
  pilot); Section 1 states that each epoch and each approved root starts a fresh
  budget; Section 3 names the unexercised extraction pattern, limits the
  floor(B_O/2) cap to the bisection probe shape, counts the channels as two counter
  channels plus timing, and writes the per-Fact range in ascending order; Section 5.2
  no longer lists B_Q among resource guards (Section 4.3 calls it an exposure
  parameter); Section 9.1 explains the 58 Baseline cells (the table omits the
  normalized-rewrite replay mode), names the 36 deployment-free cells Outcome
  Merkle-radix cells, discloses the two failed warmup executions of that stage, says
  the SF labels are not TPC-H scale factors, replaces two cost statements the table
  did not support (cost also depends on operator shape; fixed floor in the smallest
  cells), and states the comparison object of "replay saves no time"; Section 9.2 says
  what happened after the first refusal; "archived V4 run" becomes "earlier archived
  run"; the short title is dropped so the PVLDB Reference Format carries the full
  title. The reference that listed author "Anonymous" (arXiv:2608.27646) now names
  its authors in `paper/tkde/references.bib`. Section 10 no longer lists BETWEEN/LIKE
  among the first rejections of the held-out statements: LIKE is admitted (q10 and q34
  lower), no held-out statement uses BETWEEN, and the two FILTER_PREDICATE_UNSUPPORTED
  rejections (q12, q36) are a scalar function in a filter. The wording came from a
  label in `paper/tkde/generate_evidence.py` written for a different workload.
- Probing bound corrected (2026-12-01). Section 3 no longer says recovery "is capped at
  floor(B_O/2) bits under owner-derived tiers". A refusal is charged to B_Q only and
  the settled response returns the counters, so an agent can drain one dimension with
  secret-independent queries and make the refusal data-dependent. The text now gives
  the bound log2 sum_{j<=S} C(Q,j) (Q = summed B_Q over the task tree, S <= B_O settled
  novel probes), keeps the executed study as the data-independent case, and reports
  one simulated figure (9 of 11 bits under the tightened tier) marked as not yet
  executed against the gateway. Section 4.3 states the consequence for the Probing
  bound. Source: evaluation/finalv5adversary (informed strategy, commit d837f737);
  semantics confirmed by code reading, live execution is experiment E6 of the next
  campaign. Not built yet after this edit (the build image was not started while a
  timed pilot was running); the page count has to be rechecked.
- Line-break hints only, no wording change, for the narrower ACM columns: the
  settlement pipeline in Section 1 is split into one `\code{}` per stage so it can
  wrap; `\allowbreak` after the slashes in O6 and after the commas of the admitted
  aggregate set in Section 3; the three Zenodo DOIs in the Reproducibility Boundary go
  through `\doibreak` (same font, breakable at `/` and `.`); the settlement-discipline
  paragraph, the Outcome atomization paragraph and Definition 3.5 are set `\sloppy`
  (long inline math). After these, the build log reports no overfull box wider than
  5 pt (the TKDE build has two).
- Restructuring for the v1.14 campaign (2026-12-01). Positioning, contents, and
  numbers changed; the text is written so that only macro values change when the v1.14
  sealed campaign finishes.
  - Positioning: the paper is about task-level cumulative release accounting for
    pre-aggregated reporting Products, a compliance-accounting and quota mechanism. One
    claim, worded identically in the abstract, Section 1 and the Conclusion: within one
    approved root family and one publication epoch, no governed result becomes available
    before atomic settlement, and at most the approved number of distinct declared facts
    of each kind is released, whatever the admitted sequence. Section 1 states what this
    is not (inference bound, privacy guarantee, extraction resistance), that each epoch
    and each separately approved root starts a fresh budget, and that approval is human
    and manual. The motivating example is the reporting-mart assistant of Section 6.
  - New structure: 1 Introduction; 2 Related Work; 3 Accounting Model (goal and trust,
    facts, evaluation rules with E-Select/E-Join/E-Group, a worked example carried into
    Sections 3.5 and 4.2, conservation with proof sketches, the normal-form theorem
    demoted to Lemma 3.2 with a "by construction / proved / empirical" paragraph, 3.5
    Declared Accounting Grain with the grain-homomorphism lemma); 4 Online Accounting
    (ordinals, the companion-statement construction with the example, settlement,
    the probing bound with a proof sketch and the B_Q calibration rule); 5 Delegation
    and Budgets (shortened; delegation is no longer a separate contribution); 6 Case
    Study: A Reporting Mart (new); 7 System and Assurance (shortened); 8 Evaluation
    around Q1-Q5; 9 Limitations (grown); 10 Conclusion.
  - Removed: the RLS and ProvSQL evaluation paragraphs and the RLS trace figure (one
    sentence each remains, in Q2 and Q1); the long adversary paragraph of Section 3
    (moved to Section 4.4 and Q5); the Merkle-radix proposition and the Outcome-radix
    detail (the Merkle-radix Outcome set is described in one sentence, partitioned by hash
    prefix); the TLA+ detail beyond one sentence; Definition-style restatements of
    exactness and of the exposure effect; the agent study; the 9,393-sample and
    172-cell headline counts from the abstract.
  - Corrected: the witness is described as the homomorphic image of N[X] in the
    componentwise (max,+) semiring, a strict coarsening of how-provenance, instead of
    "how-provenance [22]"; the grouped COUNT(*) witness is stated as the V5 derivation
    defines it (member rows' row facts; group-key cells enter Dependency through row
    support), with the retired V2 algebra's difference (365 of 5,000 generated plans,
    1,421 of 55,801 Result facts, identical Dependency) from
    `evaluation/generatedalgebra/results-v5-count-star-witness.json`; the assurance
    sentence on the randomized root-family test now says it exercised the V4 path and
    that a V5 settlement property test exists.
  - Self-containedness: "supplement" no longer occurs; one sentence points to the
    companion technical report for the remaining rules, proofs and per-cell tables.
  - Numbers: every number is a macro. Sealed v1.13 macros are kept where v1.14 keeps the
    experiment. Everything new is in `provisional.tex` (pilot, simulated,
    code-derived, deployment observation), marked with a dagger and announced by a
    first-page banner; `\provisionalmarksfalse` removes both. Results that do not exist
    yet are `\pending` (bold "[pending]" in the PDF): executed Release-budget sweep,
    end-to-end mutants, live informed adversary, sealed throughput, sealed baseline arms,
    sealed naive-ledger pairing, Baseline rerun on the new host. The fixed-floor fit
    (49 ms + 2.2 us per Dependency fact, R^2 0.99 over the 11 projection cells) is
    computed from the sealed Table 1 medians for this draft and is marked as such.
  - Bibliography: five verified entries added to `paper/tkde/references.bib`
    (kaushik2011auditing, fabbri2013select, lunt1989aggregation,
    brewer1989chinese, zhang2023dprovdbpacmmod; glavic2009perm was already present and is now cited); the existing arXiv entry
    zhang2023dprovdb is left for the TKDE build. Titles, authors, venues, pages and DOIs
    were checked against Crossref records or the publisher/DBLP listing found by web
    search; Brewer-Nash pages come from the paper's own first page and it carries no DOI.
  - Not changed: `paper/tkde/main.tex`, the supplement, the generated evidence files.
- Technical report synchronized with this paper (2026-12-02; `paper/tkde/supplement.tex`).
  Knowledge Products removed (one section with twelve subsections and five tables; the
  `kb.tex` input). Form: a plain article titled as this paper with the subtitle
  "Technical Report: Complete Rules, Proofs, Protocols, and Tables", the five authors of
  this file, its own bibliography from the shared `references.bib`, and the provisional
  layer of this directory (`\input{../pvldb/provisional.tex}`, same dagger switch). Every
  reference to the old main text now names this paper's sections, Eq. (1), Proposition
  3.1, Lemmas 3.2 and 3.3, Property 1, Proposition 4.1 and Tables 1-6; the evidence
  pipeline's RQ1-RQ5 groups are mapped to Q1-Q5. Statements aligned with this paper: the
  probing bound (floor(B_O/2) is the data-independent case only; B_Q has its own
  calibration row), the grouped COUNT(*) witness and the V2 difference, the provenance
  position, the V4 versus V5 settlement tests, proved versus tested, the LIKE/BETWEEN
  label of the development set, replay and cost wording. Added: the declared grain in
  full (definitions, Lemma 3.3 with proof, four corollaries, the Result-identity remark,
  the block-grain companion, fail-closed rules F1-F4 and their status), the probing bound
  in full form with proof, an evidence-class section that says once that sealed numbers
  are from the v1.13 campaign on the previous host and will be replaced, and the
  protocols of the v1.14 experiments (grain, martload, mutation, informed adversary with
  A1-A8, counter arms with legitimate tasks, naive-ledger pairing, throughput) written
  from `evaluation/final-v5-wsl2/contracts/AMENDMENT-v1.14.md` and the tools it names.
  `provisional.tex` gains six code-derived macros used only by the report (campaign
  shape, legitimate-task expectation table). The sealed tables are unchanged.
- Corrections from the technical-report sync (2026-12-02, each re-checked against code
  or the algebra): the grouped COUNT(*) witness is the member rows' full row witnesses
  without the group keys (`evaluation/generatedalgebra/reference.go`, memberWitness);
  the (max,+) image semiring has a bottom element; Proposition 4.1 now bounds the
  transcript by log2 N(Q,S) + S log2 M and gives the N(Q,S) pattern count only for
  strategies that branch on admit/refuse (replays do not branch), restricts the
  "min(Q,S)" reading to one-bit threshold answers, and counts charges as
  sum_X log2(B_X+1); Section 8.5 calls the 126-bit default-route figure the
  refusal-channel term; Section 8.4 lists the held-out rejection reasons of the
  held-out reason table (the outer-join and LIMIT-over-join reasons were
  development-set); Table 6 has an Owner-wide row and an Owner (frozen) row with a
  `\pending` informed figure (`\PAdvOwnerFrozenInformed`); Section 8.3 says CONFLICT
  follows sixteen failed attempts of the root-head compare-and-swap
  (`internal/control/ordinal_exposure_v5.go`, `result.go`); the development-set label
  "BETWEEN / LIKE predicate" is "BETWEEN predicate" in `generate_evidence.py` and in the
  committed `generated/evidence.tex` (one string, generator not run); the case study is
  "a large service operator", not "a telecom operator". Numbering unchanged; 11 pages,
  references start on page 10.
- E6 live pilot (2026-12-02, WP-E6FIX): Section 8.5 and Table 6 report the informed
  adversary simulated and live (pilot, one sample per cell, k = 1 and 2) for owner-wide,
  tightened, drain and tight-B_Q, each next to its simulated prediction; the frozen owner
  row carries its simulated value (6) and a `\pending` live figure; the default-route
  numbers stay simulated. A1-A8: seven confirmed live, one corrected (the department page
  must select its ordering column and charges its department cells to Dependency).
  Section 4.4 states that a refused attempt also counts its visible rows against the row
  budget and leaves the root ledger unchanged. The technical report's E6 protocol says
  the same (five tiers, ten cells, corrected A2, terminal failures) and no longer uses the
  undefined `\PMartReleaseSweep`. Numbering unchanged; 11 pages.
- Sealed v1.14 numbers (2026-12-09). The sealed campaign `formal-v114-publication-02`
  (commit `d1f98091`, 63 deployments, 253 cells) replaces the provisional layer wherever
  it measured the experiment.
  - `generate_sealed_evidence.py` (this directory) reads the campaign named by
    `evaluation/final-v5-wsl2/publication-evidence-v1.json` through the digest-checking
    loaders of `paper/tkde/final_v5_publication_evidence.py` and writes
    `generated/sealed.tex` (tracked, like the TKDE generated files). It is a separate
    generator because `paper/tkde/generate_evidence.py` is a measured path of the
    v5-outcome chain. It covers: rule C counts, the fixed-floor fit, the counter arms and
    the twelve audit statements, throughput, the naive-ledger pairing, the adversary
    cells, the grain arms, the mart workload and budget grids, the mutation study, host
    threads and memory, and the generated-plan counts of the committed result file. Run
    `python3 paper/pvldb/generate_sealed_evidence.py` (`--check` to compare only); it
    needs the campaign's raw tree under `evaluation/final-v5-wsl2/raw/`.
  - `provisional.tex` keeps only what the campaign did not measure (49 macros): the
    row-grain arms at 12 and 23 months, the 28.9% Dependency point of the mart, the
    accounting-off ablation, the ProvSQL base-tuple check, the pre-suite survivor count
    and the sizes of the added oracle suites (pilot); the default route and plain
    bisection under two tiers (simulated); tier budgets and product caps
    (code-derived); the deployment observations; and the archive file count and DOI,
    which the author fills after the upload. These keep their dagger; the first-page
    banner is gone, and the Protocol and Evidence paragraphs say what the dagger means.
  - Text changed with the numbers: Table 2 and Q2 (both counters release the whole
    18-fact universe, the set budgets stop at 12; the naive ledger is the faster one on
    the Outcome set at 10^4 facts; the twelve audit statements are reported and the
    legitimate-work question is referred to the case study); Table 3 (throughput with
    p95 and CONFLICT counts); Q3 fit (floor 154 ms); Q5 (plain bisection and the informed
    adversary are sealed, 9 samples per cell, every sample matching the simulation);
    Limitations (the Release-budget regime is executed; the informed adversary is not a
    single-sample pilot). The technical report follows (`paper/tkde/supplement.tex`).
  - The build is 11 pages with no overfull box (author block set two per row).
  - Author decisions of 2026-12-09: the five names, affiliations and e-mail addresses
    are confirmed; the paper does not mention the discarded first launch
    `formal-v114-publication-01`; the Knowledge Product stays out of this paper.
  - 2026-12-09, later: the final-mode evidence gate passed (V5 tests, DSN suite and
    Compose gate at 38a2e5d3; evidence committed in d97b8862). The public repository
    receives a cleaned snapshot branch `pvldb` without history (first commit 78764f585d36), not the
    private history; Section 8 names that commit.
  - 2026-12-09, evening: the author published the archive of this campaign as version 4
    of the evidence record (DOI 10.5281/zenodo.25001909, 178 files; record in
    `evaluation/final-v5-wsl2/raw-evidence-deposit-v114.json`). Section 8 carries the file
    count and the DOI; no placeholder is left. The Conclusion ends with a future-work
    paragraph on enterprise documents (author decision of the same day); the two earlier
    document-run DOIs are named in Section 8.
  - Nothing is open on the manuscript. Submission is the author's step.
