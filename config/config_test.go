package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestSave_Mode0600(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "config.toml")
	f := &File{Default: "prod", Projects: map[string]Project{"prod": {Name: "prod", APIKey: "pk_secret"}}}
	if err := Save(path, f); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("want 0600, got %o", st.Mode().Perm())
	}
}

// BUG-FIX #1: a successful Save leaves no stray temp file and round-trips; an
// O_TRUNC impl would instead truncate the live file before encoding.
func TestConfig_AtomicSaveLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	in := &File{Default: "a", Projects: map[string]Project{"a": {Name: "a", APIKey: "k"}}}
	if err := Save(path, in); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf("stray temp file left: %s", e.Name())
		}
	}
	out, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if out.Default != "a" || out.Projects["a"].APIKey != "k" {
		t.Fatalf("round-trip mismatch: %+v", out)
	}
}

func TestLoad_MissingFileIsEmpty(t *testing.T) {
	f, err := Load(filepath.Join(t.TempDir(), "nope.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Projects) != 0 || f.Default != "" {
		t.Fatalf("missing file should yield empty config, got %+v", f)
	}
}

// TestSaveTOML_CustomStructAtomic0600: a tool with its own config struct gets
// the atomic-write + 0600 guarantee via SaveTOML.
func TestSaveTOML_CustomStructAtomic0600(t *testing.T) {
	type toolProject struct {
		ClientID     string `toml:"client_id"`
		ClientSecret string `toml:"client_secret"`
	}
	type toolConfig struct {
		Default  string                 `toml:"default_project"`
		Projects map[string]toolProject `toml:"projects"`
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	in := toolConfig{Default: "p", Projects: map[string]toolProject{"p": {ClientID: "id", ClientSecret: "sec"}}}
	if err := SaveTOML(path, in); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("want 0600, got %o", st.Mode().Perm())
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf("stray temp file: %s", e.Name())
		}
	}
	var out toolConfig
	if _, err := toml.DecodeFile(path, &out); err != nil {
		t.Fatal(err)
	}
	if out.Projects["p"].ClientSecret != "sec" {
		t.Fatalf("round-trip mismatch: %+v", out)
	}
}

// TestWriteFileAtomic covers the generic byte-writer used for non-TOML configs
// (e.g. sgx's JSON store): correct content, 0600, no stray temp.
func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "config.json")
	if err := WriteFileAtomic(path, []byte(`{"k":"v"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"k":"v"}`+"\n" {
		t.Fatalf("content = %q", got)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("perm = %o, want 600", st.Mode().Perm())
	}
	ents, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range ents {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf("stray temp: %s", e.Name())
		}
	}
}

func TestFirstNonEmpty(t *testing.T) {
	if got := FirstNonEmpty("", "", "env", "file"); got != "env" {
		t.Errorf("got %q, want env", got)
	}
	if got := FirstNonEmpty("flag", "env"); got != "flag" {
		t.Errorf("got %q, want flag", got)
	}
	if got := FirstNonEmpty("", ""); got != "" {
		t.Errorf("got %q, want empty", got)
	}
}

func TestMaskSecret(t *testing.T) {
	if got := MaskSecret("pk_abcdefghwxyz"); got != "pk_ab***wxyz" {
		t.Errorf("got %q", got)
	}
	if got := MaskSecret("short"); got != "*****" {
		t.Errorf("short secret should be all stars, got %q", got)
	}
}

func TestSyntaxErrorsDoNotQuoteTheFile(t *testing.T) {
	for _, line := range []string{"api_key = SECRETVALUE", "SECRETVALUE==", `api_key = "SECRETVALUE`} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte("[projects.a]\n"+line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Load(path)
		if err == nil || strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "line ") {
			t.Errorf("%q: error %v, want the line and no value", line, err)
		}
	}
	if err := SafeParseError(os.ErrNotExist); err != os.ErrNotExist {
		t.Errorf("an error that is not about the syntax changed to %v", err)
	}
}
