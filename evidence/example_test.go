package evidence_test

import (
	"fmt"
	"os"

	"github.com/nicolasacchi/clicore/evidence"
	"github.com/nicolasacchi/clicore/output"
)

// A list command that got as many rows as it asked for: that is not a proof
// that there are no others.
func Example() {
	rows, limit := []byte(`[1,2,3]`), 3

	ev := evidence.New("tool", "v1.0.0", "tool items list")
	ev.Observe(evidence.Below("limit", 3, limit).Flag("--limit"))

	out, err := output.Render(ev, rows, output.RenderOptions{Envelope: true})
	fmt.Println(string(out), err)

	// The same answer for a caller that only gets the rows (--raw).
	_, err = output.Render(ev, rows, output.RenderOptions{Guard: evidence.Guard{RawForm: "--raw"}})
	fmt.Println(err)
	// Output:
	// {"ok":true,"meta":{"tool":"tool","version":"v1.0.0","command":"tool items list","complete":"unknown","reason":"as many rows as the limit of 3: there may be more","shown":3,"cut_by":"limit","sampled":"unknown","next":"--limit N (N > 3)"},"data":[1,2,3]} <nil>
	// no data printed: the answer may be cut (limit: as many rows as the limit of 3: there may be more) and --raw output cannot show it — pass --limit N (N > 3), or --allow-partial to print the rows as they are
}

// Asking for one row more settles the question.
func ExampleProbe() {
	fetch := func(limit int) []string { return []string{"a", "b", "c", "d"}[:min(limit, 4)] }

	rows, c := evidence.TrimProbe("limit", fetch(evidence.Probe(3)), 3)
	ev := evidence.New("tool", "v1.0.0", "tool items list")
	ev.Observe(c)
	fmt.Println(rows, ev.Meta().Complete, "-", ev.Meta().Reason)
	// Output: [a b c] no - more than the limit of 3 rows exist
}

// The tool's own cap is not a fact about the source: it has its own method.
func ExampleEvidence_CapTo() {
	ev := evidence.New("tool", "v1.0.0", "tool items list")
	ev.Observe(evidence.NoNextPage(412))
	ev.CapTo("agent_cap", 412, output.AgentRowCap, "--limit")
	m := ev.Meta()
	fmt.Fprintln(os.Stdout, m.Complete, m.Reason, m.Next)
	// Output: no 100 of 412 rows shown --limit 412
}
