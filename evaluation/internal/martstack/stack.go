// Package martstack is the disposable environment of the synthetic-mart
// pilot tools (evaluation/cmd/final-v5-grain, evaluation/cmd/final-v5-martload):
// control and business PostgreSQL and an object store as containers, and the
// production oa-demo and Gateway binaries as host processes in memory-limited
// cgroup v2 leaves. Everything it creates carries the caller's name prefix.
package martstack

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"taskbound.local/agent-data-gateway/internal/catalog"
	"taskbound.local/agent-data-gateway/internal/catalogschema"
	"taskbound.local/agent-data-gateway/internal/dataconnector"
)

// Ports of one environment, all bound to 127.0.0.1.
type Ports struct{ Control, Business, Object, OA, Gateway int }

// Stack is one disposable environment.
type Stack struct {
	Prefix          string // container name prefix, e.g. "wpmart-grain-"
	CgroupRoot      string // e.g. /sys/fs/cgroup/wpmart-grain
	CgroupSuffix    string // appended to leaf names (e.g. the OA's "oa"), empty by default
	Ports           Ports
	Repo            string
	Database        string // business database name
	DatasourceID    string
	BusinessInitSQL string // psql script with reader_password and datasource_id variables
	Secrets         map[string]string
}

// NewSecrets draws fresh passwords, tokens and signing keys.
func NewSecrets() map[string]string {
	random := func(n int) string {
		buffer := make([]byte, n)
		_, _ = rand.Read(buffer)
		return hex.EncodeToString(buffer)
	}
	seed := func() (string, string) {
		public, private, _ := ed25519.GenerateKey(rand.Reader)
		return base64.StdEncoding.EncodeToString(private.Seed()), base64.StdEncoding.EncodeToString(public)
	}
	oaPrivate, oaPublic := seed()
	gatewayPrivate, _ := seed()
	return map[string]string{
		"postgres": random(16), "control": random(16), "reader": random(16), "minio": random(16), "object": random(16),
		"data_key": random(32), "alice_token": random(24), "carol_token": random(24), "admin_token": random(24),
		"oa_service": random(24), "oa_callback": random(24), "oa_session": random(24), "oa_alice": random(12),
		"oa_bob": random(12), "oa_private": oaPrivate, "oa_public": oaPublic, "gateway_private": gatewayPrivate,
	}
}

// SuperDSN is the business database as postgres.
func (s *Stack) SuperDSN() string {
	return fmt.Sprintf("postgres://postgres:%s@127.0.0.1:%d/%s?sslmode=disable", s.Secrets["postgres"], s.Ports.Business, s.Database)
}

// ReaderDSN is the business database as the Gateway's read-only role.
func (s *Stack) ReaderDSN() string {
	return fmt.Sprintf("postgres://gateway_reader:%s@127.0.0.1:%d/%s?sslmode=disable", s.Secrets["reader"], s.Ports.Business, s.Database)
}

// GatewayURL and OAURL are the base URLs of the two host processes.
func (s *Stack) GatewayURL() string { return fmt.Sprintf("http://127.0.0.1:%d", s.Ports.Gateway) }
func (s *Stack) OAURL() string      { return fmt.Sprintf("http://127.0.0.1:%d", s.Ports.OA) }

// Alice is the requesting principal over MCP.
func (s *Stack) Alice() *MCPClient {
	return &MCPClient{URL: s.GatewayURL() + "/mcp", Token: s.Secrets["alice_token"], HTTP: &http.Client{Timeout: 3 * time.Hour}}
}

// OAAccounts are alice (submits) and bob (approves).
func (s *Stack) OAAccounts() (alice, bob *OAAccount) {
	return &OAAccount{BaseURL: s.OAURL(), Username: "alice", Password: s.Secrets["oa_alice"]},
		&OAAccount{BaseURL: s.OAURL(), Username: "bob", Password: s.Secrets["oa_bob"]}
}

// RemoveContainers removes this environment's containers and their volumes.
func (s *Stack) RemoveContainers(ctx context.Context) { RemoveContainers(ctx, s.Prefix) }

