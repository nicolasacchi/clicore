// Package evidence is the contract by which a tool states whether its answer is
// complete, so that a reader does not take a cut list for the whole of it.
//
// The default is unknown. A tool cannot set "complete" itself: it reports facts
// about the rows it got (a [Coverage]), and only a fact that proves the answer
// whole gives yes. As many rows as the limit asked for is never such a proof.
//
//	ev := evidence.New("tool", version, "tool items list")
//	ev.Observe(evidence.Below("limit", len(rows), limit))
//
// The output package prints the statement next to the data (output.Render).
package evidence

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// State is a three-valued answer. The zero value is Unknown.
type State uint8

// The values of a State.
const (
	Unknown State = iota
	Yes
	No
)

func (s State) String() string {
	switch s {
	case Yes:
		return "yes"
	case No:
		return "no"
	}
	return "unknown"
}

// MarshalText writes yes, no or unknown.
func (s State) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// UnmarshalText reads anything that is not yes or no as Unknown.
func (s *State) UnmarshalText(b []byte) error {
	switch string(b) {
	case "yes":
		*s = Yes
	case "no":
		*s = No
	default:
		*s = Unknown
	}
	return nil
}

// Empty says what an answer without rows means.
type Empty string

// The values of an Empty.
const (
	EmptyUnknown Empty = "unknown" // nobody can tell: the default
	EmptyZero    Empty = "zero"    // the source looked, and the count is zero
	EmptyNoData  Empty = "no_data" // the source has nothing: says nothing about the count
)

// Coverage is one fact about how much of the whole answer the rows are. Make it
// with one of the functions below; the zero value proves nothing.
type Coverage struct {
	state    State
	reason   string
	cutBy    string
	shown    int
	total    int
	hasShown bool
	hasTotal bool
	chosen   bool
	capped   bool   // made by CapTo: the reason is written when the total is known
	more     string // what to pass for the rest
	flag     string // or the flag that takes the number of rows
}

// More names what to pass to get past this limit, for example "--rows 0" or
// "--cursor abc". It is printed as next when this limit cut the answer.
func (c Coverage) More(pass string) Coverage {
	c.more = pass
	return c
}

// Flag is [Coverage.More] for a flag that takes the number of rows, for example
// "--limit": the number is filled in when the total is known.
func (c Coverage) Flag(name string) Coverage {
	c.flag = name
	return c
}

// Chosen records whether the caller set this limit (the flag was given, or the
// limit is in the query). A [Guard] only stops cuts that the caller did not
// choose.
func (c Coverage) Chosen(chosen bool) Coverage {
	c.chosen = chosen
	return c
}

// next is what to pass to get the rest, "" when nothing was cut or known.
func (c Coverage) next() string {
	switch {
	case c.cutBy == "":
		return ""
	case c.more != "" || c.flag == "":
		return c.more
	case c.hasTotal && c.total > c.shown:
		return fmt.Sprintf("%s %d", c.flag, c.total)
	case !c.hasShown:
		return c.flag + " N"
	}
	return fmt.Sprintf("%s N (N > %d)", c.flag, c.shown)
}

// coverage makes a fact. Without a row count (shown is negative) a proof that
// the answer is whole is worth nothing, but a cut is still a cut.
func coverage(s State, shown int, cutBy, reason string) Coverage {
	if shown >= 0 {
		return Coverage{state: s, reason: reason, cutBy: cutBy, shown: shown, hasShown: true}
	}
	if s == Yes || reason == "" {
		return Coverage{reason: "the number of rows is not known"}
	}
	return Coverage{state: s, reason: reason, cutBy: cutBy}
}

// wayOut reports whether the fact says how to get the rest.
func (c Coverage) wayOut() bool { return c.more != "" || c.flag != "" }

// compare orders facts by how much they say against the answer: above 0 when c
// counts more than o. Among cuts of the same certainty the one that left fewer
// rows wins, because the way past it is what the caller needs first. The order
// is total, so it never matters which fact came first.
func (c Coverage) compare(o Coverage) int {
	yes := func(a, b bool) int {
		switch {
		case a == b:
			return 0
		case a:
			return 1
		}
		return -1
	}
	return cmp.Or(
		cmp.Compare(rank(c.state), rank(o.state)),
		yes(c.cutBy != "", o.cutBy != ""),
		yes(c.reason != "", o.reason != ""),
		yes(c.hasShown, o.hasShown),
		cmp.Compare(o.shown, c.shown),
		yes(c.wayOut(), o.wayOut()),
		yes(!c.chosen, !o.chosen),
		yes(c.capped, o.capped),
		cmp.Compare(o.cutBy, c.cutBy),
		cmp.Compare(o.reason, c.reason),
		cmp.Compare(o.more, c.more),
		cmp.Compare(o.flag, c.flag),
	)
}

