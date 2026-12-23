package evidence

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func totalOf(m Meta) int {
	if m.Total == nil {
		return -1
	}
	return *m.Total
}

// The rows of a sampled answer are not the rows that exist.
func TestSampledRowsAreNotTheTotal(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    Coverage
		want int // -1: left out
	}{
		{"fewer rows than the limit", Below("limit", 10, 100), -1},
		{"no next page", NoNextPage(10), -1},
		{"the source gave a total", OfTotal("limit", 10, 10), 10},
	} {
		e := observed(tc.c)
		e.Sampled = Yes
		if m := e.Meta(); m.Complete != No || totalOf(m) != tc.want {
			t.Errorf("%s: complete=%v total=%d, want no and %d", tc.name, m.Complete, totalOf(m), tc.want)
		}
	}
}

// Not knowing how many rows came back does not undo what the source said.
func TestCutWithoutARowCount(t *testing.T) {
	for _, tc := range []struct {
		c     Coverage
		want  State
		cutBy string
	}{
		{NextPage("page", -1), No, "page"},
		{Cut("timeout", -1), No, "timeout"},
		{MaybeCut("server_cap", -1, ""), Unknown, "server_cap"},
	} {
		e := observed(tc.c)
		m := e.Meta()
		if m.Complete != tc.want || m.CutBy != tc.cutBy || m.Shown != nil {
			t.Errorf("%s: %+v", tc.cutBy, m)
		}
		if err := (Guard{RawForm: "--jq"}).Check(e); err == nil || !strings.Contains(err.Error(), tc.cutBy) {
			t.Errorf("%s: raw output not refused: %v", tc.cutBy, err)
		}
	}
}

// The source's own cap is compared with the rows fetched, one of which
// TrimProbe dropped.
func TestServerCapAfterTrimProbe(t *testing.T) {
	rows, c := TrimProbe("limit", make([]int, 101), 100)
	cap := Below("server", 101, 2000)
	for _, e := range []*Evidence{observed(c.Flag("--limit"), cap), observed(cap, c.Flag("--limit"))} {
		m := e.Meta()
		if *m.Shown != len(rows) || m.Complete != No || m.Next != "--limit N (N > 100)" {
			t.Errorf("shown=%d complete=%v next=%q", *m.Shown, m.Complete, m.Next)
		}
	}
}

// A step is one thing that a tool can state, with what it proves by itself.
type step struct {
	name  string
	do    func(*Evidence)
	cut   bool // it says that rows were left out
	maybe bool // it says that rows may have been left out
	proof bool // it proves that nothing was left out
	own   bool // the caller chose the limit
	rows  int  // rows left after it, -1: not known
	total bool // the source gave a total
}

func steps() []step {
	fact := func(name string, c Coverage) step {
		n := -1
		if c.hasShown {
			n = c.shown
		}
		return step{name: name, do: func(e *Evidence) { e.Observe(c) }, rows: n, total: c.hasTotal, own: c.chosen,
			cut: c.state == No, maybe: c.state == Unknown && c.cutBy != "", proof: c.state == Yes}
	}
	capTo := func(name string, rows, limit int) step {
		return step{name: name, do: func(e *Evidence) { e.CapTo(name, rows, limit, "--limit") }, rows: min(rows, limit),
			cut: rows > limit, maybe: rows < 0, proof: rows >= 0 && rows <= limit}
	}
	_, probed := TrimProbe("probe", make([]int, 101), 100)
	_, probedWhole := TrimProbe("probe", make([]int, 100), 100)
	return []step{
		fact("zero coverage", Coverage{}),
		fact("probe cut", probed.Flag("--limit")),
		fact("probe whole", probedWhole),
		fact("server cap not reached", Below("server", 101, 2000)),
		fact("server cap reached", Below("server", 101, 101)),
		fact("server cap reached, chosen", Below("server", 101, 101).Chosen(true)),
		fact("no limit", Below("limit", 100, 0)),
		fact("total reached", OfTotal("limit", 100, 100)),
		fact("total not reached", OfTotal("limit", 100, 412).Flag("--limit").Chosen(true)),
		fact("total too low", OfTotal("limit", 100, 7)),
		fact("total, rows not known", OfTotal("limit", -1, 412)),
		fact("next page", NextPage("page", 101).More("--cursor abc")),
		fact("next page, rows not known", NextPage("page", -1).Flag("--limit")),
		fact("no next page", NoNextPage(412)),
		fact("no next page, empty", NoNextPage(0)),
		fact("timeout, rows not known", Cut("timeout", -1)),
		fact("maybe cut, rows not known", MaybeCut("window", -1, "")),
		capTo("agent_cap", 412, 100),
		capTo("agent_cap_unused", 50, 100),
		capTo("agent_cap_unknown", -1, 100),
		capTo("second_cap", 100, 20),
	}
}

