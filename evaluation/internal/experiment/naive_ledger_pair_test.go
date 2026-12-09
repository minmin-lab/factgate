package experiment

import (
	"testing"

	"taskbound.local/agent-data-gateway/evaluation/internal/ledgerpair"
)

func naivePairSample() Sample {
	arm := func(rule string) NaiveLedgerArm {
		return NaiveLedgerArm{HistoryNovel: 10000, CandidateNovel: 5000, CandidateAdmit: true, ProbeNovel: 1,
			CandidateSettleMS: 12.5, StoredRows: 15000, StoredBytes: 1 << 20, UnionCardinality: 15000,
			UnionSHA256: "ab" + "00000000000000000000000000000000000000000000000000000000000000"[:62], DecisionRule: rule}
	}
	return Sample{ExperimentID: "naiveledger", WorkloadID: NaiveLedgerPairWorkload, Scale: "1e4", Mode: "paired",
		System: "taskgate", Status: "pass", NaiveLedgerVerification: &NaiveLedgerPairEvidence{
			Version: NaiveLedgerPairEvidenceVersion, Facts: 10000,
			FixtureSHA256: "cd00000000000000000000000000000000000000000000000000000000000000", BudgetOutcome: 15000,
			Production: arm(ProductionDecisionRule), Naive: arm(NaiveDecisionRule)}}
}

func TestNaiveLedgerPairValidator(t *testing.T) {
	if err := ValidateNaiveLedgerPair(naivePairSample()); err != nil {
		t.Fatal(err)
	}
	for name, forge := range map[string]func(*Sample){
		"admitted probe":    func(s *Sample) { s.NaiveLedgerVerification.Naive.ProbeAdmit = true },
		"refused candidate": func(s *Sample) { s.NaiveLedgerVerification.Production.CandidateAdmit = false },
		"different union": func(s *Sample) {
			s.NaiveLedgerVerification.Naive.UnionSHA256 = "ef00000000000000000000000000000000000000000000000000000000000000"
		},
		"wrong scale": func(s *Sample) { s.Scale = "1e5" },
		"budget":      func(s *Sample) { s.NaiveLedgerVerification.BudgetOutcome++ },
	} {
		sample := naivePairSample()
		pair := *sample.NaiveLedgerVerification
		sample.NaiveLedgerVerification = &pair
		forge(&sample)
		if err := ValidateNaiveLedgerPair(sample); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func bitmapPairSample(overlap int) Sample {
	novel := int64(10000 * (100 - overlap) / 100)
	arm := ledgerpair.BitmapArm{HistoryNovelRelease: 10000, HistoryNovelInfluence: 10000,
		CandidateNovelRelease: novel, CandidateNovelInfl: novel, CandidateAdmit: true,
		CandidateSettleMS: 30, FactStoreMS: 8, UsedRelease: 10000 + novel, UsedInfluence: 10000 + novel,
		StoredRows: 12, StoredBytes: 1 << 17,
		ReleaseUnionSHA:  "ab00000000000000000000000000000000000000000000000000000000000000",
		InfluenceUnionSH: "cd00000000000000000000000000000000000000000000000000000000000000"}
	scale := "1e4-o0"
	if overlap == 100 {
		scale = "1e4-o100"
	}
	return Sample{ExperimentID: "naiveledger", WorkloadID: NaiveLedgerBitmapWorkload, Scale: scale, Mode: "paired",
		System: "taskgate", Status: "pass", NaiveBitmapVerification: &ledgerpair.BitmapPair{Facts: 10000,
			OverlapPercent: overlap, Limit: 10000 + novel, Production: arm, Naive: arm}}
}

func TestNaiveLedgerBitmapPairValidator(t *testing.T) {
	for _, overlap := range []int{0, 100} {
		if err := ValidateNaiveLedgerSample(bitmapPairSample(overlap)); err != nil {
			t.Fatalf("overlap %d: %v", overlap, err)
		}
	}
	for name, forge := range map[string]func(*Sample){
		"admitted probe": func(s *Sample) { s.NaiveBitmapVerification.Production.ProbeAdmit = true },
		"other union": func(s *Sample) {
			s.NaiveBitmapVerification.Naive.InfluenceUnionSH = "ee" + s.NaiveBitmapVerification.Naive.InfluenceUnionSH[2:]
		},
		"cell overlap":   func(s *Sample) { s.Scale = "1e4-o100" },
		"radix evidence": func(s *Sample) { s.NaiveLedgerVerification = &NaiveLedgerPairEvidence{} },
		"novelty":        func(s *Sample) { s.NaiveBitmapVerification.Naive.CandidateNovelInfl-- },
	} {
		sample := bitmapPairSample(0)
		forge(&sample)
		if err := ValidateNaiveLedgerSample(sample); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}