// Below compares the rows that came back with the limit that was asked for:
// fewer rows prove that nothing was left out, exactly the limit proves nothing
// (see [Probe] for a way to know). by names the limit, for example "limit".
// Without a limit (0 or less) there is nothing to compare, so the result is
// unknown: use another fact.
//
// It holds only for a source that fills its pages. If a page can come back short
// while more rows exist (filtered after paging, a timeout), use the source's
// next-page mark instead. And the limit must be the one that was applied: a
// source with a cap of its own can answer a larger limit with fewer rows, so
// observe that cap too (see [MaybeCut]).
func Below(by string, shown, limit int) Coverage {
	switch {
	case shown < 0:
		return coverage(Unknown, shown, "", "")
	case limit <= 0:
		return coverage(Unknown, shown, "", "no limit was set, and the source did not say if there is more")
	case shown < limit:
		return coverage(Yes, shown, "", fmt.Sprintf("%d rows came back for a limit of %d", shown, limit))
	case shown > limit:
		return MaybeCut(by, shown, fmt.Sprintf("%d rows came back for a limit of %d: the source did not apply it", shown, limit))
	}
	return MaybeCut(by, shown, fmt.Sprintf("as many rows as the limit of %d: there may be more", limit))
}

// OfTotal compares the rows with the total that the source reported. Do not
// pass a 0 that only means that the source gave no total.
func OfTotal(by string, shown, total int) Coverage {
	switch {
	case shown < 0:
		c := coverage(Unknown, shown, "", "")
		c.total, c.hasTotal = max(total, 0), total >= 0
		return c
	case shown > total:
		// The total is wrong, so it is not kept.
		return coverage(Unknown, shown, "", fmt.Sprintf("%d rows came back, but the source reported a total of %d", shown, total))
	}
	c := coverage(Yes, shown, "", fmt.Sprintf("the source reported a total of %d", total))
	if shown < total {
		c = coverage(No, shown, named(by), fmt.Sprintf("%d of %d rows shown", shown, total))
	}
	c.total, c.hasTotal = total, true
	return c
}

// NoNextPage is for a source that said there is no next page after these rows.
func NoNextPage(shown int) Coverage {
	return coverage(Yes, shown, "", "the source reported no next page")
}

// NextPage is for a source that said there is another page. by names what
// stopped the tool from reading it.
func NextPage(by string, shown int) Coverage {
	return coverage(No, shown, named(by), "the source reported another page")
}

// Whole claims a complete answer for a reason that no other function covers,
// for example "the endpoint returns the whole list". The reason is printed;
// without one the claim is ignored.
func Whole(shown int, reason string) Coverage {
	if strings.TrimSpace(reason) == "" {
		return coverage(Unknown, shown, "", "said to be complete without a reason")
	}
	return coverage(Yes, shown, "", reason)
}

// Cut is for an answer known to be cut for a reason other than a limit or a
// page, for example "timeout" or "retention".
func Cut(by string, shown int) Coverage {
	return coverage(No, shown, named(by), "cut by "+named(by))
}

// MaybeCut is for an answer that may be cut, for example because it has exactly
// as many rows as a limit the source applies by itself.
func MaybeCut(by string, shown int, reason string) Coverage {
	if strings.TrimSpace(reason) == "" {
		reason = "may be cut by " + named(by)
	}
	return coverage(Unknown, shown, named(by), reason)
}

func named(by string) string {
	if by == "" {
		return "unspecified"
	}
	return by
}

// Probe is the limit to ask the source for in order to know if there is more
// than limit: one row more. Give the rows that come back to [TrimProbe].
func Probe(limit int) int {
	if limit <= 0 {
		return limit
	}
	return limit + 1
}

// TrimProbe keeps limit rows of the answer to a [Probe] and says if there were
// more. As with [Below], also observe any cap that the source has of its own,
// with the number of rows that the source returned (before the trim).
func TrimProbe[T any](by string, rows []T, limit int) ([]T, Coverage) {
	if limit <= 0 || len(rows) < limit {
		return rows, Below(by, len(rows), limit)
	}
	if len(rows) == limit {
		return rows, coverage(Yes, limit, "", fmt.Sprintf("asked for %d rows, %d came back", limit+1, limit))
	}
	return rows[:limit], coverage(No, limit, named(by), fmt.Sprintf("more than the limit of %d rows exist", limit))
}

// Range is a time window. A zero bound is not stated.
type Range struct {
	From time.Time `json:"from,omitzero"`
	To   time.Time `json:"to,omitzero"`
}

