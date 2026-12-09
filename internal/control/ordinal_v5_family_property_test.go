package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"sync"
	"testing"
	"time"

	"taskbound.local/agent-data-gateway/internal/exposure"
	"taskbound.local/agent-data-gateway/internal/ordinal"
	"taskbound.local/agent-data-gateway/internal/testpostgres"
)

// V5 settlement oracle (E4b).
//
// TestOrdinalRootFamilyRandomSequencesConserveExactNovelty drives the V4
// ledger only (its observations carry ProfileV4). This test is its V5
// counterpart: it settles through FinalizeOrdinalQueryMeasuredWithReceipt, the
// entry point the Gateway uses, so every step runs settleV5ExposureMeasuredTx
// (and, for a share of exact replays, the committed-observation reference path
// settleV5ObservationRefMeasuredTx). Observations carry random Release and
// Dependency bitmaps and a V5 Outcome set: predicate atoms drawn from a small
// shared pool (so atoms recur across different queries), exactly one
// composite per settled query, empty results (no rows, empty Release and
// Dependency, composite still present) and exact replays of earlier queries.
//
// The oracle is v5FamilyModel: three plain Go string sets keyed by the test's
// own fact names (segment#ordinal, atom:<field><op><literal>,
// composite:<template>). It shares no code with the settlement under test
// (no bitmaps, no radix sets, no hashes). After every step it checks:
//
//  1. each root head counter equals the size of the union of exactly the
//     admitted effects in that dimension;
//  2. an admitted sequential step is charged, per dimension, exactly its set
//     difference against the union of the same dimension (and the atom part of
//     the Outcome charge exactly the novel atoms); a replay is charged zero in
//     all three dimensions;
//  3. a sequential step is refused iff some dimension it adds to would exceed
//     the root's or the settling task's ceiling; a refusal leaves the root head
//     unchanged and costs only the settling task's request budget (one query);
//  4. the head never exceeds the root ceiling.
//
// Concurrent bursts are checked by 1 and 4 only (see the V4 test for why a
// refusal inside a burst is not re-judged).
func TestV5RootFamilyRandomSequencesConserveExactNovelty(t *testing.T) {
	store := openTestStore(t, testpostgres.SchemaDSN(t), testCipher(t, 71))
	const ordinalsPerSegment = 24
	publishOrdinalTestDictionaryWithCount(t, store, ordinalsPerSegment)
	expires := time.Now().UTC().Add(time.Hour)
	ctx := context.Background()

	const seeds = 16
	stats := map[string]int{}
	for seed := int64(1); seed <= seeds; seed++ {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			random := rand.New(rand.NewSource(1000 + seed))
			limits := ExposureLimits{
				ReleaseFacts:   int64(6 + random.Intn(30)),
				InfluenceFacts: int64(8 + random.Intn(48)),
				OutcomeFacts:   int64(6 + random.Intn(18)),
			}
			rootID := fmt.Sprintf("task_v5_family_%d_root", seed)
			createAwaitingApprovalTask(t, store, rootID, expires)
			approveV5FamilyTask(t, store, rootID, expires, limits)
			tasks := []string{rootID}
			taskLimits := map[string]ExposureLimits{rootID: limits}
			for child := 0; child < 1+random.Intn(5); child++ {
				parent := tasks[random.Intn(len(tasks))]
				parentLimits := taskLimits[parent]
				childLimits := ExposureLimits{
					ReleaseFacts:   1 + random.Int63n(parentLimits.ReleaseFacts),
					InfluenceFacts: 1 + random.Int63n(parentLimits.InfluenceFacts),
					OutcomeFacts:   1 + random.Int63n(parentLimits.OutcomeFacts),
				}
				childID := fmt.Sprintf("task_v5_family_%d_child_%d", seed, child)
				parentTask, err := store.GetTask(ctx, parent)
				if err != nil {
					t.Fatal(err)
				}
				if err := store.CreateTask(ctx, Task{ID: childID, PrincipalID: parentTask.PrincipalID,
					Objective: "delegated V5 analysis", State: TaskAwaitingApproval, CatalogVersion: parentTask.CatalogVersion,
					RequestContext: []byte(`{}`), ParentTaskID: parent, ExpiresAt: &expires}); err != nil {
					t.Fatal(err)
				}
				approveV5FamilyTask(t, store, childID, expires, childLimits)
				tasks = append(tasks, childID)
				taskLimits[childID] = childLimits
			}
			remaining := make(map[string]int, len(tasks))
			for _, task := range tasks {
				remaining[task] = 10
			}

			generator := newV5FamilyGenerator(t, random, seed, ordinalsPerSegment)
			model := newV5FamilyModel()
			queryCounter := 0
			for round := 0; round < 24; round++ {
				var eligible []string
				for _, task := range tasks {
					if remaining[task] > 0 {
						eligible = append(eligible, task)
					}
				}
				if len(eligible) == 0 {
					break
				}
				random.Shuffle(len(eligible), func(i, j int) { eligible[i], eligible[j] = eligible[j], eligible[i] })
				concurrent := random.Intn(3) == 0 && len(eligible) > 1
				width := 1
				if concurrent {
					width = 2 + random.Intn(min(3, len(eligible)-1))
				}
				batch := make([]v5FamilyStep, 0, width)
				for _, task := range eligible[:width] {
					queryCounter++
					remaining[task]--
					queryID := fmt.Sprintf("query_v5_family_%d_%03d", seed, queryCounter)
					step := generator.next(task, queryID)
					// The Gateway reserves the exact Outcome cardinality it computed
					// before execution (atoms plus one composite).
					reserveV5FamilyQuery(t, store, task, queryID, int64(len(step.outcome)))
					batch = append(batch, step)
				}

				if !concurrent {
					step := batch[0]
					expected := model.novelty(step)
					fits := model.fits(step, taskLimits[step.taskID])
					headBefore := v5FamilyHead(t, store, rootID)
					budgetsBefore := v5FamilyBudgets(t, store, tasks)
					err := settleV5FamilyStep(ctx, store, step, model)
					stats["steps"]++
					switch {
					case err == nil && fits:
						model.commit(step)
						charge, chargeErr := store.GetExposureCharge(ctx, step.queryID)
						if chargeErr != nil {
							t.Fatal(chargeErr)
						}
						got := ExposureLimits{ReleaseFacts: charge.ChargedReleaseFacts,
							InfluenceFacts: charge.ChargedInfluenceFacts, OutcomeFacts: charge.ChargedOutcomeFacts}
						if got != expected.ExposureLimits {
							t.Fatalf("seed %d %s (%s): charged %+v, model novelty %+v", seed, step.queryID, step.kind, got, expected.ExposureLimits)
						}
						if !step.viaReference && charge.ChargedPredicateAtomCount != expected.atoms {
							t.Fatalf("seed %d %s (%s): charged atoms %d, model %d", seed, step.queryID, step.kind,
								charge.ChargedPredicateAtomCount, expected.atoms)
						}
						headAfter := v5FamilyHead(t, store, rootID)
						delta := ExposureLimits{ReleaseFacts: headAfter.Used.ReleaseFacts - headBefore.Used.ReleaseFacts,
							InfluenceFacts: headAfter.Used.InfluenceFacts - headBefore.Used.InfluenceFacts,
							OutcomeFacts:   headAfter.Used.OutcomeFacts - headBefore.Used.OutcomeFacts}
						if delta != expected.ExposureLimits {
							t.Fatalf("seed %d %s: head moved by %+v, model novelty %+v", seed, step.queryID, delta, expected.ExposureLimits)
						}
						if step.replay && expected.ExposureLimits != (ExposureLimits{}) {
							t.Fatalf("seed %d %s: model charges a replay %+v", seed, step.queryID, expected.ExposureLimits)
						}
						stats["admitted_"+step.kind]++
					case errors.Is(err, ErrExposureBudgetExhausted) && !fits:
						if _, failErr := store.FailBudget(ctx, BudgetSettlement{QueryID: step.queryID,
							ErrorCode: "EXPOSURE_BUDGET_EXHAUSTED"}); failErr != nil {
							t.Fatalf("fail refused %s: %v", step.queryID, failErr)
						}
						headAfter := v5FamilyHead(t, store, rootID)
						if headAfter.Used != headBefore.Used || headAfter.RootEpoch != headBefore.RootEpoch {
							t.Fatalf("seed %d %s: refusal moved the root head %+v -> %+v", seed, step.queryID, headBefore, headAfter)
						}
						budgetsAfter := v5FamilyBudgets(t, store, tasks)
						for _, task := range tasks {
							want := budgetsBefore[task]
							if task == step.taskID {
								want.UsedQueries++
								want.ReservedQueries--
								want.ReservedRows -= 3
								want.ReservedDBMS -= 10
							}
							if budgetsAfter[task] != want {
								t.Fatalf("seed %d %s: refusal budget of %s %+v, want %+v", seed, step.queryID, task, budgetsAfter[task], want)
							}
						}
						stats["refused"]++
					default:
						t.Fatalf("seed %d %s (%s): err=%v fits=%v novelty=%+v union=%+v task limits=%+v",
							seed, step.queryID, step.kind, err, fits, expected, model.used(), taskLimits[step.taskID])
					}
				} else {
					results := make([]error, len(batch))
					var wait sync.WaitGroup
					for index := range batch {
						wait.Add(1)
						go func(index int) {
							defer wait.Done()
							results[index] = settleV5FamilyStep(ctx, store, batch[index], nil)
						}(index)
					}
					wait.Wait()
					for index, err := range results {
						stats["concurrent_steps"]++
						switch {
						case err == nil:
							model.commit(batch[index])
						case errors.Is(err, ErrExposureBudgetExhausted):
							if _, failErr := store.FailBudget(ctx, BudgetSettlement{QueryID: batch[index].queryID,
								ErrorCode: "EXPOSURE_BUDGET_EXHAUSTED"}); failErr != nil {
								t.Fatalf("fail refused %s: %v", batch[index].queryID, failErr)
							}
						default:
							t.Fatalf("seed %d concurrent %s: %v", seed, batch[index].queryID, err)
						}
					}
				}
				head := v5FamilyHead(t, store, rootID)
				if head.Used != model.used() {
					t.Fatalf("seed %d round %d: head %+v, model union %+v", seed, round, head.Used, model.used())
				}
				if head.Used.ReleaseFacts > limits.ReleaseFacts || head.Used.InfluenceFacts > limits.InfluenceFacts ||
					head.Used.OutcomeFacts > limits.OutcomeFacts {
					t.Fatalf("seed %d round %d: head %+v exceeds root limits %+v", seed, round, head.Used, limits)
				}
			}
		})
	}
	for _, kind := range []string{"admitted_novel", "admitted_replay", "admitted_empty", "refused"} {
		if stats[kind] == 0 {
			t.Errorf("no %s step was exercised: %v", kind, stats)
		}
	}
	t.Logf("V5 family steps: %v", stats)
}

