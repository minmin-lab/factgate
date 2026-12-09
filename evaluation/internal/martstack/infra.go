package martstack

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Images of the disposable environment (the same ones the sealed profiles use).
const (
	PostgresImage = "postgres@sha256:92620daddcd947f8d5ab5ba66e848702fe443d87fed30c4cea8e389fd78dfc55"
	ObjectImage   = "taskgate-object-store:RELEASE.2025-04-22T22-12-26Z"
	ObjectMCImage = "taskgate-object-store-mc:RELEASE.2025-04-16T18-13-26Z"
)

// Run runs a command and returns its combined output.
func Run(ctx context.Context, name string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, name, args...)
	output, err := command.CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, Tail(string(output), 2000))
	}
	return string(output), nil
}

// Tail keeps the last limit bytes of text.
func Tail(text string, limit int) string {
	text = strings.TrimSpace(text)
	if len(text) > limit {
		return "..." + text[len(text)-limit:]
	}
	return text
}

// RemoveContainers removes every container whose name starts with prefix,
// with its anonymous volumes.
func RemoveContainers(ctx context.Context, prefix string) {
	output, _ := Run(ctx, "docker", "ps", "-a", "--filter", "name=^"+prefix, "--format", "{{.Names}}")
	for _, name := range strings.Fields(output) {
		if strings.HasPrefix(name, prefix) {
			_, _ = Run(ctx, "docker", "rm", "-fv", name)
		}
	}
}

// WaitPostgres waits until PostgreSQL accepts TCP connections on port.
func WaitPostgres(ctx context.Context, port int, user string) error {
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		// pg_isready over TCP: the init-time server listens on the socket only.
		if _, err := Run(ctx, "pg_isready", "-h", "127.0.0.1", "-p", strconv.Itoa(port), "-U", user); err == nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("PostgreSQL on port %d did not become ready", port)
}

// PSQL runs a script file (or -c command) against a database as a superuser.
func PSQL(ctx context.Context, port int, password, database string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "psql", append([]string{"-h", "127.0.0.1", "-p", strconv.Itoa(port),
		"-U", "postgres", "-d", database, "-v", "ON_ERROR_STOP=1", "-X", "-q"}, args...)...)
	command.Env = append(os.Environ(), "PGPASSWORD="+password)
	output, err := command.CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("psql %s: %w: %s", strings.Join(args, " "), err, Tail(string(output), 2000))
	}
	return string(output), nil
}

// Cgroup is a memory-limited cgroup v2 leaf for one measured process.
type Cgroup struct{ Path string }

func sudoWrite(path, value string) error {
	command := exec.Command("sudo", "-n", "tee", path)
	command.Stdin = strings.NewReader(value)
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("write %s: %w: %s", path, err, output)
	}
	return nil
}

// NewCgroup creates (or recreates) root/name with memory.max and no swap.
func NewCgroup(root, name string, memoryMax int64) (*Cgroup, error) {
	if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
		if output, err := exec.Command("sudo", "-n", "mkdir", root).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("create %s: %w: %s", root, err, output)
		}
	}
	if err := sudoWrite(root+"/cgroup.subtree_control", "+memory"); err != nil {
		return nil, err
	}
	path := filepath.Join(root, name)
	_ = exec.Command("sudo", "-n", "rmdir", path).Run()
	if output, err := exec.Command("sudo", "-n", "mkdir", path).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("create %s: %w: %s", path, err, output)
	}
	if err := sudoWrite(path+"/memory.max", strconv.FormatInt(memoryMax, 10)); err != nil {
		return nil, err
	}
	_ = sudoWrite(path+"/memory.swap.max", "0")
	return &Cgroup{Path: path}, nil
}

// Read returns one integer control file of the group (0 when unreadable).
func (group *Cgroup) Read(name string) int64 {
	if group == nil {
		return 0
	}
	raw, err := os.ReadFile(filepath.Join(group.Path, name))
	if err != nil {
		return 0
	}
	value, _ := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	return value
}

// Events returns memory.events.
func (group *Cgroup) Events() map[string]int64 {
	out := map[string]int64{}
	if group == nil {
		return out
	}
	raw, err := os.ReadFile(filepath.Join(group.Path, "memory.events"))
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 {
			out[fields[0]], _ = strconv.ParseInt(fields[1], 10, 64)
		}
	}
	return out
}

