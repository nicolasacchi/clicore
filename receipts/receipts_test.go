package receipts

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nicolasacchi/clicore/evidence"
)

// on points receipts at a new state directory and returns the file path.
func on(t *testing.T) string {
	t.Helper()
	old := maxWait
	maxWait = 30 * time.Second // a busy machine must not lose the line under test
	t.Cleanup(func() { maxWait = old })
	dir := t.TempDir()
	t.Setenv(EnvVar, "1")
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv(sessionVar, "")
	return filepath.Join(dir, "clicore", "receipts.jsonl")
}

func lines(t *testing.T, path string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for l := range strings.Lines(string(b)) {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil || !strings.HasSuffix(l, "\n") {
			t.Fatalf("broken line %q: %v", l, err)
		}
		out = append(out, m)
	}
	return out
}

func TestOffUnlessAskedFor(t *testing.T) {
	path := on(t)
	for _, v := range []string{"", "0", "false", "off", "no", "2"} {
		t.Setenv(EnvVar, v)
		if Enabled() {
			t.Errorf("%s=%q must be off", EnvVar, v)
		}
		Start("tool", "v1").Finish(0)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Errorf("something was created while off: %v", err)
	}
	for _, v := range []string{"1", "true", "ON", "yes"} {
		t.Setenv(EnvVar, v)
		if !Enabled() {
			t.Errorf("%s=%q must be on", EnvVar, v)
		}
	}
}

func TestReceiptLine(t *testing.T) {
	path := on(t)
	t.Setenv(sessionVar, "abc-123")
	c := Start("tool", "v1.2.3")
	c.SetCommand("tool items list", []string{"limit", "jq"})
	ev := evidence.New("tool", "v1.2.3", "tool items list")
	ev.Observe(evidence.OfTotal("limit", 1, 2))
	c.SetEvidence(ev)
	c.AddOutput(40)
	c.AddOutput(2)
	c.Finish(3)
	c.Finish(0) // a second Finish is ignored

	got := lines(t, path)
	if len(got) != 1 {
		t.Fatalf("%d lines", len(got))
	}
	r := got[0]
	want := map[string]any{"tool": "tool", "version": "v1.2.3", "command": "tool items list",
		"exit_code": 3.0, "complete": "no", "output_bytes": 42.0, "session_id": "abc-123"}
	for k, v := range want {
		if r[k] != v {
			t.Errorf("%s = %v, want %v", k, r[k], v)
		}
	}
	if fmt.Sprint(r["flags"]) != "[jq limit]" {
		t.Errorf("flags = %v", r["flags"])
	}
	if _, err := time.Parse(time.RFC3339, r["time"].(string)); err != nil {
		t.Error(err)
	}
	if _, ok := r["duration_ms"].(float64); !ok || len(r) != 10 {
		t.Errorf("unexpected fields: %v", r)
	}
	for p, perm := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != perm {
			t.Errorf("%s: %v %v", p, fi.Mode(), err)
		}
	}
}

func TestNothingStatedIsNotAClaim(t *testing.T) {
	path := on(t)
	Start("tool", "v1").Finish(0)
	r := lines(t, path)[0]
	if r["complete"] != "unknown" {
		t.Errorf("complete = %v", r["complete"])
	}
	for _, k := range []string{"output_bytes", "session_id", "command", "flags"} {
		if v, ok := r[k]; ok {
			t.Errorf("%s = %v, but nothing was stated", k, v)
		}
	}
}

// A tool that passes too much must still not leak a value.
func TestValuesAreDropped(t *testing.T) {
	path := on(t)
	t.Setenv(sessionVar, "s3cret value\n")
	c := Start("tool", "v1")
	c.SetCommand("tool query SELECT secret FROM t", []string{"--api-key=s3cret", "query", "s3cret; DROP", "https://s3cret.example", ""})
	c.Finish(0)
	c = Start("tool", "v1")
	c.SetCommand("tool get https://s3cret.example/x", nil)
	c.Finish(0)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "s3cret") || strings.Contains(string(b), "SELECT") {
		t.Errorf("leaked: %s", b)
	}
	if got := fmt.Sprint(lines(t, path)[0]["flags"]); got != "[api-key query]" {
		t.Errorf("flags = %s", got)
	}
}