// Evidence is what a tool states about one answer. Fields left empty are not
// printed: they mean "not stated". Completeness has no field: see
// [Evidence.Observe]. All methods accept a nil receiver, and the order in which
// they are called makes no difference.
type Evidence struct {
	Tool    string
	Version string
	Command string // command path only ("tool items list"), never arguments

	Order         string    // order of the rows, for example "timestamp desc"
	Sampled       State     // Yes makes the answer incomplete, whatever the rows say
	Requested     Range     // window asked for
	Returned      Range     // window that the source really answered for
	Timezone      string    // of the window and of any day or hour in the data
	NewestEventAt time.Time // newest event seen by the source: tells late data from no data

	worst  Coverage // the fact that decides
	silent Coverage // the worst cut that the caller did not choose

	source   State // what the facts about the source say, without the tool's own cap
	stated   bool  // there is such a fact
	hasShown bool  // one of them had a row count
	fewest   int   // the lowest count: the rows still there after every step
	most     int   // the highest count: the rows that came back
	total    int
	hasTotal bool
	kept     int // rows left by the tool's own cap
	capped   int // rows that it was applied to, 0 without a cap

	empty       Empty
	emptyReason string
}

// New starts the statement of one answer, with everything else unknown.
func New(tool, version, command string) *Evidence {
	return &Evidence{Tool: tool, Version: version, Command: command}
}

// Observe adds a fact about the rows. When there are several (two limits, one
// answer) the worst one counts: no, then unknown, then yes. So for each limit
// give only the strongest fact there is: with a total from the source, do not
// also give [Below].
//
// Every fact has the row count of its own step: the rows fetched for the cap of
// the source, the rows left for a limit that the tool applied. Steps only take
// rows away, so the lowest count is the one shown. If the counts differ and no
// fact says that something was cut, the answer is unknown. A tool with a filter
// of its own should therefore state what it knows with the rows left after it,
// for example with [Whole].
func (e *Evidence) Observe(c Coverage) {
	if e == nil {
		return
	}
	if !e.stated || rank(c.state) > rank(e.source) {
		e.source = c.state
	}
	if c.hasShown {
		if !e.hasShown || c.shown < e.fewest {
			e.fewest = c.shown
		}
		e.most, e.hasShown = max(e.most, c.shown), true
	}
	if c.hasTotal {
		e.total, e.hasTotal = max(e.total, c.total), true
	}
	e.add(c, !e.stated && e.capped == 0)
	e.stated = true
}

// add keeps c if it counts more than what was stated before.
func (e *Evidence) add(c Coverage, first bool) {
	if first || c.compare(e.worst) > 0 {
		e.worst = c
	}
	if c.cutBy != "" && !c.chosen && (e.silent.cutBy == "" || c.compare(e.silent) > 0) {
		e.silent = c
	}
}

// rank orders states from the best to the worst.
func rank(s State) int {
	switch s {
	case Yes:
		return 0
	case No:
		return 2
	}
	return 1
}

// CapTo records a cap that the tool itself put on the rows without being asked,
// for example the row cap of agent callers: of rows rows it kept the first limit.
// It has no effect when nothing was dropped (no more rows than the limit, or no
// limit: 0 or less). The rows it was applied to become the total only if the
// facts prove that they were all of them. flag is the tool's flag for more rows
// ("--limit"), "" if it has none.
func (e *Evidence) CapTo(by string, rows, limit int, flag string) {
	if e == nil || limit <= 0 || rows >= 0 && rows <= limit {
		return
	}
	if rows < 0 {
		e.Observe(MaybeCut(by, rows, "").Flag(flag))
		return
	}
	c := coverage(No, limit, named(by), "cut by "+named(by)).Flag(flag)
	c.capped = true
	e.add(c, !e.stated && e.capped == 0)
	if e.capped == 0 || limit < e.kept {
		e.kept = limit
	}
	e.capped = max(e.capped, rows)
}

// shown is the number of rows in the answer, if known.
func (e *Evidence) shown() (int, bool) {
	switch {
	case e.capped == 0:
		return e.fewest, e.hasShown
	case !e.hasShown:
		return e.kept, true
	}
	return min(e.fewest, e.kept), true
}

// knownTotal is the number of rows that exist: the source's total, unless the
// other facts contradict it, or else the rows that were proven to be all.
func (e *Evidence) knownTotal() (int, bool) {
	switch {
	case e.hasTotal:
		tooLow := e.total < max(e.most, e.capped) || e.source == No && e.hasShown && e.total <= e.fewest
		return e.total, !tooLow
	case !e.stated || e.source != Yes || e.Sampled == Yes:
		return 0, false // the rows of a sample are not the rows that exist
	case e.capped != 0:
		return e.capped, e.capped == e.most
	}
	return e.most, e.most == e.fewest
}

