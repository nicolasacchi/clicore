package output

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestAgentMode(t *testing.T) {
	cases := map[string]bool{"1": true, "true": true, "yes": true, "": false, "0": false, "false": false}
	for v, want := range cases {
		t.Setenv("CLAUDECODE", v)
		if got := AgentMode(); got != want {
			t.Errorf("CLAUDECODE=%q: AgentMode=%v want %v", v, got, want)
		}
	}
}

func TestResolveLimit(t *testing.T) {
	t.Setenv("CLAUDECODE", "")
	if got := ResolveLimit(0); got != 0 {
		t.Errorf("human unbounded: got %d", got)
	}
	if got := ResolveLimit(25); got != 25 {
		t.Errorf("explicit limit wins: got %d", got)
	}
	t.Setenv("CLAUDECODE", "1")
	if got := ResolveLimit(0); got != AgentRowCap {
		t.Errorf("agent default cap: got %d want %d", got, AgentRowCap)
	}
	if got := ResolveLimit(10); got != 10 {
		t.Errorf("explicit limit wins even for agent: got %d", got)
	}
}

func TestCapRows(t *testing.T) {
	rows := []int{1, 2, 3, 4, 5}
	if got, trunc := CapRows(rows, 0); trunc || len(got) != 5 {
		t.Errorf("limit 0 = unbounded: got %v trunc=%v", got, trunc)
	}
	if got, trunc := CapRows(rows, 10); trunc || len(got) != 5 {
		t.Errorf("limit > len: got %v trunc=%v", got, trunc)
	}
	got, trunc := CapRows(rows, 3)
	if !trunc || len(got) != 3 {
		t.Errorf("limit < len should truncate: got %v trunc=%v", got, trunc)
	}
}

func TestCapAgentArray(t *testing.T) {
	arr := func(n int) []byte {
		xs := make([]int, n)
		b, _ := json.Marshal(xs)
		return b
	}
	count := func(b []byte) int {
		var a []json.RawMessage
		_ = json.Unmarshal(b, &a)
		return len(a)
	}

	t.Setenv("CLAUDECODE", "")
	// human, no limit -> unbounded (no cap)
	if got := CapAgentArray(arr(250), 0); count(got) != 250 {
		t.Errorf("human unbounded should not cap: got %d", count(got))
	}
	// explicit limit caps even for human
	if got := CapAgentArray(arr(250), 10); count(got) != 10 {
		t.Errorf("explicit limit should cap: got %d", count(got))
	}
	// explicit limit larger than data -> no change
	if got := CapAgentArray(arr(5), 10); count(got) != 5 {
		t.Errorf("limit>len no-op: got %d", count(got))
	}

	t.Setenv("CLAUDECODE", "1")
	// agent, no limit -> AgentRowCap
	if got := CapAgentArray(arr(250), 0); count(got) != AgentRowCap {
		t.Errorf("agent default cap: got %d want %d", count(got), AgentRowCap)
	}
	// agent with explicit larger limit -> respected
	if got := CapAgentArray(arr(250), 200); count(got) != 200 {
		t.Errorf("explicit limit wins over agent cap: got %d", count(got))
	}
	// non-array passes through
	obj := []byte(`{"data":1}`)
	if got := CapAgentArray(obj, 0); string(got) != string(obj) {
		t.Errorf("object should pass through: %s", got)
	}
}

func TestTruncatedMarker(t *testing.T) {
	var m map[string]any
	if err := json.Unmarshal(TruncatedMarker(3, 9), &m); err != nil {
		t.Fatal(err)
	}
	if m["truncated"] != true || m["shown"] != float64(3) || m["total"] != float64(9) {
		t.Errorf("marker = %#v", m)
	}
}

func TestCapAgentArrayHint(t *testing.T) {
	t.Setenv("CLAUDECODE", "1")
	arr := []byte("[" + strings.Repeat("1,", 249) + "1]")
	var buf bytes.Buffer
	_ = capAgentArray(arr, 0, "max-results", &buf)
	got := buf.String()
	for _, want := range []string{"100 of 250", "--max-results N (N > 100, up to 250)"} {
		if !strings.Contains(got, want) {
			t.Errorf("hint %q missing %q", got, want)
		}
	}
	buf.Reset()
	_ = capAgentArray(arr, 0, "", &buf)
	if strings.Contains(got+buf.String(), "--limit 0") || strings.Contains(buf.String(), "--limit") {
		t.Errorf("default hint must not name a flag or claim --limit 0: %q", buf.String())
	}
	// the hint is true: an explicit larger limit returns more rows
	buf.Reset()
	if out := capAgentArray(arr, 250, "limit", &buf); buf.Len() != 0 || !bytes.Equal(out, arr) {
		t.Errorf("explicit limit 250 should return everything silently")
	}
}

// With quiet the rows are still capped, but stderr stays empty.
func TestCapAgentArrayFlagQuiet(t *testing.T) {
	t.Setenv("CLAUDECODE", "1")
	rows := make([]int, AgentRowCap+1)
	arr, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	for _, quiet := range []bool{false, true} {
		orig := os.Stderr
		f, err := os.CreateTemp(t.TempDir(), "stderr")
		if err != nil {
			t.Fatal(err)
		}
		os.Stderr = f
		out := CapAgentArrayFlagQuiet(arr, 0, "limit", quiet)
		os.Stderr = orig
		f.Close()

		var got []int
		if err := json.Unmarshal(out, &got); err != nil || len(got) != AgentRowCap {
			t.Errorf("quiet=%v: got %d rows (%v), want %d", quiet, len(got), err, AgentRowCap)
		}
		note, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		if printed := len(note) > 0; printed == quiet {
			t.Errorf("quiet=%v: stderr = %q", quiet, note)
		}
	}
}
