package output

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nicolasacchi/clicore/evidence"
)

func ev(c evidence.Coverage) *evidence.Evidence {
	e := evidence.New("tool", "v1", "tool list")
	e.Observe(c)
	return e
}

func TestRenderWithoutOptInIsByteIdentical(t *testing.T) {
	for _, in := range []string{`[1, 2]`, ` {"a":"<b>"} `, "not json\n", ""} {
		got, err := Render(ev(evidence.Cut("limit", 1)), []byte(in), RenderOptions{})
		if err != nil || string(got) != in {
			t.Errorf("%q became %q (%v)", in, got, err)
		}
	}
}

func TestRenderEnvelope(t *testing.T) {
	got, err := Render(ev(evidence.NoNextPage(2)), []byte(`[{"q":"a<b"},2]`), RenderOptions{Envelope: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(got), `{"ok":true,"meta":{"tool":"tool"`) {
		t.Errorf("ok and meta must come before data: %s", got)
	}
	if !strings.HasSuffix(string(got), `"data":[{"q":"a<b"},2]}`) {
		t.Errorf("data must be passed through: %s", got)
	}
	var back struct {
		OK   bool
		Meta evidence.Meta
		Data []json.RawMessage
	}
	if err := json.Unmarshal(got, &back); err != nil || !back.OK || back.Meta.Complete != evidence.Yes || len(back.Data) != 2 {
		t.Errorf("%+v %v", back, err)
	}
	// Undeclared evidence is still a valid envelope, and says unknown.
	got, err = Render(nil, []byte(`[]`), RenderOptions{Envelope: true})
	if err != nil || !strings.Contains(string(got), `"complete":"unknown"`) {
		t.Errorf("%s %v", got, err)
	}
	if _, err := Render(nil, []byte("a,b\n"), RenderOptions{Envelope: true}); err == nil {
		t.Error("an envelope around something that is not JSON must fail")
	}
}

func TestRenderFilterSeesDataOnly(t *testing.T) {
	var seen string
	filter := func(b []byte) ([]byte, error) { seen = string(b); return []byte(`7`), nil }
	for _, envelope := range []bool{false, true} {
		got, err := Render(ev(evidence.NoNextPage(1)), []byte(`[7]`), RenderOptions{Envelope: envelope, Filter: filter})
		if err != nil || seen != `[7]` {
			t.Fatalf("filter saw %q (%v)", seen, err)
		}
		if envelope != bytes.HasSuffix(got, []byte(`"data":7}`)) || !envelope && string(got) != `7` {
			t.Errorf("envelope=%v: %s", envelope, got)
		}
	}
	boom := errors.New("bad filter")
	if _, err := Render(nil, []byte(`[]`), RenderOptions{Filter: func([]byte) ([]byte, error) { return nil, boom }}); !errors.Is(err, boom) {
		t.Errorf("filter error lost: %v", err)
	}
}

func TestRenderRefusesASilentCut(t *testing.T) {
	g := evidence.Guard{RawForm: "--jq"}
	filter := func([]byte) ([]byte, error) { t.Error("filter ran on a refused answer"); return nil, nil }
	for _, envelope := range []bool{false, true} {
		got, err := Render(ev(evidence.OfTotal("limit", 1, 2)), []byte(`[1]`), RenderOptions{Envelope: envelope, Filter: filter, Guard: g})
		if err == nil || got != nil {
			t.Errorf("envelope=%v: printed %q, err %v", envelope, got, err)
		}
	}
	g.AllowPartial = true
	if got, err := Render(ev(evidence.OfTotal("limit", 1, 2)), []byte(`[1]`), RenderOptions{Guard: g}); err != nil || string(got) != `[1]` {
		t.Errorf("--allow-partial: %q %v", got, err)
	}
}