// complete adds to a fact what the other ones say about the counts.
func (e *Evidence) complete(c Coverage) Coverage {
	if !c.hasShown {
		c.shown, c.hasShown = e.shown()
	}
	c.total, c.hasTotal = e.knownTotal()
	switch {
	case c.capped && c.hasTotal:
		c.reason = fmt.Sprintf("%d of %d rows shown", c.shown, c.total)
	case c.capped:
		c.reason = fmt.Sprintf("%d of the %d rows that came back are shown", c.shown, e.capped)
	case c.state == Yes && e.most > e.fewest:
		c.state = Unknown
		c.reason = fmt.Sprintf("%d rows came back and %d are left, without a reason", e.most, e.fewest)
	}
	return c
}

// EmptyIsZero states that an answer without rows means zero, and why. It has no
// effect without a reason, or when the answer is not proven complete.
func (e *Evidence) EmptyIsZero(reason string) {
	if e != nil && strings.TrimSpace(reason) != "" && e.empty != EmptyNoData {
		e.empty, e.emptyReason = EmptyZero, reason
	}
}

// EmptyIsNoData states that an answer without rows means that the source has no
// data, which is not a zero. It wins over [Evidence.EmptyIsZero].
func (e *Evidence) EmptyIsNoData() {
	if e != nil {
		e.empty, e.emptyReason = EmptyNoData, ""
	}
}

// Meta is the printed form of an [Evidence]. Tools do not build it; programs
// that read an envelope can decode into it.
type Meta struct {
	Tool     string `json:"tool,omitempty"`
	Version  string `json:"version,omitempty"`
	Command  string `json:"command,omitempty"`
	Complete State  `json:"complete"`
	Reason   string `json:"reason,omitempty"` // why Complete has its value
	Shown    *int   `json:"shown,omitempty"`  // rows in the answer, before any --jq
	Total    *int   `json:"total,omitempty"`
	// CutBy names the limit that cut the answer (Complete is no) or that may
	// have cut it (Complete is unknown, or no only because of the sampling).
	CutBy         string    `json:"cut_by,omitempty"`
	Order         string    `json:"order,omitempty"`
	Sampled       State     `json:"sampled"`
	Window        *Window   `json:"window,omitempty"`
	Timezone      string    `json:"timezone,omitempty"`
	EmptyMeans    Empty     `json:"empty_means,omitempty"` // only when there are no rows
	EmptyReason   string    `json:"empty_reason,omitempty"`
	NewestEventAt time.Time `json:"newest_event_at,omitzero"`
	Next          string    `json:"next,omitempty"`
}

// Window is the time window asked for and the one answered for.
type Window struct {
	Requested Range `json:"requested,omitzero"`
	Returned  Range `json:"returned,omitzero"`
}

// Meta returns the statement as it is printed.
func (e *Evidence) Meta() Meta {
	const undeclared = "this command does not state whether its answer is complete"
	if e == nil {
		return Meta{Reason: undeclared}
	}
	c := e.complete(e.worst)
	m := Meta{
		Tool: e.Tool, Version: e.Version, Command: e.Command,
		Complete: c.state, Reason: c.reason, CutBy: c.cutBy,
		Order: e.Order, Sampled: e.Sampled, Timezone: e.Timezone,
		NewestEventAt: e.NewestEventAt, Next: c.next(),
	}
	if m.Reason == "" {
		m.Reason = undeclared
	}
	if e.Sampled == Yes && m.Complete != No {
		m.Complete, m.Reason = No, "the source is sampled"
		if m.CutBy != "" {
			m.Reason += "; " + c.reason
		}
	}
	shown, hasShown := e.shown()
	if hasShown {
		m.Shown = &shown
	}
	if c.hasTotal {
		m.Total = &c.total
	}
	if e.Requested != (Range{}) || e.Returned != (Range{}) {
		m.Window = &Window{Requested: e.Requested, Returned: e.Returned}
	}
	if hasShown && shown == 0 {
		m.EmptyMeans, m.EmptyReason = e.empty, e.emptyReason
		if e.empty == "" || e.empty == EmptyZero && m.Complete != Yes {
			m.EmptyMeans, m.EmptyReason = EmptyUnknown, ""
		}
	}
	return m
}

// MarshalJSON prints [Evidence.Meta].
func (e *Evidence) MarshalJSON() ([]byte, error) { return json.Marshal(e.Meta()) }
