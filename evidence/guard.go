package evidence

import (
	"fmt"

	"github.com/nicolasacchi/clicore/cierrors"
)

// Guard refuses to print a cut answer in a form that cannot say that it is cut.
// It is for callers that asked for raw data (--raw, --jq, --csv): their next
// step reads the rows only, and a note on stderr or an exit code is lost in a
// pipe.
type Guard struct {
	RawForm      string // the flag that asked for raw data; empty: the guard is off
	AllowPartial bool   // --allow-partial
}

// Check returns an error (kind "incomplete", exit code 3) if the answer is cut,
// or may be, by a limit that the caller did not choose ([Coverage.Chosen]) and
// the caller did not accept a partial answer. Call it before printing anything.
// An answer that is only unknown passes, and so does a sampled one: no flag
// would complete it.
func (g Guard) Check(e *Evidence) error {
	if g.RawForm == "" || g.AllowPartial || e == nil || e.silent.cutBy == "" {
		return nil
	}
	c := e.complete(e.silent)
	verb := "is"
	if c.state == Unknown {
		verb = "may be"
	}
	fix := "narrow the query"
	if next := c.next(); next != "" {
		fix = "pass " + next
	}
	return &cierrors.APIError{
		Kind:   "incomplete",
		Detail: fmt.Sprintf("no data printed: the answer %s cut (%s: %s) and %s output cannot show it", verb, c.cutBy, c.reason, g.RawForm),
		Hint:   fix + ", or --allow-partial to print the rows as they are",
	}
}
