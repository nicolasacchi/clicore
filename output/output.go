// Package output centralizes the fleet's agent-output conventions so every tool
// inherits CLAUDECODE row caps + a truncated marker for free.
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"golang.org/x/term"
)

// AgentRowCap is the default row cap applied to LLM (CLAUDECODE) callers.
const AgentRowCap = 100

// AgentMode reports CLAUDECODE=1 (an LLM caller such as Claude Code).
func AgentMode() bool {
	v := os.Getenv("CLAUDECODE")
	return v != "" && v != "0" && v != "false"
}

// IsJSON forces JSON when --json, --jq, or piped (non-TTY) stdout.
func IsJSON(jsonFlag bool, jqFilter string) bool {
	return jsonFlag || jqFilter != "" || !term.IsTerminal(int(os.Stdout.Fd()))
}

// ResolveLimit returns the effective row cap: an explicit --limit (>0) always
// wins; otherwise CLAUDECODE callers get AgentRowCap, humans get 0 (unbounded).
func ResolveLimit(userLimit int) int {
	if userLimit > 0 {
		return userLimit
	}
	if AgentMode() {
		return AgentRowCap
	}
	return 0
}

// CapRows truncates rows to limit and reports whether truncation occurred.
func CapRows[T any](rows []T, limit int) ([]T, bool) {
	if limit <= 0 || len(rows) <= limit {
		return rows, false
	}
	return rows[:limit], true
}

// TruncatedMarker is the canonical envelope appended when rows were capped.
func TruncatedMarker(shown, total int) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"truncated": true, "shown": shown, "total": total})
	return b
}

// CapAgentArray is a drop-in for a tool's JSON output chokepoint: if data is a
// JSON array longer than the effective limit, it returns the first N elements
// (shape preserved — still an array, so --jq keeps working) and notes the
// truncation on stderr. The effective limit is ResolveLimit(userLimit): an
// explicit --limit (>0) always wins, otherwise CLAUDECODE callers get
// AgentRowCap and humans are unbounded. Non-array data (objects, scalars) and
// already-small arrays pass through unchanged. Pass the tool's own --limit flag
// value (0 when unset).
//
// The hint printed on truncation does not name a flag (some tools have none);
// use CapAgentArrayFlag to name the caller's own flag.
func CapAgentArray(data []byte, userLimit int) []byte {
	return capAgentArray(data, userLimit, "", os.Stderr)
}

// CapAgentArrayFlag is CapAgentArray with the caller's limit flag name (without
// the leading dashes, e.g. "limit" or "max-results"), so the stderr hint names a
// flag that exists and works: an explicit value > 0 always overrides the agent
// cap (see ResolveLimit), so the hint asks for N larger than the rows shown and
// reports the total.
func CapAgentArrayFlag(data []byte, userLimit int, flagName string) []byte {
	return CapAgentArrayFlagQuiet(data, userLimit, flagName, false)
}

// CapAgentArrayFlagQuiet is CapAgentArrayFlag for tools with a --quiet flag:
// with quiet set the rows are still capped but nothing is printed on stderr, so
// output piped with 2>&1 stays valid JSON.
func CapAgentArrayFlagQuiet(data []byte, userLimit int, flagName string, quiet bool) []byte {
	w := io.Writer(os.Stderr)
	if quiet {
		w = io.Discard
	}
	return capAgentArray(data, userLimit, flagName, w)
}

func capAgentArray(data []byte, userLimit int, flagName string, w io.Writer) []byte {
	limit := ResolveLimit(userLimit)
	if limit <= 0 {
		return data
	}
	var arr []json.RawMessage
	if json.Unmarshal(data, &arr) != nil || len(arr) <= limit {
		return data
	}
	capped, err := json.Marshal(arr[:limit])
	if err != nil {
		return data
	}
	if flagName != "" {
		fmt.Fprintf(w, "note: output capped to %d of %d rows; pass --%s N (N > %d, up to %d) for more\n", limit, len(arr), flagName, limit, len(arr))
	} else {
		fmt.Fprintf(w, "note: output capped to %d of %d rows; pass the tool's row-limit flag with N > %d (up to %d) for more\n", limit, len(arr), limit, len(arr))
	}
	return capped
}
