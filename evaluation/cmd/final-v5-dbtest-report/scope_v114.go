package main

// The declarations added for the v1.14 submission (author decisions of
// 2026-12-09). They are kept apart from the older sets so that what this
// submission decided not to prove, and where each test runs instead, reads in
// one place.

const (
	// SkipHarnessLacksHostTool is a test of a host script that calls a tool the
	// harness image does not ship. The script under test runs on the evidence
	// host, which has the tool; installing it into the gate's image would change
	// the image the gate accepts.
	SkipHarnessLacksHostTool SkipCategory = "harness_lacks_host_tool"
	// SkipOutOfScopeForThisSubmission is a test of a component this submission
	// makes no claim about. It is a scheduled debt like every other allowance:
	// the entry names the follow-up it is due before and the harness that runs it.
	SkipOutOfScopeForThisSubmission SkipCategory = "out_of_scope_for_this_submission"
)

// DeferredKnowledgeProductFollowup is due before the follow-up submission on
// the Knowledge Product. The author decided on 2026-12-09 that the Knowledge
// Product is not part of the FactGate paper and is taken up after it.
const DeferredKnowledgeProductFollowup DeferredUntil = "before_knowledge_product_followup_submission"

const (
	gatewayPackage     = "taskbound.local/agent-data-gateway/internal/gateway"
	kbpublishPackage   = "taskbound.local/agent-data-gateway/internal/kbpublish"
	kbschemaPackage    = "taskbound.local/agent-data-gateway/internal/kbschema"
	adversaryPackage   = "taskbound.local/agent-data-gateway/evaluation/finalv5adversary"
	ledgerpairPackage  = "taskbound.local/agent-data-gateway/evaluation/internal/ledgerpair"
	naiveledgerPackage = "taskbound.local/agent-data-gateway/evaluation/internal/naiveledger"

	knowledgeProductWhy = "a Knowledge Product experiment or its storage test: it needs the pgvector " +
		"business server, the published KB corpus and, for the experiments, the embedding service; " +
		"the author decided on 2026-12-09 that the Knowledge Product is outside this submission"
	knowledgeProductCampaignGate = "the Knowledge Product formal-campaign harness " +
		"(evaluation/kb-formal/scripts), which ran these experiments in kb-formal-publication-20261017 " +
		"(35e9a5a8) and kb-keyword-publication-20261018 (e085b9ef)"
	knowledgeProductStorageGate = "a pgvector-enabled PostgreSQL named by KB_TEST_POSTGRES_DSN, as the " +
		"business server of the Knowledge Product formal-campaign harness (evaluation/kb-formal/scripts) is"

	jqWhy = "exercises a campaign host script that calls jq; the gate's test-runner image ships no jq, " +
		"and the DB harness runs on the evidence host, which does"
	nonprofileWhy = "needs a disposable PostgreSQL of its own (final-v5-control-init databases, the " +
		"compiler fixture) or an opt-in switch; the frozen Compose gate hands the test-runner neither, " +
		"and scripts/db-test-env.sh starts that server and exports both"
)

// knowledgeProductSkips is the same eleven tests in either harness: neither
// starts a pgvector server, publishes a KB corpus or runs an embedding service.
func knowledgeProductSkips(scope string) []AllowedSkip {
	experiment := func(test, reason string) AllowedSkip {
		return AllowedSkip{
			Package: gatewayPackage, Test: test, Category: SkipOutOfScopeForThisSubmission,
			ReasonSubstring: reason, Why: knowledgeProductWhy,
			Scope: scope, DeferredUntil: DeferredKnowledgeProductFollowup,
			RequiredExternalGate: knowledgeProductCampaignGate,
		}
	}
	storage := func(pkg, test string) AllowedSkip {
		return AllowedSkip{
			Package: pkg, Test: test, Category: SkipOutOfScopeForThisSubmission,
			ReasonSubstring: "KB_TEST_POSTGRES_DSN (a pgvector-enabled PostgreSQL) is required",
			Why:             knowledgeProductWhy,
			Scope:           scope, DeferredUntil: DeferredKnowledgeProductFollowup,
			RequiredExternalGate: knowledgeProductStorageGate,
		}
	}
	const endToEnd = "KB_E2E_BUSINESS_DSN, KB_E2E_ARTIFACT_DIR, KB_E2E_EPOCH and CONTROL_TEST_POSTGRES_DSN"
	return []AllowedSkip{
		experiment("TestDownloadEndToEndAgainstKnowledgePublication", endToEnd),
		experiment("TestSearchEndToEndAgainstKnowledgePublication", endToEnd),
		experiment("TestEKB1AdaptiveExtraction", "KB_EMBEDDING_ENDPOINT and KB_EKB1_REPORT are required"),
		experiment("TestEKB2EligibilityGate", "KB_E2E_EPOCH and KB_EKB2_REPORT are required"),
		experiment("TestEKB2MisapprovalArm", "KB_EMBEDDING_ENDPOINT and KB_EKB2B_REPORT are required"),
		experiment("TestEKB3Overhead", "KB_EKB3_REPORT and KB_EKB3_TIER are required"),
		experiment("TestEKB4RetrievalQuality", "CONTROL_TEST_POSTGRES_DSN, KB_EMBEDDING_ENDPOINT and KB_EKB4_RE"),
		experiment("TestEKB5CollectionScopedValues", "KB_EKB5_DOC_* and KB_EKB5_COLL_* are required"),
		storage(kbpublishPackage, "TestPublishIsDeterministicAcrossDatabasesAndVerifies"),
		storage(kbschemaPackage, "TestKnowledgeProductSchemaInstallsAndIsReadOnlyForGateway"),
		storage(kbschemaPackage, "TestKnowledgeProductSchemaRejectsMalformedRows"),
	}
}

