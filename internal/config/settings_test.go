package config

import (
	"os"
	"strings"
	"testing"
)

func TestDefaultsAreValid(t *testing.T) {
	s := Defaults()
	ini := s.INI()
	if !strings.HasPrefix(ini, "[/Script/Pal.PalGameWorldSettings]\n") {
		t.Fatalf("missing section header:\n%s", ini)
	}
	if !strings.Contains(ini, "OptionSettings=(") {
		t.Fatalf("missing OptionSettings payload:\n%s", ini)
	}
	// Stock values must survive untouched.
	for _, want := range []string{
		"ExpRate=1.000000",
		"ServerName=\"Default Palworld Server\"",
		"ServerPlayerMaxNum=32",
		"bIsPvP=False",
		"DeathPenalty=All",
	} {
		if !strings.Contains(ini, want) {
			t.Errorf("default ini missing %q", want)
		}
	}
}

func TestSetFormatsByKind(t *testing.T) {
	s := Defaults()
	cases := map[string]struct{ in, wantLiteral string }{
		"ExpRate":            {"2", "ExpRate=2.000000"},
		"ServerName":         {"My Server", `ServerName="My Server"`},
		"bIsPvP":             {"true", "bIsPvP=True"},
		"bEnableFastTravel":  {"no", "bEnableFastTravel=False"},
		"ServerPlayerMaxNum": {"16", "ServerPlayerMaxNum=16"},
		"DeathPenalty":       {"None", "DeathPenalty=None"},
	}
	for key, c := range cases {
		if err := s.Set(key, c.in); err != nil {
			t.Fatalf("Set(%q, %q): %v", key, c.in, err)
		}
	}
	ini := s.INI()
	for key, c := range cases {
		if !strings.Contains(ini, c.wantLiteral) {
			t.Errorf("Set(%q, %q): ini missing %q\n%s", key, c.in, c.wantLiteral, ini)
		}
	}
}

func TestSetRejectsBadInput(t *testing.T) {
	s := Defaults()
	if err := s.Set("ExpRate", "fast"); err == nil {
		t.Error("expected error for non-numeric float")
	}
	if err := s.Set("ServerPlayerMaxNum", "3.5"); err == nil {
		t.Error("expected error for non-integer int")
	}
	if err := s.Set("NoSuchKey", "x"); err == nil {
		t.Error("expected error for unknown key")
	}
}

func TestStringEscaping(t *testing.T) {
	s := Defaults()
	if err := s.Set("ServerName", `he said "hi"`); err != nil {
		t.Fatal(err)
	}
	if got := s.Display("ServerName"); got != `he said "hi"` {
		t.Errorf("round-trip mismatch: got %q", got)
	}
	if !strings.Contains(s.INI(), `ServerName="he said \"hi\""`) {
		t.Errorf("quote not escaped:\n%s", s.INI())
	}
}

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	s := Defaults()
	if err := s.Write(dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(ConfigPath(dir))
	if err != nil {
		t.Fatalf("ini not written: %v", err)
	}
	if !strings.Contains(string(b), "OptionSettings=(") {
		t.Errorf("written ini malformed:\n%s", b)
	}
}