func apply(ss []step, sampled State) (string, Meta, error) {
	e := New("tool", "v1", "tool list")
	e.Sampled = sampled
	for _, s := range ss {
		s.do(e)
	}
	err := Guard{RawForm: "--jq"}.Check(e)
	b, _ := json.Marshal(e)
	return fmt.Sprint(string(b), err), e.Meta(), err
}

// permute calls f with every order of ss.
func permute(ss []step, k int, f func([]step)) {
	if k == len(ss) {
		f(ss)
		return
	}
	for i := k; i < len(ss); i++ {
		ss[k], ss[i] = ss[i], ss[k]
		permute(ss, k+1, f)
		ss[k], ss[i] = ss[i], ss[k]
	}
}

// Every combination of up to three steps in every order, and larger ones in some
// orders: the order makes no difference, no cut is lost, and nothing is claimed
// that was not proven.
func TestAnyOrderOfFacts(t *testing.T) {
	all := steps()
	check := func(ss []step, sampled State, orders func([]step, func([]step))) {
		var names []string
		var cut, maybe, silent, total, capped bool
		proof, least, facts := true, -1, 0
		for _, s := range ss {
			names = append(names, s.name)
			cut, maybe, total = cut || s.cut, maybe || s.maybe, total || s.total
			silent = silent || (s.cut || s.maybe) && !s.own
			proof = proof && s.proof
			if strings.HasPrefix(s.name, "agent_cap_unused") {
				continue // says nothing about the source
			}
			facts++
			capped = capped || strings.Contains(s.name, "_cap")
			if s.rows >= 0 && (least < 0 || s.rows < least) {
				least = s.rows
			}
		}
		first, m, err := apply(ss, sampled)
		fail := func(format string, args ...any) {
			t.Helper()
			t.Errorf("%v sampled=%v: %s\n%s", names, sampled, fmt.Sprintf(format, args...), first)
		}
		if cut && m.Complete != No || maybe && m.Complete == Yes {
			fail("a cut is lost")
		}
		if (cut || maybe) != (m.CutBy != "") {
			fail("cut_by %q", m.CutBy)
		}
		if silent != (err != nil) {
			fail("guard: %v", err)
		}
		if m.Complete == Yes && (!proof || facts == 0 || sampled == Yes) || m.Complete == No && !cut && sampled != Yes {
			fail("complete is not proven")
		}
		if (m.Shown == nil) != (least < 0) || m.Shown != nil && *m.Shown != least {
			fail("shown, want %d", least)
		}
		if m.Total != nil {
			if m.Shown != nil && (*m.Total < *m.Shown || m.Complete == Yes && *m.Total != *m.Shown) {
				fail("total does not fit shown")
			}
			if !total && (sampled == Yes || !proof && !capped) {
				fail("a total that nobody gave")
			}
			if n := 0; m.Next != "" && m.Shown != nil {
				if _, e := fmt.Sscanf(m.Next, "--limit %d", &n); e == nil && n <= *m.Shown {
					fail("next does not give more rows")
				}
			}
		}
		if m.Reason == "" || strings.Contains(m.Reason, "-1") {
			fail("reason %q", m.Reason)
		}
		orders(ss, func(o []step) {
			if got, _, _ := apply(o, sampled); got != first {
				fail("another order gives\n%s", got)
			}
		})
	}
	var choose func(from int, ss []step)
	choose = func(from int, ss []step) {
		if t.Failed() {
			return
		}
		for _, sampled := range []State{Unknown, Yes} {
			check(slices.Clone(ss), sampled, func(ss []step, f func([]step)) { permute(ss, 0, f) })
		}
		if len(ss) == 3 {
			return
		}
		for i := from; i < len(all); i++ {
			choose(i+1, append(slices.Clip(ss), all[i]))
		}
	}
	choose(0, nil)

	rnd := rand.New(rand.NewPCG(1, 2))
	shuffle := func(ss []step) { rnd.Shuffle(len(ss), func(i, j int) { ss[i], ss[j] = ss[j], ss[i] }) }
	for range 1500 {
		if t.Failed() {
			return
		}
		shuffle(all)
		check(slices.Clone(all[:4+rnd.IntN(len(all)-3)]), State(rnd.IntN(3)), func(ss []step, f func([]step)) {
			for range 5 {
				shuffle(ss)
				f(ss)
			}
		})
	}
}

