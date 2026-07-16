package world

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"palserver-manager/internal/config"
)

// fakeWorld builds a minimal world folder and returns its path.
func fakeWorld(t *testing.T, root, id string, withOption bool) string {
	t.Helper()
	dir := filepath.Join(root, id)
	for _, f := range []string{"Level.sav", "LevelMeta.sav", filepath.Join("Players", "AAAA.sav"), filepath.Join("Players", "BBBB.sav")} {
		path := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("sav"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if withOption {
		if err := os.WriteFile(filepath.Join(dir, "WorldOption.sav"), []byte("opt"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestInspectRejectsNonWorld(t *testing.T) {
	if _, err := Inspect(t.TempDir()); err == nil {
		t.Error("expected error for a folder without Level.sav")
	}
}

func TestImportCopiesWorldAndActivates(t *testing.T) {
	gameDir := t.TempDir()
	src := fakeWorld(t, t.TempDir(), "ABC123", true)

	var log bytes.Buffer
	id, err := Import(src, gameDir, true, &log)
	if err != nil {
		t.Fatalf("Import: %v\n%s", err, log.String())
	}
	if id != "ABC123" {
		t.Errorf("id = %q", id)
	}
	dest := filepath.Join(ServerWorldsDir(gameDir), "ABC123")
	for _, f := range []string{"Level.sav", "WorldOption.sav", filepath.Join("Players", "AAAA.sav")} {
		if _, err := os.Stat(filepath.Join(dest, f)); err != nil {
			t.Errorf("missing %s after import: %v", f, err)
		}
	}
	if got := ActiveWorld(gameDir); got != "ABC123" {
		t.Errorf("ActiveWorld = %q, want ABC123", got)
	}
	// Importing again must refuse rather than clobber the copy.
	if _, err := Import(src, gameDir, true, &log); err == nil {
		t.Error("expected error importing over an existing server world")
	}
}

func TestImportDropsWorldOptionWhenAsked(t *testing.T) {
	gameDir := t.TempDir()
	src := fakeWorld(t, t.TempDir(), "OPTOUT", true)

	var log bytes.Buffer
	if _, err := Import(src, gameDir, false, &log); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(ServerWorldsDir(gameDir), "OPTOUT")
	if _, err := os.Stat(filepath.Join(dest, "WorldOption.sav")); !os.IsNotExist(err) {
		t.Errorf("WorldOption.sav should have been removed (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(src, "WorldOption.sav")); err != nil {
		t.Errorf("source WorldOption.sav must stay untouched: %v", err)
	}
}

func TestImportSwitchesExistingServerWorldWithoutCopy(t *testing.T) {
	gameDir := t.TempDir()
	a := fakeWorld(t, ServerWorldsDir(gameDir), "AAAA", false)
	fakeWorld(t, ServerWorldsDir(gameDir), "BBBB", false)
	if err := SetActive(gameDir, "BBBB"); err != nil {
		t.Fatal(err)
	}

	var log bytes.Buffer
	if _, err := Import(a, gameDir, true, &log); err != nil {
		t.Fatal(err)
	}
	if got := ActiveWorld(gameDir); got != "AAAA" {
		t.Errorf("ActiveWorld = %q, want AAAA", got)
	}
	worlds := Discover(gameDir)
	server := 0
	for _, w := range worlds {
		if w.Source == "server" {
			server++
		}
	}
	if server != 2 {
		t.Errorf("expected 2 server worlds after switching, got %d", server)
	}
}

func TestSetActivePreservesExistingIni(t *testing.T) {
	gameDir := t.TempDir()
	path := config.LocalSettingsPath(gameDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	existing := "[/Script/Pal.PalGameLocalSettings]\nDedicatedServerName=OLD\nAudioSettings=(Master=0.5)\n"
	if err := os.WriteFile(path, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SetActive(gameDir, "NEW"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	got := string(b)
	if !strings.Contains(got, "DedicatedServerName=NEW") || strings.Contains(got, "OLD") {
		t.Errorf("key not replaced:\n%s", got)
	}
	if !strings.Contains(got, "AudioSettings=(Master=0.5)") {
		t.Errorf("unrelated keys must survive:\n%s", got)
	}
}

func TestDiscoverFindsCoopSaves(t *testing.T) {
	gameDir := t.TempDir()
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	fakeWorld(t, filepath.Join(local, "Pal", "Saved", "SaveGames", "76561198000000000"), "COOPWORLD1", true)

	worlds := Discover(gameDir)
	if len(worlds) != 1 {
		t.Fatalf("expected 1 co-op world, got %d", len(worlds))
	}
	w := worlds[0]
	if w.Source != "coop" || w.ID != "COOPWORLD1" || !w.HasWorldOption || w.Players != 2 {
		t.Errorf("unexpected world: %+v", w)
	}
}