// Remove deletes the (empty) group.
func (group *Cgroup) Remove() {
	if group != nil {
		_ = exec.Command("sudo", "-n", "rmdir", group.Path).Run()
	}
}

// RemoveCgroups removes root/name for every name, then root itself when empty.
func RemoveCgroups(root string, names ...string) {
	for _, name := range names {
		(&Cgroup{Path: filepath.Join(root, name)}).Remove()
	}
}

// Process is a measured child: it is moved into its cgroup before it execs,
// so all of its memory is charged there, and its VmHWM is sampled once a
// second because /proc disappears when it exits.
type Process struct {
	cmd      *exec.Cmd
	Group    *Cgroup
	started  time.Time
	mu       sync.Mutex
	hwm      int64
	rss      int64
	Done     chan struct{}
	WaitErr  error
	exitedAt time.Time
}

// StartProcess starts binary in group with env, logging to logPath.
func StartProcess(ctx context.Context, group *Cgroup, env []string, logPath, binary string, args ...string) (*Process, error) {
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return nil, err
	}
	script := `echo $$ | sudo -n tee "$WPMART_CGROUP/cgroup.procs" >/dev/null || exit 97; exec "$0" "$@"`
	command := exec.CommandContext(ctx, "bash", append([]string{"-c", script, binary}, args...)...)
	command.Env = append(append([]string{}, env...), "WPMART_CGROUP="+group.Path, "PATH="+os.Getenv("PATH"),
		"HOME="+os.Getenv("HOME"))
	command.Stdout, command.Stderr = logFile, logFile
	command.WaitDelay = 10 * time.Second
	proc := &Process{cmd: command, Group: group, Done: make(chan struct{})}
	proc.started = time.Now()
	if err := command.Start(); err != nil {
		logFile.Close()
		return nil, err
	}
	go func() {
		proc.WaitErr = command.Wait()
		proc.exitedAt = time.Now()
		logFile.Close()
		close(proc.Done)
	}()
	go proc.sample()
	return proc, nil
}

func (proc *Process) sample() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		proc.readStatus()
		select {
		case <-proc.Done:
			return
		case <-ticker.C:
		}
	}
}

func (proc *Process) readStatus() {
	file, err := os.Open(fmt.Sprintf("/proc/%d/status", proc.cmd.Process.Pid))
	if err != nil {
		return
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		value, _ := strconv.ParseInt(fields[1], 10, 64)
		proc.mu.Lock()
		switch fields[0] {
		case "VmHWM:":
			if value*1024 > proc.hwm {
				proc.hwm = value * 1024
			}
		case "VmRSS:":
			proc.rss = value * 1024
		}
		proc.mu.Unlock()
	}
}

// Memory returns current RSS, peak RSS (VmHWM) and the cgroup's memory.peak.
func (proc *Process) Memory() (rss, hwm, cgroupPeak int64) {
	proc.readStatus()
	proc.mu.Lock()
	defer proc.mu.Unlock()
	return proc.rss, proc.hwm, proc.Group.Read("memory.peak")
}

// Wait waits for the process, stopping it when ctx ends first.
func (proc *Process) Wait(ctx context.Context) error {
	select {
	case <-proc.Done:
		return proc.WaitErr
	case <-ctx.Done():
		proc.Stop()
		return ctx.Err()
	}
}

// Stop interrupts the process and kills it after 15 s. Nil-safe.
func (proc *Process) Stop() {
	if proc == nil || proc.cmd.Process == nil {
		return
	}
	select {
	case <-proc.Done:
		return
	default:
	}
	_ = proc.cmd.Process.Signal(os.Interrupt)
	select {
	case <-proc.Done:
	case <-time.After(15 * time.Second):
		_ = proc.cmd.Process.Kill()
		<-proc.Done
	}
}

// DirBytes sums the regular files below path.
func DirBytes(path string) (int64, map[string]int64) {
	var total int64
	files := map[string]int64{}
	_ = filepath.Walk(path, func(name string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			total += info.Size()
			files[filepath.Base(name)] = info.Size()
		}
		return nil
	})
	return total, files
}
