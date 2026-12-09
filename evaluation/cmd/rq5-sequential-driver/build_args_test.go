package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The RQ5 runtime images take the launcher's module transport, and both
// Dockerfiles declare it before go mod download (pilot-fill6-07, 2026-12-03).
func TestRQ5RuntimeImageBuildTakesTheLauncherModuleTransport(t *testing.T) {
	env := map[string]string{"TASKGATE_FORMAL_BUILD_GOPROXY": "https://goproxy.cn,direct",
		"TASKGATE_FORMAL_BUILD_GOSUMDB": "sum.golang.org https://goproxy.cn/sumdb/sum.golang.org"}
	got := strings.Join(rq5RuntimeImageBuildArguments(func(name string) string { return env[name] }), "\x00")
	for _, want := range []string{"GOPROXY=https://goproxy.cn,direct",
		"GOSUMDB=sum.golang.org https://goproxy.cn/sumdb/sum.golang.org", "SOURCE_DATE_EPOCH=0"} {
		if !strings.Contains(got, want) {
			t.Fatalf("build arguments lack %q: %q", want, got)
		}
	}
	if !strings.HasSuffix(got, "phase\x00online") {
		t.Fatalf("build arguments do not end with the two targets: %q", got)
	}
	plain := strings.Join(rq5RuntimeImageBuildArguments(func(string) string { return "" }), " ")
	if strings.Contains(plain, "GOPROXY") || strings.Contains(plain, "GOSUMDB") {
		t.Fatalf("an unset transport was passed: %q", plain)
	}
	for _, dockerfile := range []string{"evaluation/daily-publication/Dockerfile", "evaluation/daily-publication-online/Dockerfile"} {
		payload, err := os.ReadFile(filepath.Join("..", "..", "..", dockerfile))
		if err != nil {
			t.Fatal(err)
		}
		text := string(payload)
		download := strings.Index(text, "RUN go mod download")
		if download < 0 || strings.Index(text, "ARG GOPROXY") > download || strings.Index(text, "ARG GOSUMDB") > download ||
			!strings.Contains(text, "ARG GOPROXY") || !strings.Contains(text, "ARG GOSUMDB") {
			t.Fatalf("%s does not declare the module transport before go mod download", dockerfile)
		}
	}
}

func TestComposeErrorTailKeepsTheCauseWithoutCredentials(t *testing.T) {
	stderr := []byte("line1\nline2\nline3\nconnecting postgres://reader:s3cret@db:5432/x\nError: network rq5-business not found\n")
	tail := composeErrorTail(stderr)
	if strings.Contains(tail, "s3cret") || !strings.Contains(tail, "network rq5-business not found") || strings.Contains(tail, "line1") {
		t.Fatalf("compose error tail = %q", tail)
	}
}

// The RQ5 fixture's PostgreSQL services are healthy only on the final TCP
// listener (pilot-fill6-10, 2026-12-03).
func TestRQ5FixturePostgresHealthchecksUseTCP(t *testing.T) {
	payload, err := os.ReadFile(filepath.Join("..", "..", "..", "evaluation", "daily-publication-online", "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	checks := 0
	for _, line := range strings.Split(string(payload), "\n") {
		if !strings.Contains(line, "test:") || !strings.Contains(line, "pg_isready") {
			continue
		}
		checks++
		if strings.Count(line, "pg_isready -h 127.0.0.1") != 1 || strings.Count(line, "psql -U") != 0 ||
			!strings.Contains(line, "psql -h 127.0.0.1") {
			t.Fatalf("a PostgreSQL healthcheck is not on TCP with a real query: %s", line)
		}
	}
	if checks != 2 {
		t.Fatalf("found %d PostgreSQL healthchecks, want 2", checks)
	}
}