// A total that the other facts contradict is worse than none.
func TestContradictedTotalIsLeftOut(t *testing.T) {
	flag := func(c Coverage) Coverage { return c.Flag("--limit") }
	for _, tc := range []struct {
		name string
		cs   []Coverage
		want int
	}{
		{"fewer than the rows", []Coverage{OfTotal("limit", 100, 7)}, -1},
		{"fewer than the rows fetched", []Coverage{OfTotal("limit", 100, 100), Below("server", 101, 2000)}, -1},
		{"no more than the rows of a cut answer", []Coverage{OfTotal("limit", 100, 100), flag(NextPage("page", 100))}, -1},
		{"one more than shown", []Coverage{OfTotal("limit", 100, 101), Below("server", 101, 2000)}, 101},
		{"negative", []Coverage{OfTotal("limit", 5, -1), OfTotal("limit", -1, -1)}, -1},
	} {
		m := observed(tc.cs...).Meta()
		if totalOf(m) != tc.want || m.Complete == Yes || strings.Contains(m.Next, "--limit 100") {
			t.Errorf("%s: total %d, want %d: %+v", tc.name, totalOf(m), tc.want, m)
		}
	}
}

// Rows that went away without a stated cut: a filter, or a cut nobody stated.
func TestRowsLeftWithoutAReason(t *testing.T) {
	m := observed(NoNextPage(412), Below("limit", 100, 1000)).Meta()
	if m.Complete != Unknown || m.Total != nil || *m.Shown != 100 || !strings.Contains(m.Reason, "412") {
		t.Errorf("%+v", m)
	}
	if m := observed(Whole(3, "fewer rows than the server cap came back, 3 match")).Meta(); m.Complete != Yes {
		t.Errorf("%+v", m)
	}
}

// A copy must not share facts with the original.
func TestCopyIsIndependent(t *testing.T) {
	a := observed(NoNextPage(5))
	b := *a
	b.Observe(Cut("timeout", 5))
	if a.Meta().Complete != Yes || b.Meta().Complete != No {
		t.Errorf("original %v, copy %v", a.Meta().Complete, b.Meta().Complete)
	}
}

func TestNoDataWinsOverZero(t *testing.T) {
	for _, zeroFirst := range []bool{true, false} {
		e := observed(NoNextPage(0))
		if zeroFirst {
			e.EmptyIsZero("counted")
		}
		e.EmptyIsNoData()
		if !zeroFirst {
			e.EmptyIsZero("counted")
		}
		if got := e.Meta().EmptyMeans; got != EmptyNoData {
			t.Errorf("zero first %v: %q", zeroFirst, got)
		}
	}
}