func TestFailuresAreSilentAndQuick(t *testing.T) {
	try := func(name string) {
		t.Helper()
		start := time.Now()
		Start("tool", "v1").Finish(0)
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s took %v", name, d)
		}
	}
	path := on(t)
	if err := os.WriteFile(filepath.Dir(path), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	try("state directory is a file")

	path = on(t)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	try("receipts file is a directory")

	path = on(t)
	target := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err == nil {
		try("symlink")
		if b, _ := os.ReadFile(target); len(b) != 0 {
			t.Error("wrote through a symlink")
		}
	}

	on(t)
	t.Setenv("XDG_STATE_HOME", "relative/dir") // the XDG spec says to ignore it
	t.Setenv("HOME", t.TempDir())
	try("relative XDG_STATE_HOME")
	if _, err := os.Stat("relative"); err == nil {
		t.Error("wrote under the working directory")
	}
}

func TestSlowDiskDoesNotHoldTheCommand(t *testing.T) {
	on(t)
	release := make(chan struct{})
	defer close(release)
	start := time.Now()
	within(20*time.Millisecond, func() { <-release })
	if d := time.Since(start); d > time.Second {
		t.Errorf("waited %v", d)
	}
}

func TestNilCall(t *testing.T) {
	var c *Call
	c.SetCommand("x", nil)
	c.SetEvidence(nil)
	c.AddOutput(1)
	c.Finish(0)
}

func TestRotationKeepsTheSizeBounded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "receipts.jsonl")
	line := []byte(strings.Repeat("x", 99) + "\n")
	for range 100 {
		if err := appendLine(path, line, 1000); err != nil {
			t.Fatal(err)
		}
	}
	var total int64
	for _, p := range []string{path, path + ".1"} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Size() > 1100 {
			t.Errorf("%s has %d bytes", p, fi.Size())
		}
		total += fi.Size()
	}
	if total < 1000 {
		t.Errorf("only %d bytes kept: rotation dropped more than the old file", total)
	}
}

const helperVar = "CLICORE_RECEIPTS_TEST_HELPER"

// TestHelper is the child process of TestManyProcesses.
func TestHelper(t *testing.T) {
	path := os.Getenv(helperVar)
	if path == "" {
		t.Skip("child process only")
	}
	for i := range 50 {
		line := fmt.Sprintf(`{"pid":%d,"i":%d,"pad":%q}`+"\n", os.Getpid(), i, strings.Repeat("p", 300))
		if err := appendLine(path, []byte(line), 100_000); err != nil {
			t.Fatal(err)
		}
	}
}

// 8 processes write 400 lines, about 140 kB, with a limit of 100 kB: one
// rotation, no lost and no mixed line.
func TestManyProcesses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "receipts.jsonl")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			cmd := exec.Command(os.Args[0], "-test.run=^TestHelper$")
			cmd.Env = append(os.Environ(), helperVar+"="+path)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%v: %s", err, out)
			}
		})
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, p := range []string{path, path + ".1"} {
		for _, m := range lines(t, p) {
			seen[fmt.Sprint(m["pid"], "/", m["i"])] = true
		}
	}
	if len(seen) != 400 {
		t.Errorf("%d of 400 lines found", len(seen))
	}
}

func BenchmarkFinish(b *testing.B) {
	b.Setenv(EnvVar, "1")
	b.Setenv("XDG_STATE_HOME", b.TempDir())
	for b.Loop() {
		c := Start("tool", "v1")
		c.SetCommand("tool items list", []string{"limit", "jq"})
		c.Finish(0)
	}
}