// Infrastructure starts control and business PostgreSQL and the object
// store, initializes the control role, the business publication boundary and
// the result bucket.
func (s *Stack) Infrastructure(ctx context.Context) error {
	s.RemoveContainers(ctx)
	controlInit, err := filepath.Abs(filepath.Join(s.Repo, "db/control-init"))
	if err != nil {
		return err
	}
	if _, err := Run(ctx, "docker", "run", "-d", "--name", s.Prefix+"control",
		"-e", "POSTGRES_DB=taskbound_gateway", "-e", "POSTGRES_USER=postgres", "-e", "POSTGRES_PASSWORD="+s.Secrets["postgres"],
		"-e", "CONTROL_DB_PASSWORD="+s.Secrets["control"], "-v", controlInit+":/docker-entrypoint-initdb.d:ro",
		"-p", fmt.Sprintf("127.0.0.1:%d:5432", s.Ports.Control), PostgresImage); err != nil {
		return err
	}
	if _, err := Run(ctx, "docker", "run", "-d", "--name", s.Prefix+"business", "--shm-size=8g",
		"-e", "POSTGRES_DB="+s.Database, "-e", "POSTGRES_USER=postgres", "-e", "POSTGRES_PASSWORD="+s.Secrets["postgres"],
		"-p", fmt.Sprintf("127.0.0.1:%d:5432", s.Ports.Business), PostgresImage,
		"-c", "shared_buffers=4GB", "-c", "work_mem=256MB", "-c", "maintenance_work_mem=4GB",
		"-c", "max_wal_size=32GB", "-c", "synchronous_commit=off"); err != nil {
		return err
	}
	if _, err := Run(ctx, "docker", "run", "-d", "--name", s.Prefix+"object",
		"-e", "MINIO_ROOT_USER=wpmart-admin", "-e", "MINIO_ROOT_PASSWORD="+s.Secrets["minio"],
		"-p", fmt.Sprintf("127.0.0.1:%d:9000", s.Ports.Object), ObjectImage, "server", "/data"); err != nil {
		return err
	}
	for _, port := range []int{s.Ports.Control, s.Ports.Business} {
		if err := WaitPostgres(ctx, port, "postgres"); err != nil {
			return err
		}
	}
	// The control role is created by db/control-init on first start; give the
	// entrypoint's restart a moment, then prove the role can log in.
	if err := Retry(ctx, time.Minute, func() error {
		command := exec.CommandContext(ctx, "psql", "-h", "127.0.0.1", "-p", strconv.Itoa(s.Ports.Control), "-U", "gateway_control",
			"-d", "taskbound_gateway", "-Atc", "select 1")
		command.Env = append(os.Environ(), "PGPASSWORD="+s.Secrets["control"])
		return command.Run()
	}); err != nil {
		return fmt.Errorf("control role: %w", err)
	}
	if err := Retry(ctx, time.Minute, func() error {
		_, err := PSQL(ctx, s.Ports.Business, s.Secrets["postgres"], s.Database, "-v", "reader_password="+s.Secrets["reader"],
			"-v", "datasource_id="+s.DatasourceID, "-f", s.BusinessInitSQL)
		return err
	}); err != nil {
		return err
	}
	policy, err := filepath.Abs(filepath.Join(s.Repo, "config/object-store/taskgate-results-policy.json"))
	if err != nil {
		return err
	}
	script := `set -e
for i in $(seq 1 60); do mc alias set taskgate http://127.0.0.1:9000 "$MINIO_ROOT_USER" "$MINIO_ROOT_PASSWORD" >/dev/null 2>&1 && break; sleep 1; done
mc mb --ignore-existing --region us-east-1 taskgate/taskgate-results
mc anonymous set none taskgate/taskgate-results
sed 's/__TASKGATE_RESULT_BUCKET__/taskgate-results/g' /config/policy.json > /tmp/policy.json
mc admin user add taskgate taskgate-gateway "$OBJECT_SECRET"
mc admin policy create taskgate taskgate-result-artifacts /tmp/policy.json
mc admin policy attach taskgate taskgate-result-artifacts --user taskgate-gateway`
	_, err = Run(ctx, "docker", "run", "--rm", "--name", s.Prefix+"object-init", "--network", "container:"+s.Prefix+"object",
		"-e", "MC_CONFIG_DIR=/tmp/.mc", "-e", "MINIO_ROOT_USER=wpmart-admin", "-e", "MINIO_ROOT_PASSWORD="+s.Secrets["minio"],
		"-e", "OBJECT_SECRET="+s.Secrets["object"], "-v", policy+":/config/policy.json:ro",
		"--entrypoint", "/bin/sh", ObjectMCImage, "-ec", script)
	return err
}

