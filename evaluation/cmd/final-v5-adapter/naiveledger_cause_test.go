package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

func TestNaiveFailureCauseNamesStepClassAndNoSecret(t *testing.T) {
	t.Setenv("TASKGATE_FINAL_V5_CONTROL_DSN", "postgres://postgres:s3cr3t-pw@127.0.0.1:5432/x?sslmode=disable")
	for name, test := range map[string]struct {
		err  error
		want []string
	}{
		"postgres": {naiveStage("radix_evaluate", fmt.Errorf("persist: %w", &pgconn.PgError{
			Severity: "ERROR", Code: "53200", Message: "out of memory", Detail: "Failed on request of size 42 row (secret)"})),
			[]string{"stage=radix_evaluate", "class=postgres sqlstate=53200 severity=ERROR", `message="out of memory"`}},
		"eof":      {naiveStage("history", fmt.Errorf("read: %w", io.ErrUnexpectedEOF)), []string{"stage=history", "class=transport_eof"}},
		"reset":    {naiveStage("candidate", &net.OpError{Op: "read", Err: syscall.ECONNRESET}), []string{"stage=candidate", "class=transport_reset"}},
		"deadline": {naiveStage("probe", context.DeadlineExceeded), []string{"stage=probe", "class=context_deadline"}},
		"unstaged": {fmt.Errorf("dial postgres://postgres:s3cr3t-pw@h/x failed, password s3cr3t-pw"), []string{"stage=unknown", "class=other", "<url>", "<password>"}},
	} {
		t.Run(name, func(t *testing.T) {
			cause := naiveFailureCause(test.err)
			for _, want := range test.want {
				if !strings.Contains(cause, want) {
					t.Fatalf("cause %q lacks %q", cause, want)
				}
			}
			if strings.Contains(cause, "s3cr3t-pw") || strings.Contains(cause, "Failed on request") {
				t.Fatalf("cause leaks a secret or a server DETAIL: %q", cause)
			}
		})
	}
}

// A pair whose Control store is unreachable fails at its first step, and the
// retained sample says so.
func TestNaiveLedgerPairFailureCarriesItsCause(t *testing.T) {
	t.Setenv("TASKGATE_FINAL_V5_CONTROL_DSN", "postgres://postgres:pw@127.0.0.1:1/none?sslmode=disable&connect_timeout=2")
	adapter, err := newNaiveLedgerAdapter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()
	previous := adapterDiagnosticOutput
	adapterDiagnosticOutput = io.Discard
	t.Cleanup(func() { adapterDiagnosticOutput = previous })
	sample := adapter.Execute(context.Background(), experiment.AdapterOperation{SchemaVersion: 1,
		ExperimentID: "naiveledger", WorkloadID: experiment.NaiveLedgerPairWorkload, Scale: "1e4", Mode: "paired",
		SampleID: "cause-test", RandomSeed: 20261204})
	if sample.Status != "fail" || !strings.Contains(sample.Reason, "stage=radix_evaluate") ||
		!strings.Contains(sample.Reason, "class=") || strings.Contains(sample.Reason, ":pw@") {
		t.Fatalf("failed sample = %s / %q", sample.Status, sample.Reason)
	}
}
