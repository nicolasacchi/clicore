package evidence

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nicolasacchi/clicore/cierrors"
)

func observed(cs ...Coverage) *Evidence {
	e := New("tool", "v1", "tool list")
	for _, c := range cs {
		e.Observe(c)
	}
	return e
}

func TestNothingStatedIsUnknown(t *testing.T) {
	for name, e := range map[string]*Evidence{
		"nil":           nil,
		"zero value":    {},
		"new":           New("tool", "v1", "tool list"),
		"zero coverage": observed(Coverage{}),
	} {
		m := e.Meta()
		if m.Complete != Unknown || m.Sampled != Unknown || m.Total != nil {
			t.Errorf("%s: %+v, want everything unknown", name, m)
		}
		if m.Reason == "" {
			t.Errorf("%s: an unknown answer must say why", name)
		}
	}
	b, err := json.Marshal(&Evidence{})
	if err != nil || !strings.Contains(string(b), `"complete":"unknown"`) {
		t.Errorf("zero value marshals as %s (%v)", b, err)
	}
}

func TestCoverage(t *testing.T) {
	cases := []struct {
		name  string
		c     Coverage
		want  State
		cutBy string
	}{
		{"below limit", Below("limit", 99, 100), Yes, ""},
		{"exactly the limit", Below("limit", 100, 100), Unknown, "limit"},
		{"limit not applied by the source", Below("limit", 101, 100), Unknown, "limit"},
		{"no limit to compare with", Below("limit", 5, 0), Unknown, ""},
		{"total reached", OfTotal("limit", 100, 100), Yes, ""},
		{"total not reached", OfTotal("limit", 100, 101), No, "limit"},
		{"total smaller than rows", OfTotal("limit", 5, 3), Unknown, ""},
		{"no next page", NoNextPage(100), Yes, ""},
		{"next page", NextPage("limit", 100), No, "limit"},
		{"whole", Whole(3, "the endpoint has no paging"), Yes, ""},
		{"whole without a reason", Whole(3, " "), Unknown, ""},
		{"cut", Cut("retention", 3), No, "retention"},
		{"cut without a name", Cut("", 3), No, "unspecified"},
		{"maybe cut", MaybeCut("server_cap", 3, "exactly the cap"), Unknown, "server_cap"},
		{"negative count", NoNextPage(-1), Unknown, ""},
		{"negative below", Below("limit", -1, 10), Unknown, ""},
	}
	for _, tc := range cases {
		m := observed(tc.c).Meta()
		if m.Complete != tc.want || m.CutBy != tc.cutBy {
			t.Errorf("%s: complete=%v cut_by=%q, want %v %q", tc.name, m.Complete, m.CutBy, tc.want, tc.cutBy)
		}
		if m.Reason == "" {
			t.Errorf("%s: no reason", tc.name)
		}
	}
}

// The fixtures the contract is about: exactly the limit, and one more.
func TestProbeTellsLimitFromLimitPlusOne(t *testing.T) {
	src := func(n, ask int) []int { return make([]int, min(n, ask)) }
	for n, want := range map[int]State{99: Yes, 100: Yes, 101: No} {
		rows, c := TrimProbe("limit", src(n, Probe(100)), 100)
		m := observed(c).Meta()
		if m.Complete != want || len(rows) != min(n, 100) || *m.Shown != len(rows) {
			t.Errorf("%d rows: complete=%v shown=%d", n, m.Complete, len(rows))
		}
	}
	if Probe(0) != 0 {
		t.Error("no limit must stay no limit")
	}
	if _, c := TrimProbe("limit", src(5, 9), 0); observed(c).Meta().Complete != Unknown {
		t.Error("without a limit the rows alone prove nothing")
	}
}

