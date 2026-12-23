// Package cobrahelp shortens the help pages of a cobra tool. Cobra repeats the
// full "Global Flags" block on every subcommand; Compact replaces it with a few
// lines that keep what a caller needs: names, shorthands, value types, defaults.
//
// It is the only package of clicore that imports cobra.
package cobrahelp

import (
	"fmt"
	"reflect"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	noteKey       = "clicore_help_note"
	credentialKey = "clicore_help_credential"

	width = 100
)

// Compact replaces the "Global Flags" block on the help pages of root's
// subcommands with a short one. The help of root keeps all descriptions. A
// persistent flag of a command below root is not in root's help, so it keeps its
// full line on the pages that inherit it.
//
// The lines come from the flag definitions, so a flag defined later appears by
// itself, and flags that share one variable are shown as one. Where a value
// needs more than its type, notes gives the text to print after the flag's name,
// for example {"jq": "<gjson, not jq>"}. The flags in credentials are named only
// in the pointer to the root's help.
//
// Call it after the flags in notes and credentials are defined as persistent
// flags of root: it panics on a name that does not exist. If a future cobra
// prints the block differently, the full one stays: test the help of the tool.
func Compact(root *cobra.Command, notes map[string]string, credentials ...string) {
	annotate := func(name, key, value string) {
		if err := root.PersistentFlags().SetAnnotation(name, key, []string{value}); err != nil {
			panic(fmt.Sprintf("cobrahelp: %v", err))
		}
	}
	for name, note := range notes {
		annotate(name, noteKey, note)
	}
	for _, name := range credentials {
		annotate(name, credentialKey, "")
	}

	// The finished page is edited, not cobra's usage template: a custom template
	// links text/template into the tool, which adds about 20% to its binary.
	inner := root.UsageFunc()
	var usage func(*cobra.Command) error
	usage = func(cmd *cobra.Command) error {
		root.SetUsageFunc(inner)
		page := cmd.UsageString()
		root.SetUsageFunc(usage)

		if cmd.HasAvailableInheritedFlags() {
			full := strings.TrimRightFunc(cmd.InheritedFlags().FlagUsages(), unicode.IsSpace)
			page = strings.Replace(page, "\nGlobal Flags:\n"+full, "\nGlobal Flags:\n"+compactGlobalFlags(cmd), 1)
		}
		_, err := fmt.Fprint(cmd.OutOrStderr(), page)
		return err
	}
	root.SetUsageFunc(usage)
}

func compactGlobalFlags(cmd *cobra.Command) string {
	var flags []*pflag.Flag
	group := pflag.NewFlagSet("", pflag.ContinueOnError)
	cmd.InheritedFlags().VisitAll(func(f *pflag.Flag) {
		switch {
		case cmd.Root().PersistentFlags().Lookup(f.Name) != f:
			group.AddFlag(f)
		case !f.Hidden:
			flags = append(flags, f)
		}
	})
	full := group.FlagUsages()

	var items, credentials []string
	for _, f := range flags {
		if _, ok := f.Annotations[credentialKey]; ok {
			credentials = append(credentials, "--"+f.Name)
			continue
		}
		if mainFlag(f, flags) != f {
			continue
		}
		item := describe(f)
		for _, other := range flags {
			if other != f && mainFlag(other, flags) == f {
				item += " (=--" + other.Name + ")"
			}
		}
		items = append(items, item)
	}

	pointer := "details: " + cmd.Root().CommandPath() + " --help"
	if len(credentials) > 0 {
		pointer = "credentials (" + strings.Join(credentials, ", ") + ") and " + pointer
	}
	if len(items) == 0 {
		return full + "  " + pointer
	}
	for i := range items[:len(items)-1] {
		items[i] += ","
	}
	items[len(items)-1] += ";"
	return full + wrap(append(items, pointer))
}

// mainFlag returns the flag that stands for all flags bound to f's variable: the
// first one that does not call itself an alias, or else the first one.
func mainFlag(f *pflag.Flag, flags []*pflag.Flag) *pflag.Flag {
	var first *pflag.Flag
	for _, other := range flags {
		if other != f && !sameVariable(f, other) {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(other.Usage), "alias ") {
			return other
		}
		if first == nil {
			first = other
		}
	}
	return first
}

func sameVariable(a, b *pflag.Flag) bool {
	// Only pointers are compared: other kinds of Value may not be comparable.
	return reflect.ValueOf(a.Value).Kind() == reflect.Pointer && a.Value == b.Value
}

// describe gives "-q/--quiet", "--limit N (50)" or "--name <string>".
func describe(f *pflag.Flag) string {
	s := "--" + f.Name
	if f.Shorthand != "" && f.ShorthandDeprecated == "" {
		s = "-" + f.Shorthand + "/" + s
	}
	kind := f.Value.Type()
	if note, ok := f.Annotations[noteKey]; ok {
		s += " " + note[0]
	} else if kind != "bool" && kind != "count" {
		value, _ := pflag.UnquoteUsage(f)
		if value == "int" {
			value = "N"
		} else {
			value = "<" + value + ">"
		}
		if f.NoOptDefVal != "" {
			s += "[=" + value + "]"
		} else {
			s += " " + value
		}
	}
	switch f.DefValue {
	case "", "0", "0s", "false", "[]", "<nil>":
		return s
	}
	return s + " (" + f.DefValue + ")"
}

// wrap joins the items to indented lines of at most width characters. An item is
// never split.
func wrap(items []string) string {
	var b strings.Builder
	line := " "
	for _, item := range items {
		if line != " " && len(line)+1+len(item) > width {
			b.WriteString(line + "\n")
			line = " "
		}
		line += " " + item
	}
	b.WriteString(line)
	return b.String()
}
