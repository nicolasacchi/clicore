package cobrahelp

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestExecute(t *testing.T) {
	const unknown = `unknown command "nosuch" for "tool items"; it has: list`
	for line, want := range map[string]struct{ err, out string }{
		"items nosuch":             {err: unknown},
		"items nosuch more":        {err: unknown},
		"items --limit 3 nosuch":   {err: unknown},
		"items nosuch --limit 3":   {err: unknown},
		"items":                    {out: "tool items [command]"},
		"items --help":             {out: "tool items [command]"},
		"items nosuch --help":      {out: "tool items [command]"},
		"help items":               {out: "tool items [command]"},
		"items list":               {},
		"items list --help":        {out: "tool items list"},
		"":                         {out: "tool [command]"},
		"nosuch":                   {err: `unknown command "nosuch" for "tool"`},
		"-- nosuch":                {err: `unknown command "nosuch" for "tool"`},
		"items list --nosuch-flag": {err: "unknown flag"},
	} {
		root := newTool()
		root.SilenceErrors, root.SilenceUsage = true, true
		preRun := false
		root.PersistentPreRunE = func(*cobra.Command, []string) error { preRun = true; return nil }
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(strings.Fields(line))

		err := Execute(root)
		if want.err == "" && err != nil || want.err != "" && (err == nil || !strings.Contains(err.Error(), want.err)) {
			t.Errorf("%q: error %v, want %q", line, err, want.err)
		}
		if want.out == "" && out.Len() > 0 || !strings.Contains(out.String(), want.out) {
			t.Errorf("%q: printed %q, want %q", line, out.String(), want.out)
		}
		if line == "items" && preRun {
			t.Error("the help of a group must not run the root's PersistentPreRunE")
		}
	}
}

func TestExecute_TwiceInOneProcess(t *testing.T) {
	root := newTool()
	root.SilenceErrors, root.SilenceUsage = true, true
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"items", "nosuch"})
	if err := Execute(root); err == nil {
		t.Fatal("no error for an unknown subcommand")
	}
	root.SetArgs([]string{"help", "items"})
	if err := Execute(root); err != nil || out.Len() == 0 {
		t.Errorf("help after an unknown subcommand: error %v, printed %q", err, out.String())
	}
}

func TestExecuteContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	root := newTool()
	root.AddCommand(&cobra.Command{Use: "wait", RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Context().Err() }})
	root.SilenceErrors, root.SilenceUsage = true, true
	root.SetArgs([]string{"wait"})
	if err := ExecuteContext(ctx, root); !errors.Is(err, context.Canceled) {
		t.Errorf("error %v, want the one of the caller's context", err)
	}
}

func TestExecute_KeepsTheErrorOfTheCommand(t *testing.T) {
	boom := errors.New("boom")
	root := newTool()
	root.SilenceErrors, root.SilenceUsage = true, true
	root.AddCommand(&cobra.Command{Use: "fail", RunE: func(*cobra.Command, []string) error { return boom }})
	root.SetArgs([]string{"fail"})
	if err := Execute(root); !errors.Is(err, boom) {
		t.Errorf("error %v, want %v", err, boom)
	}
}