func TestWorstFactWins(t *testing.T) {
	yes, unk, no := NoNextPage(10), Below("sql_limit", 10, 10), NextPage("page", 10)
	cases := []struct {
		cs    []Coverage
		want  State
		cutBy string
	}{
		{[]Coverage{yes, yes}, Yes, ""},
		{[]Coverage{yes, unk}, Unknown, "sql_limit"},
		{[]Coverage{unk, yes}, Unknown, "sql_limit"},
		{[]Coverage{no, yes}, No, "page"},
		{[]Coverage{unk, no}, No, "page"},
		{[]Coverage{yes, {}}, Unknown, ""},
		{[]Coverage{unk, {}}, Unknown, "sql_limit"},
	}
	for i, tc := range cases {
		if m := observed(tc.cs...).Meta(); m.Complete != tc.want || m.CutBy != tc.cutBy {
			t.Errorf("case %d: %v %q", i, m.Complete, m.CutBy)
		}
	}
}

func TestCapTo(t *testing.T) {
	cases := []struct {
		name      string
		source    []Coverage
		rows      int // the cap is always 100
		want      State
		wantTotal int
	}{
		{"complete source: its rows are the total", []Coverage{Below("limit", 412, 1000)}, 412, No, 412},
		{"cut source: no total", []Coverage{Below("limit", 412, 412)}, 412, No, -1},
		{"cut source with a total keeps it", []Coverage{OfTotal("limit", 412, 9000)}, 412, No, 9000},
		{"nothing dropped changes nothing", []Coverage{Below("limit", 50, 1000)}, 50, Yes, 50},
		{"nothing stated before", nil, 412, No, -1},
		{"rows not known", []Coverage{NextPage("page", -1)}, -1, No, -1},
	}
	for _, tc := range cases {
		e := observed(tc.source...)
		e.CapTo("agent_cap", tc.rows, 100, "--limit")
		m := e.Meta()
		wantShown := min(tc.rows, 100)
		if m.Complete != tc.want || totalOf(m) != tc.wantTotal || (m.Shown == nil) != (wantShown < 0) || m.Shown != nil && *m.Shown != wantShown {
			t.Errorf("%s: %+v total=%d", tc.name, m, totalOf(m))
		}
	}
}

func TestSampledIsNeverComplete(t *testing.T) {
	e := observed(NoNextPage(10))
	e.Sampled = Yes
	if m := e.Meta(); m.Complete != No || m.CutBy != "" || !strings.Contains(m.Reason, "sampled") {
		t.Errorf("%+v", m)
	}
}