// Retry repeats attempt every 2 s until it succeeds or limit passes.
func Retry(ctx context.Context, limit time.Duration, attempt func() error) error {
	deadline := time.Now().Add(limit)
	var err error
	for time.Now().Before(deadline) {
		if err = attempt(); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return err
}

// SchemaDigest computes the live reporting-view attestation the way
// evaluation/cmd/schema-digest does, from the Catalog at path (it may carry
// placeholder publication digests: the attestation does not read them).
func (s *Stack) SchemaDigest(ctx context.Context, path string) (string, error) {
	logical, err := catalog.Load(path)
	if err != nil {
		return "", fmt.Errorf("load Catalog: %w", err)
	}
	built, err := catalogschema.Build(logical)
	if err != nil {
		return "", err
	}
	connector, err := dataconnector.New(ctx, dataconnector.Config{
		DSN: s.ReaderDSN(), StatementTimeout: 30 * time.Second, ConnectTimeout: 10 * time.Second,
		MaxRows: 1, MaxConnections: 1, ExpectedSchema: built.Entries,
		ExpectedAttestation: dataconnector.ExpectedAttestation{DatasourceID: built.Source.DatasourceID,
			Database: built.Source.Database, User: built.Source.User, PostgreSQLMajorVersion: built.Source.PostgreSQLMajorVersion},
	})
	if err != nil {
		return "", err
	}
	defer connector.Close()
	attestation, err := connector.Attestation(ctx)
	if err != nil {
		return "", err
	}
	return attestation.SchemaDigest, nil
}

// StartOA starts oa-demo in its own cgroup.
func (s *Stack) StartOA(ctx context.Context, binDir, logDir string) (*Process, error) {
	group, err := NewCgroup(s.CgroupRoot, "oa"+s.CgroupSuffix, 4<<30)
	if err != nil {
		return nil, err
	}
	return StartProcess(ctx, group, []string{
		"OA_ADDR=127.0.0.1:" + strconv.Itoa(s.Ports.OA), "OA_SERVICE_TOKEN=" + s.Secrets["oa_service"],
		"OA_CALLBACK_SECRET=" + s.Secrets["oa_callback"], "OA_RECEIPT_KEY_ID=oa-ed25519-v1",
		"OA_RECEIPT_PRIVATE_KEY=" + s.Secrets["oa_private"], "OA_SESSION_SECRET=" + s.Secrets["oa_session"],
		"OA_ALICE_PASSWORD=" + s.Secrets["oa_alice"], "OA_BOB_PASSWORD=" + s.Secrets["oa_bob"],
		"GATEWAY_CALLBACK_URL=" + s.GatewayURL() + "/api/v1/oa/callback", "PUBLIC_OA_BASE_URL=" + s.OAURL(),
	}, filepath.Join(logDir, "oa-demo.log"), filepath.Join(binDir, "oa-demo"))
}

// GatewayEnv is the Gateway's environment for one Catalog and bundle directory.
func (s *Stack) GatewayEnv(catalogPath, bundleDir, tempDir string, extra ...string) []string {
	return append([]string{
		"GATEWAY_ADDR=127.0.0.1:" + strconv.Itoa(s.Ports.Gateway),
		fmt.Sprintf("CONTROL_POSTGRES_DSN=postgres://gateway_control:%s@127.0.0.1:%d/taskbound_gateway?sslmode=disable", s.Secrets["control"], s.Ports.Control),
		"CATALOG_PATH=" + catalogPath, "GATEWAY_DATA_KEY=" + s.Secrets["data_key"], "GATEWAY_DATA_KEY_ID=local-aes256-gcm-v1",
		"GATEWAY_RECEIPT_KEY_ID=gateway-ed25519-v1", "GATEWAY_RECEIPT_PRIVATE_KEY=" + s.Secrets["gateway_private"],
		"TASKBOUND_ALICE_TOKEN=" + s.Secrets["alice_token"], "TASKBOUND_CAROL_TOKEN=" + s.Secrets["carol_token"],
		"GATEWAY_ADMIN_TOKEN=" + s.Secrets["admin_token"], "TASKGATE_EXPERIMENT_CLASS=pilot",
		"GATEWAY_OBJECT_STORE_ENDPOINT=http://127.0.0.1:" + strconv.Itoa(s.Ports.Object), "GATEWAY_OBJECT_STORE_REGION=us-east-1",
		"GATEWAY_OBJECT_STORE_BUCKET=taskgate-results", "GATEWAY_OBJECT_STORE_ACCESS_KEY=taskgate-gateway",
		"GATEWAY_OBJECT_STORE_SECRET_KEY=" + s.Secrets["object"], "GATEWAY_OBJECT_STORE_PATH_STYLE=true",
		"GATEWAY_PUBLIC_BASE_URL=" + s.GatewayURL(), "GATEWAY_RESULT_TEMP_DIR=" + filepath.Join(tempDir, "results"),
		"TMPDIR=" + tempDir, "GATEWAY_SNAPSHOT_ARTIFACT_DIR=" + bundleDir,
		"GATEWAY_CONNECTOR_MAX_ROWS=100000000", "GATEWAY_CONNECTOR_STATEMENT_TIMEOUT=60m",
		"OA_SERVICE_TOKEN=" + s.Secrets["oa_service"], "OA_CALLBACK_SECRET=" + s.Secrets["oa_callback"],
		"OA_RECEIPT_KEY_ID=oa-ed25519-v1", "OA_RECEIPT_PUBLIC_KEY=" + s.Secrets["oa_public"],
		"OA_BASE_URL=" + s.OAURL(), "PUBLIC_OA_BASE_URL=" + s.OAURL(), "GATEWAY_DB_PASSWORD=" + s.Secrets["reader"],
	}, extra...)
}

// WaitReady polls /health/ready until it answers 2xx, the process exits or
// ctx ends.
func (s *Stack) WaitReady(ctx context.Context, gateway *Process, logPath string) error {
	client := &http.Client{Timeout: 5 * time.Second}
	for {
		select {
		case <-gateway.Done:
			return fmt.Errorf("Gateway exited during startup (%v; oom_kills=%d): %s", gateway.WaitErr,
				gateway.Group.Events()["oom_kill"], LogTail(logPath))
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		response, err := client.Get(s.GatewayURL() + "/health/ready")
		if err == nil {
			response.Body.Close()
			if response.StatusCode >= 200 && response.StatusCode < 300 {
				return nil
			}
		}
	}
}

// LogTail is the last 1,500 bytes of a log file.
func LogTail(path string) string {
	raw, _ := os.ReadFile(path)
	return Tail(string(raw), 1500)
}
