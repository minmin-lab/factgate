package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"
)

// naiveStageError names the step of a naive-ledger pair that failed, so a
// failed sample says where it stopped and not only that it did.
type naiveStageError struct {
	stage string
	err   error
}

func (e *naiveStageError) Error() string { return e.stage + ": " + e.err.Error() }
func (e *naiveStageError) Unwrap() error { return e.err }

func naiveStage(stage string, err error) error {
	if err == nil {
		return nil
	}
	return &naiveStageError{stage: stage, err: err}
}

var naiveCauseURL = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://\S+`)

// naiveFailureCause is the credential-free cause recorded in a failed
// naive-ledger sample: the failed step, the error class, and for PostgreSQL
// its SQLSTATE, severity and primary message. The server's DETAIL (which can
// echo row values) and every URL are left out, and the Control DSN's password
// is removed should a message ever carry it.
func naiveFailureCause(err error) string {
	stage := "unknown"
	var staged *naiveStageError
	if errors.As(err, &staged) {
		stage = staged.stage
	}
	class, message := "other", err.Error()
	var pgErr *pgconn.PgError
	var connectErr *pgconn.ConnectError
	var netErr net.Error
	var opErr *net.OpError
	switch {
	case errors.As(err, &pgErr):
		class = fmt.Sprintf("postgres sqlstate=%s severity=%s", pgErr.Code, pgErr.Severity)
		message = pgErr.Message
	case errors.Is(err, context.DeadlineExceeded):
		class = "context_deadline"
	case errors.Is(err, context.Canceled):
		class = "context_canceled"
	case errors.Is(err, syscall.ECONNRESET):
		class = "transport_reset"
	case errors.Is(err, syscall.ECONNREFUSED):
		class = "transport_refused"
	case errors.Is(err, syscall.EPIPE):
		class = "transport_broken_pipe"
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		class = "transport_eof"
	case errors.As(err, &netErr) && netErr.Timeout():
		class = "transport_timeout"
	case errors.As(err, &connectErr):
		class = "connect"
	case errors.As(err, &opErr):
		class = "transport_" + opErr.Op
	}
	return fmt.Sprintf("stage=%s class=%s message=%q", stage, class, sanitizeNaiveMessage(message))
}

func sanitizeNaiveMessage(message string) string {
	message = naiveCauseURL.ReplaceAllString(message, "<url>")
	if dsn := strings.TrimSpace(os.Getenv("TASKGATE_FINAL_V5_CONTROL_DSN")); dsn != "" {
		if config, err := pgconn.ParseConfig(dsn); err == nil && config.Password != "" {
			message = strings.ReplaceAll(message, config.Password, "<password>")
		}
	}
	message = strings.Join(strings.Fields(message), " ")
	if len(message) > 240 {
		message = message[:240] + "…"
	}
	return message
}
