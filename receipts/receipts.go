// Package receipts keeps a local log of tool calls: one JSON line per call,
// with names and sizes only, to count which commands are used and how many
// answers were cut. Nothing leaves the machine.
//
// It is off until the user sets CLICORE_RECEIPTS=1. A line never holds argument
// or flag values, queries, hosts or error text. Writing it never changes the
// result of the command: every failure is ignored, and a slow disk is given up
// on after a short wait.
//
//	call := receipts.Start("tool", version)
//	...
//	call.Finish(exitCode) // just before os.Exit
package receipts

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/nicolasacchi/clicore/evidence"
)

const (
	// EnvVar turns receipts on (1, true, yes, on). Any other value, or none,
	// keeps them off.
	EnvVar = "CLICORE_RECEIPTS"

	// sessionVar is set by Claude Code in the shells it starts.
	sessionVar = "CLAUDE_CODE_SESSION_ID"

	// maxFile is the size at which the file becomes receipts.jsonl.1, in place
	// of the older one.
	maxFile = 10 << 20
)

// maxWait is the longest that a receipt can hold a command up. Tests raise it.
var maxWait = 100 * time.Millisecond

// Enabled reports whether the user asked for receipts.
func Enabled() bool {
	switch strings.ToLower(os.Getenv(EnvVar)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// Path is the file that receipts are written to:
// $XDG_STATE_HOME/clicore/receipts.jsonl, or the same under ~/.local/state.
func Path() (string, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(base) { // the XDG specification: ignore a relative path
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "clicore", "receipts.jsonl"), nil
}

type receipt struct {
	Time        string         `json:"time"` // start of the call, UTC
	Tool        string         `json:"tool"`
	Version     string         `json:"version"`
	Command     string         `json:"command,omitempty"`
	Flags       []string       `json:"flags,omitempty"`
	ExitCode    int            `json:"exit_code"`
	Complete    evidence.State `json:"complete"`
	OutputBytes *int64         `json:"output_bytes,omitempty"`
	DurationMS  int64          `json:"duration_ms"`
	SessionID   string         `json:"session_id,omitempty"`
}

// Call is one run of a tool. All methods accept a nil receiver. It is not safe
// for use by several goroutines at once.
type Call struct {
	start time.Time
	r     receipt
	done  bool
}

// Start begins the receipt of this process. Nothing is written before Finish.
func Start(tool, version string) *Call {
	return &Call{start: time.Now(), r: receipt{Tool: tool, Version: version}}
}

var (
	commandRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*( [a-z0-9][a-z0-9_-]*){0,7}$`)
	flagRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	sessionRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

// SetCommand records the command path ("tool items list") and the names of the
// flags that the caller set. Take both from the command parser, never from
// os.Args: what does not look like a name is dropped, but a lower-case word
// typed as an argument looks like one.
func (c *Call) SetCommand(path string, flagNames []string) {
	if c == nil {
		return
	}
	c.r.Command, c.r.Flags = "", nil
	if commandRE.MatchString(path) {
		c.r.Command = path
	}
	for _, f := range flagNames {
		f, _, _ = strings.Cut(strings.TrimLeft(f, "-"), "=")
		if flagRE.MatchString(f) {
			c.r.Flags = append(c.r.Flags, f)
		}
	}
	slices.Sort(c.r.Flags)
	c.r.Flags = slices.Compact(c.r.Flags)
}

// SetEvidence records whether the answer was complete. Without it the receipt
// says unknown.
func (c *Call) SetEvidence(e *evidence.Evidence) {
	if c != nil {
		c.r.Complete = e.Meta().Complete
	}
}

// AddOutput adds n bytes to the size of the output. Without it the receipt has
// no size.
func (c *Call) AddOutput(n int) {
	if c == nil {
		return
	}
	if c.r.OutputBytes == nil {
		c.r.OutputBytes = new(int64)
	}
	*c.r.OutputBytes += int64(n)
}

// Finish writes the receipt if the user asked for receipts. Call it once, after
// the output and just before the process exits.
func (c *Call) Finish(exitCode int) {
	if c == nil || c.done || !Enabled() {
		return
	}
	c.done = true
	r := c.r
	r.Time = c.start.UTC().Format("2006-01-02T15:04:05.000Z")
	r.DurationMS = time.Since(c.start).Milliseconds()
	r.ExitCode = exitCode
	if id := os.Getenv(sessionVar); sessionRE.MatchString(id) {
		r.SessionID = id
	}
	line, err := json.Marshal(r)
	if err != nil {
		return
	}
	path, err := Path()
	if err != nil {
		return
	}
	within(maxWait, func() { _ = appendLine(path, append(line, '\n'), maxFile) })
}

// within runs f and stops waiting for it after d: the process is about to exit.
func within(d time.Duration, f func()) {
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(d):
	}
}

var errNotWritten = errors.New("receipt not written")

// appendLine adds one line to path. Many processes can call it at once: each
// line is one write in append mode, and nobody waits for a lock. Only the
// rotation takes one, and whoever does not get it leaves the rotation to the
// other process. A writer that opened the file just before it was renamed
// still ends up in receipts.jsonl.1.
func appendLine(path string, line []byte, limit int64) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	if err == nil {
		// A FIFO would block, a symlink could point anywhere.
		if !fi.Mode().IsRegular() {
			return errNotWritten
		}
		if fi.Size() >= limit {
			rotate(path, limit)
		}
		if fi.Size() >= 2*limit {
			// Rotation does not work here: stay bounded.
			if fi, err = os.Lstat(path); err == nil && fi.Size() >= 2*limit {
				return errNotWritten
			}
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if fi, err = f.Stat(); err != nil {
		return err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		_ = f.Chmod(0o600)
	}
	_, err = f.Write(line)
	return err
}

func rotate(path string, limit int64) {
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = lock.Close() }() // closing also releases the lock
	if !tryLock(lock) {
		return
	}
	// Another process may have rotated since the size was read.
	if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() && fi.Size() >= limit {
		_ = os.Rename(path, path+".1")
	}
}