func approveV5FamilyTask(t *testing.T, store *Store, taskID string, expires time.Time, limits ExposureLimits) {
	t.Helper()
	task, err := store.GetTask(context.Background(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	principal, err := store.GetPrincipal(context.Background(), task.PrincipalID)
	if err != nil {
		t.Fatal(err)
	}
	predicate := &PredicateFootprintLimitsV1{Version: exposure.PredicateFootprintVersion,
		MaxRawLiteralsPerQuery: 20000, MaxUniqueAtomsPerQuery: 10000,
		MaxAtomPayloadBytes: 4096, MaxTotalAtomPayloadBytes: 8 << 20}
	callback := ApprovalCallback{EventID: "oa_v5_" + taskID, RawPayload: []byte(`{"decision":"approved"}`),
		ExpectedState: TaskAwaitingApproval, NewState: TaskActive, Response: []byte(`{"ok":true}`),
		Event: ApprovalEvent{TaskID: taskID, Actor: "bob", Decision: "approved", Payload: []byte(`{"route":"manual"}`)},
		Grant: &TaskGrant{TaskID: taskID, Subject: principal.Subject, Purpose: "V5 analysis",
			ApprovedProducts: []string{"expense_summary"}, ApprovedColumns: map[string][]string{"expense_summary": {"month", "amount"}},
			MandatoryScope: []byte(`{"department":"sales"}`), SensitivityCeiling: "internal",
			Budget: BudgetLimits{Queries: 10, Rows: 100, DBMS: 1000}, Exposure: ExposureGrant{Limits: limits,
				ProfileVersion: exposure.ProfileV5, PredicateFootprint: predicate}, ExpiresAt: expires,
			CatalogVersion: "catalog-v1", CatalogDigest: controlTestDigest, DatasourceID: "taskgate-test-expenses",
			SchemaDigest: controlTestDigest, ApprovalReceipt: "receipt_" + taskID}}
	if _, err := store.ApplyApprovalCallback(context.Background(), callback); err != nil {
		t.Fatalf("approve V5 task %s: %v", taskID, err)
	}
}

func reserveV5FamilyQuery(t *testing.T, store *Store, taskID, queryID string, outcome int64) {
	t.Helper()
	if _, err := store.ReserveBudget(context.Background(), testReserveRequest(ReserveRequest{
		QueryID: queryID, TaskID: taskID, RequestID: "request-" + queryID, Actor: "alice", RequestDigest: "digest-" + queryID,
		SQLFingerprint: "fingerprint-" + queryID, CatalogVersion: "catalog-v1", RequestedRows: 3, RequestedDBMS: 10,
		Exposure: &ExposureReservationRequest{ProfileVersion: exposure.ProfileV5, EstimatedReleaseFacts: 1,
			EstimatedInfluenceFacts: 2, EstimatedOutcomeFacts: outcome}})); err != nil {
		t.Fatalf("reserve V5 %s: %v", queryID, err)
	}
}

func v5FamilyHead(t *testing.T, store *Store, rootID string) ExposureLedgerSnapshot {
	t.Helper()
	head, err := store.GetExposureLedger(context.Background(), rootID)
	if err != nil {
		t.Fatal(err)
	}
	if head.ProfileVersion != exposure.ProfileV5 {
		t.Fatalf("root %s head profile %s, want %s", rootID, head.ProfileVersion, exposure.ProfileV5)
	}
	return head
}

func v5FamilyBudgets(t *testing.T, store *Store, tasks []string) map[string]BudgetUsage {
	t.Helper()
	result := make(map[string]BudgetUsage, len(tasks))
	for _, task := range tasks {
		budget, err := store.GetBudget(context.Background(), task)
		if err != nil {
			t.Fatal(err)
		}
		result[task] = budget.Usage
	}
	return result
}

// settleV5FamilyStep settles one step as the Gateway does: a fresh evaluation
// carries its observation; a semantic replay of an earlier admitted query may
// instead carry the committed observation reference. model may be nil (bursts).
func settleV5FamilyStep(ctx context.Context, store *Store, step v5FamilyStep, _ *v5FamilyModel) error {
	settlement := BudgetSettlement{QueryID: step.queryID, Rows: step.rows, DBMS: 1}
	if step.viaReference {
		settlement.OrdinalObservationRef = &OrdinalObservationReference{ObservationSHA256: step.referenceSHA256,
			DictionarySetDigest: testOrdinalSet}
	} else {
		observation := step.observation
		settlement.OrdinalExposure = &observation
	}
	_, _, _, err := store.FinalizeOrdinalQueryMeasuredWithReceipt(ctx, settlement, []byte(`{"ok":true}`), nil, nil)
	if err == nil && !step.viaReference && step.template != nil && step.template.observationSHA256 == "" {
		if charge, chargeErr := store.GetExposureCharge(ctx, step.queryID); chargeErr == nil {
			step.template.setReference(charge.ObservationSHA256)
		}
	}
	return err
}

// --- generator --------------------------------------------------------------

type v5FamilyTemplate struct {
	mu                sync.Mutex
	name              string
	release           []string
	influence         []string
	outcome           []string // model keys: atoms then the composite
	atoms             int
	rows              int64
	observation       OrdinalExposureObservation
	observationSHA256 string
	admitted          bool
}

func (template *v5FamilyTemplate) markAdmitted() {
	template.mu.Lock()
	defer template.mu.Unlock()
	template.admitted = true
}

func (template *v5FamilyTemplate) isAdmitted() bool {
	template.mu.Lock()
	defer template.mu.Unlock()
	return template.admitted
}

func (template *v5FamilyTemplate) setReference(digest string) {
	template.mu.Lock()
	defer template.mu.Unlock()
	if template.observationSHA256 == "" {
		template.observationSHA256 = digest
	}
}

func (template *v5FamilyTemplate) reference() string {
	template.mu.Lock()
	defer template.mu.Unlock()
	return template.observationSHA256
}

type v5FamilyStep struct {
	taskID, queryID string
	kind            string // novel, empty, replay
	replay          bool
	viaReference    bool
	referenceSHA256 string
	rows            int64
	release         []string
	influence       []string
	outcome         []string
	atoms           []string
	observation     OrdinalExposureObservation
	template        *v5FamilyTemplate
}

type v5FamilyAtom struct {
	key  string
	fact exposure.FactID
}

type v5FamilyGenerator struct {
	t         *testing.T
	random    *rand.Rand
	seed      int64
	ordinals  int
	context   string
	atoms     []v5FamilyAtom
	templates []*v5FamilyTemplate
}

func newV5FamilyGenerator(t *testing.T, random *rand.Rand, seed int64, ordinals int) *v5FamilyGenerator {
	t.Helper()
	contextDigest := sha256.Sum256([]byte(fmt.Sprintf("v5-family-context-%d", seed)))
	generator := &v5FamilyGenerator{t: t, random: random, seed: seed, ordinals: ordinals,
		context: hex.EncodeToString(contextDigest[:])}
	// A small shared atom pool: different queries share atoms, so atom novelty
	// differs from composite novelty.
	for _, field := range []string{"month", "amount"} {
		for _, operator := range []string{"EQ", "NE", "LT"} {
			for literal := 1; literal <= 2; literal++ {
				canonical := fmt.Sprintf("i:%d", literal)
				fact, err := exposure.NewPredicateAtomFactV5(exposure.PredicateAtomFactV5{
					PredicateContextSHA256: generator.context, SemanticProductID: "expense_summary",
					StableRole: "expense_summary", PublicFieldID: field, SQLType: "integer",
					Operator: operator, CanonicalLiteral: canonical})
				if err != nil {
					t.Fatal(err)
				}
				generator.atoms = append(generator.atoms, v5FamilyAtom{key: "atom:" + field + operator + canonical, fact: fact})
			}
		}
	}
	return generator
}

func (g *v5FamilyGenerator) next(taskID, queryID string) v5FamilyStep {
	g.t.Helper()
	var admitted []*v5FamilyTemplate
	for _, template := range g.templates {
		if template.isAdmitted() {
			admitted = append(admitted, template)
		}
	}
	if len(admitted) > 0 && g.random.Intn(10) < 3 {
		// An exact replay repeats a query that was admitted earlier.
		template := admitted[g.random.Intn(len(admitted))]
		step := v5FamilyStep{taskID: taskID, queryID: queryID, kind: "replay", replay: true, rows: template.rows,
			release: template.release, influence: template.influence, outcome: template.outcome,
			observation: template.observation, template: template}
		step.atoms = template.outcome[:template.atoms]
		if reference := template.reference(); reference != "" && g.random.Intn(2) == 0 {
			step.viaReference, step.referenceSHA256 = true, reference
		}
		return step
	}
	template := &v5FamilyTemplate{name: fmt.Sprintf("s%d-%s", g.seed, queryID)}
	kind := "novel"
	if g.random.Intn(5) == 0 {
		kind = "empty"
	}
	pick := func(segment string, count int) ([]ordinal.FactRef, []string) {
		chosen := make(map[uint32]struct{}, count)
		for len(chosen) < count {
			chosen[uint32(g.random.Intn(g.ordinals))] = struct{}{}
		}
		refs := make([]ordinal.FactRef, 0, count)
		keys := make([]string, 0, count)
		for value := range chosen {
			refs = append(refs, ordinal.FactRef{DictionaryDigest: testOrdinalDictionary, SegmentID: segment, Ordinal: value})
			keys = append(keys, fmt.Sprintf("%s#%d", segment, value))
		}
		return refs, keys
	}
	var releaseRefs, influenceRefs []ordinal.FactRef
	if kind == "novel" {
		template.rows = int64(1 + g.random.Intn(3))
		releaseRefs, template.release = pick(testCellSegment, 1+g.random.Intn(3))
		rowRefs, rowKeys := pick(testRowSegment, 1+g.random.Intn(3))
		cellRefs, cellKeys := pick(testCellSegment, g.random.Intn(4))
		influenceRefs = append(rowRefs, cellRefs...)
		template.influence = append(rowKeys, cellKeys...)
	}
	// Atoms: zero to three distinct members of the shared pool.
	chosen := map[int]struct{}{}
	for count := g.random.Intn(4); len(chosen) < count; {
		chosen[g.random.Intn(len(g.atoms))] = struct{}{}
	}
	indexes := make([]int, 0, len(chosen))
	for index := range chosen {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	atomFacts := make([]exposure.FactID, 0, len(indexes))
	var dynamic []OrdinalDynamicFact
	for _, index := range indexes {
		atom := g.atoms[index]
		atomFacts = append(atomFacts, atom.fact)
		template.outcome = append(template.outcome, atom.key)
		dynamic = append(dynamic, dynamicV5FactForTest(g.t, atom.fact, OrdinalDynamicPredicateAtom))
	}
	template.atoms = len(indexes)
	setDigest, err := exposure.PredicateSetHashV1(atomFacts)
	if err != nil {
		g.t.Fatal(err)
	}
	planDigest := sha256.Sum256([]byte("plan:" + template.name))
	resultDigest := sha256.Sum256([]byte("result:" + template.name))
	composite, err := exposure.NewCompositeOutcomeFactV5(exposure.CompositeOutcomeFactV5{
		QueryNormalFormVersion: "taskgate-query-normal-form-v4", QueryNormalFormSHA256: hex.EncodeToString(planDigest[:]),
		ResultObservationSHA256: hex.EncodeToString(resultDigest[:]), VisibleRows: template.rows,
		PredicateContextSHA256: g.context, PredicateSetSHA256: setDigest, PredicateAtomCount: int64(len(atomFacts))})
	if err != nil {
		g.t.Fatal(err)
	}
	template.outcome = append(template.outcome, "composite:"+template.name)
	dynamic = append(dynamic, dynamicV5FactForTest(g.t, composite, OrdinalDynamicCompositeOutcome))
	release, err := ordinal.NewBitmapSet(releaseRefs...)
	if err != nil {
		g.t.Fatal(err)
	}
	influence, err := ordinal.NewBitmapSet(influenceRefs...)
	if err != nil {
		g.t.Fatal(err)
	}
	empty, err := ordinal.NewBitmapSet()
	if err != nil {
		g.t.Fatal(err)
	}
	template.observation = OrdinalExposureObservation{ProfileVersion: exposure.ProfileV5, DictionarySetDigest: testOrdinalSet,
		Release: OrdinalHybridSet{Static: release}, Influence: OrdinalHybridSet{Static: influence},
		Outcome: OrdinalHybridSet{Static: empty, DynamicFacts: dynamic}}
	g.templates = append(g.templates, template)
	return v5FamilyStep{taskID: taskID, queryID: queryID, kind: kind, rows: template.rows,
		release: template.release, influence: template.influence, outcome: template.outcome,
		atoms: template.outcome[:template.atoms], observation: template.observation, template: template}
}

// --- independent model ------------------------------------------------------

type v5FamilyModel struct {
	mu                          sync.Mutex
	release, influence, outcome map[string]struct{}
}

type v5FamilyNovelty struct {
	ExposureLimits
	atoms int64
}

func newV5FamilyModel() *v5FamilyModel {
	return &v5FamilyModel{release: map[string]struct{}{}, influence: map[string]struct{}{}, outcome: map[string]struct{}{}}
}

func v5FamilyNovel(set map[string]struct{}, keys []string) int64 {
	seen := map[string]struct{}{}
	var novel int64
	for _, key := range keys {
		if _, repeated := seen[key]; repeated {
			continue
		}
		seen[key] = struct{}{}
		if _, present := set[key]; !present {
			novel++
		}
	}
	return novel
}

func (model *v5FamilyModel) novelty(step v5FamilyStep) v5FamilyNovelty {
	model.mu.Lock()
	defer model.mu.Unlock()
	return v5FamilyNovelty{ExposureLimits: ExposureLimits{
		ReleaseFacts:   v5FamilyNovel(model.release, step.release),
		InfluenceFacts: v5FamilyNovel(model.influence, step.influence),
		OutcomeFacts:   v5FamilyNovel(model.outcome, step.outcome),
	}, atoms: v5FamilyNovel(model.outcome, step.atoms)}
}

// fits is the paper's admission rule: every dimension the step adds to must
// stay within the root's and the settling task's ceiling (a task ceiling never
// exceeds the root's here); a dimension with no novelty is not checked.
func (model *v5FamilyModel) fits(step v5FamilyStep, limits ExposureLimits) bool {
	novelty := model.novelty(step)
	used := model.used()
	return (novelty.ReleaseFacts == 0 || used.ReleaseFacts+novelty.ReleaseFacts <= limits.ReleaseFacts) &&
		(novelty.InfluenceFacts == 0 || used.InfluenceFacts+novelty.InfluenceFacts <= limits.InfluenceFacts) &&
		(novelty.OutcomeFacts == 0 || used.OutcomeFacts+novelty.OutcomeFacts <= limits.OutcomeFacts)
}

func (model *v5FamilyModel) commit(step v5FamilyStep) {
	if step.template != nil {
		step.template.markAdmitted()
	}
	model.mu.Lock()
	defer model.mu.Unlock()
	for _, item := range []struct {
		set  map[string]struct{}
		keys []string
	}{{model.release, step.release}, {model.influence, step.influence}, {model.outcome, step.outcome}} {
		for _, key := range item.keys {
			item.set[key] = struct{}{}
		}
	}
}

func (model *v5FamilyModel) used() ExposureLimits {
	model.mu.Lock()
	defer model.mu.Unlock()
	return ExposureLimits{ReleaseFacts: int64(len(model.release)), InfluenceFacts: int64(len(model.influence)),
		OutcomeFacts: int64(len(model.outcome))}
}