func TestEmptyMeans(t *testing.T) {
	zero := func(e *Evidence) *Evidence { e.EmptyIsZero("the source counts every event"); return e }
	noReason := observed(NoNextPage(0))
	noReason.EmptyIsZero("")
	noData := observed(NoNextPage(0))
	noData.EmptyIsNoData()
	sampled := zero(observed(NoNextPage(0)))
	sampled.Sampled = Yes
	cases := []struct {
		name string
		e    *Evidence
		want string
	}{
		{"rows present", zero(observed(NoNextPage(1))), ""},
		{"not stated", observed(NoNextPage(0)), "unknown"},
		{"zero", zero(observed(NoNextPage(0))), "zero"},
		{"zero without a reason", noReason, "unknown"},
		{"no data", noData, "no_data"},
		{"zero of an incomplete answer", zero(observed(Cut("timeout", 0))), "unknown"},
		{"zero of a sampled answer", sampled, "unknown"},
	}
	for _, tc := range cases {
		if got := tc.e.Meta().EmptyMeans; string(got) != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestMetaJSON(t *testing.T) {
	e := New("tool", "v1.2.3", "tool list")
	e.Observe(OfTotal("limit", 100, 412).Flag("--limit"))
	e.Order, e.Timezone = "count desc", "UTC"
	from := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	e.Requested = Range{From: from, To: from.Add(time.Hour)}
	e.Returned = Range{From: from}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"tool":"tool","version":"v1.2.3","command":"tool list","complete":"no",` +
		`"reason":"100 of 412 rows shown","shown":100,"total":412,"cut_by":"limit","order":"count desc",` +
		`"sampled":"unknown","window":{"requested":{"from":"2026-01-02T00:00:00Z","to":"2026-01-02T01:00:00Z"},` +
		`"returned":{"from":"2026-01-02T00:00:00Z"}},"timezone":"UTC","next":"--limit 412"}`
	if string(b) != want {
		t.Errorf("got  %s\nwant %s", b, want)
	}
	var m Meta
	if err := json.Unmarshal(b, &m); err != nil || m.Complete != No || *m.Total != 412 {
		t.Errorf("round trip: %+v %v", m, err)
	}
	// Readers must not take an absent or future value for a yes.
	for _, in := range []string{`{}`, `{"complete":"mostly"}`, `{"complete":""}`} {
		m = Meta{Complete: Yes}
		if in == `{}` {
			m = Meta{}
		}
		if err := json.Unmarshal([]byte(in), &m); err != nil || m.Complete != Unknown {
			t.Errorf("%s: %v %v", in, m.Complete, err)
		}
	}
}

func TestNext(t *testing.T) {
	agent := observed(Below("limit", 412, 1000))
	agent.CapTo("agent_cap", 412, 100, "--limit")
	for _, tc := range []struct {
		e    *Evidence
		want string
	}{
		{agent, "--limit 412"},
		{observed(Below("limit", 5, 5).Flag("--limit")), "--limit N (N > 5)"},
		{observed(NextPage("page", 5).More("--cursor abc")), "--cursor abc"},
		{observed(NextPage("page", 5)), ""},
		{observed(Below("limit", 4, 5).Flag("--limit")), ""}, // complete: nothing more
		// The way past the limit that did not cut must not be offered.
		{observed(Below("rows", 5, 100).More("--rows 0"), Below("sql_limit", 5, 5)), ""},
	} {
		if got := tc.e.Meta().Next; got != tc.want {
			t.Errorf("next = %q, want %q", got, tc.want)
		}
	}
}

func TestGuard(t *testing.T) {
	cut := OfTotal("limit", 100, 412).Flag("--limit")
	maybe := Below("limit", 100, 100).Flag("--limit")
	own := Below("sql_limit", 100, 100).Chosen(true)
	capped := observed(Below("limit", 412, 1000))
	capped.CapTo("agent_cap", 412, 100, "--limit")
	g := Guard{RawForm: "--jq"}
	cases := []struct {
		name string
		g    Guard
		e    *Evidence
		want []string // words of the error; nil: not refused
	}{
		{"cut", g, observed(cut), []string{"--jq", "is cut", "100 of 412", "--limit 412", "--allow-partial"}},
		{"exactly the limit", g, observed(maybe), []string{"may be cut", "--limit N (N > 100)"}},
		{"agent cap", g, capped, []string{"agent_cap", "--limit 412"}},
		{"no flag for more", Guard{RawForm: "--csv"}, observed(Cut("timeout", 1)), []string{"--csv", "timeout", "narrow the query"}},
		{"complete", g, observed(Below("limit", 99, 100)), nil},
		{"undeclared", g, New("t", "v", "t x"), nil},
		{"nil", g, nil, nil},
		{"not a raw form", Guard{}, observed(cut), nil},
		{"explicit limit", g, observed(cut.Chosen(true)), nil},
		{"allow partial", Guard{RawForm: "--jq", AllowPartial: true}, observed(cut), nil},
		// A limit the caller chose must not hide one that he did not.
		{"chosen after default", g, observed(maybe, own), []string{"--limit N"}},
		{"default after chosen", g, observed(own, maybe), []string{"--limit N"}},
		{"chosen and certain", g, observed(maybe, NextPage("page", 100).Chosen(true)), []string{"--limit N"}},
	}
	for _, tc := range cases {
		err := tc.g.Check(tc.e)
		if (err != nil) != (tc.want != nil) {
			t.Errorf("%s: %v", tc.name, err)
		}
		if err == nil {
			continue
		}
		var api *cierrors.APIError
		if !errors.As(err, &api) || api.Kind != "incomplete" || api.ExitCode() != 3 {
			t.Errorf("%s: %#v", tc.name, err)
		}
		for _, w := range tc.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: %q does not contain %q", tc.name, err, w)
			}
		}
	}
}
