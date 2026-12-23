package cobrahelp

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// newTool builds a root with typical global flags and one subcommand, "tool items list".
func newTool() *cobra.Command {
	root := &cobra.Command{Use: "tool", Short: "A tool"}
	items := &cobra.Command{Use: "items", Short: "Items"}
	list := &cobra.Command{Use: "list", Short: "List items", Run: func(*cobra.Command, []string) {}}
	list.Flags().String("state", "open", "Filter by state")
	root.AddCommand(items)
	items.AddCommand(list)

	var yes bool
	f := root.PersistentFlags()
	f.String("token", "", "Access token")
	f.Int("limit", 50, "Max results")
	f.String("jq", "", "Filter expression")
	f.Bool("yes", false, "Confirm")
	f.BoolVar(&yes, "assume-yes", false, "Alias for --force")
	f.BoolVar(&yes, "force", false, "Do it")
	f.BoolP("quiet", "q", false, "Say less")
	f.Duration("timeout", 0, "Request timeout")
	f.Bool("color", true, "Colored output")
	return root
}

func help(t *testing.T, root *cobra.Command, args ...string) string {
	t.Helper()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs(append(args, "--help"))
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// global returns the text after the "Global Flags:" heading.
func global(t *testing.T, page string) string {
	t.Helper()
	_, block, ok := strings.Cut(page, "\nGlobal Flags:\n")
	if !ok {
		t.Fatalf("no Global Flags block in:\n%s", page)
	}
	return block
}

func TestCompact_Subcommand(t *testing.T) {
	root := newTool()
	Compact(root, map[string]string{"jq": "<gjson, not jq>"}, "token")
	page := help(t, root, "items", "list")

	want := `  --color (true), --force (=--assume-yes), --jq <gjson, not jq>, --limit N (50), -q/--quiet,
  --timeout <duration>, --yes; credentials (--token) and details: tool --help
`
	if got := global(t, page); got != want {
		t.Errorf("global block:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(page, `--state string`) || !strings.Contains(page, "Filter by state") {
		t.Errorf("the command's own flags must keep their descriptions:\n%s", page)
	}
}

func TestCompact_GroupPageKeepsItsFooter(t *testing.T) {
	root := newTool()
	Compact(root, nil)
	page := help(t, root, "items")
	if !strings.Contains(page, "details: tool --help\n\nUse \"tool items [command] --help\"") {
		t.Errorf("unexpected end of the group page:\n%s", page)
	}
}

func TestCompact_RootUnchanged(t *testing.T) {
	want := help(t, newTool())
	root := newTool()
	Compact(root, map[string]string{"jq": "<gjson, not jq>"}, "token")
	if got := help(t, root); got != want {
		t.Errorf("root help changed:\n%s\nwant:\n%s", got, want)
	}
}

// Two tools in one process must not share texts.
func TestCompact_TextsBelongToTheRoot(t *testing.T) {
	a, b := newTool(), newTool()
	Compact(a, map[string]string{"jq": "<a>"})
	Compact(b, map[string]string{"jq": "<b>"})
	if got := global(t, help(t, a, "items", "list")); !strings.Contains(got, "--jq <a>") {
		t.Errorf("first tool shows the texts of the second:\n%s", got)
	}
}

func TestCompact_LaterFlags(t *testing.T) {
	root := newTool()
	Compact(root, nil)
	f := root.PersistentFlags()
	f.StringSlice("region", []string{"eu"}, "Regions")
	f.String("since", "", "Start as `time`")
	f.CountP("debug", "d", "More detail")
	f.String("trace", "", "Trace")
	f.Lookup("trace").NoOptDefVal = "all"
	f.String("secret", "", "Hidden")
	if err := f.MarkHidden("secret"); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(strings.Fields(global(t, help(t, root, "items", "list"))), " ")
	for _, want := range []string{"--region <strings> ([eu])", "--since <time>,", "-d/--debug,", "--trace[=<string>]", "--token <string>,"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "secret") {
		t.Errorf("hidden flag shown: %s", got)
	}
}

// A local flag with the name of a global one hides it, as in cobra's own block.
func TestCompact_ShadowedFlag(t *testing.T) {
	root := newTool()
	Compact(root, nil)
	list, _, err := root.Find([]string{"items", "list"})
	if err != nil {
		t.Fatal(err)
	}
	list.Flags().Int("limit", 5, "Own limit")
	if got := global(t, help(t, root, "items", "list")); strings.Contains(got, "--limit") {
		t.Errorf("shadowed flag shown as global:\n%s", got)
	}
}

func TestCompact_UnknownNamePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a text for a flag that does not exist must panic")
		}
	}()
	Compact(newTool(), map[string]string{"limt": "N"})
}

func TestCompact_GroupFlagKeepsItsDescription(t *testing.T) {
	root := newTool()
	items := root.Commands()[0]
	items.PersistentFlags().String("board", "", "Board to work on; required")
	items.PersistentFlags().Bool("old", false, "Not shown")
	if err := items.PersistentFlags().MarkHidden("old"); err != nil {
		t.Fatal(err)
	}
	Compact(root, nil, "token")

	block := global(t, help(t, root, "items", "list"))
	if !strings.HasPrefix(block, "      --board string   Board to work on; required\n  --") {
		t.Errorf("the group flag is not in full before the short lines:\n%s", block)
	}
	if strings.Contains(block, "--board <") || strings.Contains(block, "--old") {
		t.Errorf("group flag shown twice, or hidden flag shown:\n%s", block)
	}
	if !strings.Contains(block, "--limit N (50)") || !strings.Contains(block, "(--token)") {
		t.Errorf("the root's flags are not in the short lines:\n%s", block)
	}
}
