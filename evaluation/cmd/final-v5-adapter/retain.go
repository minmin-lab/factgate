package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"taskbound.local/agent-data-gateway/evaluation/internal/experiment"
)

// ToolRetainDirEnv names the directory where a tool-run adapter keeps the
// tool's own record and log of every operation, whatever happens to the
// sample afterwards (adapter validation, the runner's sample validation, the
// finalizer). The launchers set it next to the segment's raw JSONL. Without
// it the files go under the system temporary directory, which is never
// cleaned by the adapter.
const ToolRetainDirEnv = "TASKGATE_FINAL_V5_TOOL_RETAIN_DIR"

// retainToolFiles copies the named files of a tool's scratch directory into
// <retain>/<segment>/<sample id>/ before the scratch directory is removed.
// Missing files are skipped (a tool that died early wrote no record); a copy
// error is returned, and the caller fails the sample rather than lose the
// files silently.
func retainToolFiles(segment string, operation experiment.AdapterOperation, scratch string, names ...string) (string, error) {
	root := strings.TrimSpace(os.Getenv(ToolRetainDirEnv))
	if root == "" {
		root = filepath.Join(os.TempDir(), "taskgate-tool-retained")
	}
	target := filepath.Join(root, segment, filepath.Base(operation.SampleID))
	if err := os.MkdirAll(target, 0o700); err != nil {
		return "", err
	}
	for _, name := range names {
		source := filepath.Join(scratch, name)
		info, err := os.Stat(source)
		if err != nil || info.IsDir() {
			continue
		}
		if err := copyFile(source, filepath.Join(target, filepath.Base(name))); err != nil {
			return "", fmt.Errorf("retain %s: %w", name, err)
		}
	}
	return target, nil
}

func copyFile(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
