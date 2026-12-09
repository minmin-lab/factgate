// Command counter-comparator-corpus derives the frozen (a) comparator corpus.
package main

import (
	"flag"
	"fmt"
	"os"

	"taskbound.local/agent-data-gateway/evaluation/finalv5counter"
)

func main() {
	out := flag.String("out", "evaluation/finalv5counter/corpus-v1.json", "corpus output path")
	legitOut := flag.String("legit-out", "evaluation/finalv5counter/legit-v1.json", "legit-task corpus output path (contract v1.14)")
	flag.Parse()
	manifest, err := finalv5counter.BuildManifest()
	if err != nil {
		fmt.Fprintln(os.Stderr, "counter-comparator-corpus:", err)
		os.Exit(1)
	}
	encoded, err := finalv5counter.EncodeManifest(manifest)
	if err != nil {
		fmt.Fprintln(os.Stderr, "counter-comparator-corpus:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, encoded, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "counter-comparator-corpus:", err)
		os.Exit(1)
	}
	for _, trace := range manifest.Traces {
		fmt.Printf("%-8s %-17s accepted=%2d refused=%2d first=%2d rows=%3d U_R=%2d U_D=%2d U_O=%2d\n",
			trace.Arm, trace.Ordering, trace.AcceptedSteps, trace.RefusedSteps, trace.FirstRefusal,
			trace.ReleasedRowTotal, trace.DistinctRelease, trace.DistinctDep, trace.DistinctOutcome)
	}
	legit, err := finalv5counter.BuildLegitManifest()
	if err != nil {
		fmt.Fprintln(os.Stderr, "counter-comparator-corpus:", err)
		os.Exit(1)
	}
	encodedLegit, err := finalv5counter.EncodeLegitManifest(legit)
	if err != nil {
		fmt.Fprintln(os.Stderr, "counter-comparator-corpus:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*legitOut, encodedLegit, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "counter-comparator-corpus:", err)
		os.Exit(1)
	}
	for _, trace := range legit.Traces {
		fmt.Printf("legit %-8s accepted=%2d refused=%2d first=%2d rows=%3d U_R=%2d U_D=%2d U_O=%2d\n",
			trace.Arm, trace.AcceptedSteps, trace.RefusedSteps, trace.FirstRefusal,
			trace.ReleasedRowTotal, trace.DistinctRelease, trace.DistinctDep, trace.DistinctOutcome)
	}
}
