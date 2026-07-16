package steam

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// touch creates an empty file at path, making parent directories as needed.
func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateLegacyInstall(t *testing.T) {
	m := New(t.TempDir())
	touch(t, filepath.Join(m.legacyGameDir(), palServerBinaryName()))
	touch(t, filepath.Join(m.legacyGameDir(), "Pal", "Saved", "save.dat"))
	touch(t, filepath.Join(m.steamDir(), "steamapps", "appmanifest_"+PalServerAppID+".acf"))

	var log bytes.Buffer
	m.MigrateLegacyInstall(&log)

	if !m.Installed() {
		t.Fatalf("launcher not at %s after migration; log:\n%s", m.PalServerBinary(), log.String())
	}
	if _, err := os.Stat(filepath.Join(m.GameDir(), "Pal", "Saved", "save.dat")); err != nil {
		t.Errorf("save data not moved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.GameDir(), "steamapps", "appmanifest_"+PalServerAppID+".acf")); err != nil {
		t.Errorf("app manifest not moved: %v", err)
	}
	if _, err := os.Stat(m.legacyGameDir()); !os.IsNotExist(err) {
		t.Errorf("legacy dir still present (err=%v)", err)
	}
}

func TestMigrateLegacyInstallNoLegacy(t *testing.T) {
	m := New(t.TempDir())
	var log bytes.Buffer
	m.MigrateLegacyInstall(&log) // must not create anything or panic
	if m.Installed() {
		t.Error("nothing to migrate but Installed() is true")
	}
	if _, err := os.Stat(m.GameDir()); !os.IsNotExist(err) {
		t.Errorf("GameDir created without a migration (err=%v)", err)
	}
}

func TestMigrateLegacyInstallKeepsExistingInstall(t *testing.T) {
	m := New(t.TempDir())
	touch(t, m.PalServerBinary())
	touch(t, filepath.Join(m.legacyGameDir(), palServerBinaryName()))

	var log bytes.Buffer
	m.MigrateLegacyInstall(&log)

	// A proper install already exists; the legacy leftover must not clobber it.
	if _, err := os.Stat(filepath.Join(m.legacyGameDir(), palServerBinaryName())); err != nil {
		t.Errorf("legacy dir was touched despite existing install: %v", err)
	}
}
