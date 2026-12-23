package output

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/nicolasacchi/clicore/evidence"
)

// RenderOptions are the caller's choices for [Render].
type RenderOptions struct {
	// Envelope wraps the data in {"ok":true,"meta":{...},"data":...}
	// (--evidence). Off, the data is returned as it is.
	Envelope bool
	// Filter is the tool's --jq, nil for none. It sees the data, never the
	// envelope, so a filter works the same with and without --evidence.
	Filter func(data []byte) ([]byte, error)
	// Guard refuses a cut answer in a raw form.
	Guard evidence.Guard
}

type envelope struct {
	OK   bool            `json:"ok"`
	Meta evidence.Meta   `json:"meta"` // before data: visible with "| head"
	Data json.RawMessage `json:"data"`
}

// Render returns the bytes that a tool prints for data: first the guard, then
// the filter, then the envelope. On an error there is nothing to print. With
// the zero options it returns data unchanged.
//
// Cap the rows before calling it, and record the cap (Evidence.CapTo).
func Render(ev *evidence.Evidence, data []byte, o RenderOptions) ([]byte, error) {
	if err := o.Guard.Check(ev); err != nil {
		return nil, err
	}
	if o.Filter != nil {
		filtered, err := o.Filter(data)
		if err != nil {
			return nil, err
		}
		data = filtered
	}
	if !o.Envelope {
		return data, nil
	}
	env := envelope{OK: true, Meta: ev.Meta(), Data: data}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // the output goes to a terminal or a pipe
	if err := enc.Encode(env); err != nil {
		return nil, fmt.Errorf("evidence envelope: the data is not JSON: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