// composeGateCoveredByHarness is what the Compose gate skips and the DB
// harness runs at the same commit. Each claim is checked against the
// DSN-enabled suite record, which must not have skipped the same test.
func composeGateCoveredByHarness() []AllowedSkip {
	covered := func(pkg, test string, category SkipCategory, reason, why string) AllowedSkip {
		return AllowedSkip{
			Package: pkg, Test: test, Category: category, ReasonSubstring: reason, Why: why,
			Scope: composeGateScope, DeferredUntil: DeferredSatisfiedNow,
			SatisfiedByEvidence: dbtestSuiteRecordAtCommit,
		}
	}
	skips := []AllowedSkip{
		covered(experimentPackage, "TestCampaignMonitorRaisesAndClearsAlarms",
			SkipHarnessLacksHostTool, "jq is required", jqWhy),
		covered(experimentPackage, "TestDeploymentFreeExecutionClassifiesAndStartsTheRightBackend",
			SkipHarnessLacksHostTool, "jq is required", jqWhy),
		covered(experimentPackage, "TestRunnerScaleE7SelectionRunsForEveryRegistryProfile",
			SkipHarnessLacksHostTool, "jq is not installed", jqWhy),

		covered(adapterPackage, "TestCompilerSamplesPassTheRunner", SkipHarnessSuppliesNoInput,
			"TASKGATE_FINAL_V5_COMPILER_DSN (the compiler fixture database) is required", nonprofileWhy),
		covered(adapterPackage, "TestNaiveLedgerSamplesPassTheRunner", SkipHarnessSuppliesNoInput,
			"TASKGATE_FINAL_V5_CONTROL_DSN (a control-init database) is required", nonprofileWhy),
		covered(adapterPackage, "TestOutcomeMerkleSamplesPassTheRunner", SkipHarnessSuppliesNoInput,
			"TASKGATE_FINAL_V5_CONTROL_DSN (a control-init database) is required", nonprofileWhy),
		covered(adapterPackage, "TestNaiveLedgerPairLive", SkipHarnessSuppliesNoInput,
			"TASKGATE_FINAL_V5_NAIVE_PAIR_TEST_DSN is not set", nonprofileWhy),
		covered(adapterPackage, "TestNaiveLedgerBitmapLive", SkipHarnessSuppliesNoInput,
			"TASKGATE_FINAL_V5_NAIVE_PAIR_TEST_DSN is not set", nonprofileWhy),
		covered(ledgerpairPackage, "TestBitmapPairLive", SkipHarnessSuppliesNoInput,
			"TASKGATE_LEDGERPAIR_TEST_DSN is not set", nonprofileWhy),
		covered(naiveledgerPackage, "TestSettleNoveltyBudgetAndRefusal", SkipHarnessSuppliesNoInput,
			"B5_TEST_DSN not set", nonprofileWhy),
		covered(naiveledgerPackage, "TestCounterExampleAdmitsFive", SkipHarnessSuppliesNoInput,
			"B5_TEST_DSN not set", nonprofileWhy),
		covered(adversaryPackage, "TestPrintInformedGrid", SkipHarnessSuppliesNoInput,
			"set FINALV5_ADVERSARY_PRINT=1", nonprofileWhy),
	}
	// go test reports each refused re-run as its own skipped subtest.
	for _, refusal := range []string{
		"a_single_segment_is_never_re-run", "a_segment_selection_is_refused",
		"the_reason_must_name_a_failed_segment", "no_failed_group,_no_re-run",
		"a_finalized_campaign_is_never_re-run", "a_second_re-run_is_refused",
		"a_re-run_never_mixes_trees", "a_re-run_never_mixes_bindings",
		"an_unverified_profile_half_is_refused",
	} {
		skips = append(skips, covered(experimentPackage, "TestDeploymentFreeRerunScriptRefusals/"+refusal,
			SkipHarnessLacksHostTool, "jq is required", jqWhy))
	}
	return skips
}

func init() {
	allowedSkips = append(allowedSkips, knowledgeProductSkips(phase0Scope)...)
	composeGateAllowedSkips = append(composeGateAllowedSkips, knowledgeProductSkips(composeGateScope)...)
	composeGateAllowedSkips = append(composeGateAllowedSkips, composeGateCoveredByHarness()...)
}
