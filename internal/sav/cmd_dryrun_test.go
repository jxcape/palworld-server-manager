package sav

import (
	"bytes"
	"os"
	"testing"
)

// TestFixHostSaveRealWorld exercises the full pipeline against a real world
// copy when PALFIX_WORLD is set (manual/e2e use only; hermetic tests above
// cover the units).
func TestFixHostSaveRealWorld(t *testing.T) {
	dir := os.Getenv("PALFIX_WORLD")
	if dir == "" {
		t.Skip("set PALFIX_WORLD to a world folder copy to run")
	}
	newID := os.Getenv("PALFIX_NEW")
	if newID == "" {
		t.Fatal("set PALFIX_NEW to the new player id")
	}
	if err := FixHostSave(dir, CoopHostID, newID, os.Stderr); err != nil {
		t.Fatal(err)
	}
}

// TestDumpWorldOption prints the OptionSettings a world carries in
// WorldOption.sav (which overrides PalWorldSettings.ini) when PALOPT_FILE is
// set (manual/e2e use only).
func TestDumpWorldOption(t *testing.T) {
	path := os.Getenv("PALOPT_FILE")
	if path == "" {
		t.Skip("set PALOPT_FILE to a WorldOption.sav to run")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Read(raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("decompressed %d bytes, saveType 0x%x", len(f.Data), f.SaveType)
	i := bytes.Index(f.Data, []byte("Option"))
	if i < 0 {
		i = 0
	}
	// Print everything printable after the marker; the value is a UE string.
	tail := f.Data[i:]
	var out []byte
	for _, b := range tail {
		if b >= 0x20 && b < 0x7f {
			out = append(out, b)
		} else if len(out) > 0 && out[len(out)-1] != ' ' {
			out = append(out, ' ')
		}
		if len(out) > 4000 {
			break
		}
	}
	t.Logf("%s", out)
}

// TestListPlayersRealWorld prints the player roster of a real Level.sav when
// PALLIST_LEVEL is set (manual/e2e use only).
func TestListPlayersRealWorld(t *testing.T) {
	path := os.Getenv("PALLIST_LEVEL")
	if path == "" {
		t.Skip("set PALLIST_LEVEL to a Level.sav to run")
	}
	players, err := ListPlayers(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(players) == 0 {
		t.Fatal("no player characters found")
	}
	for _, p := range players {
		t.Logf("uid=%s name=%q level=%d", p.UID, p.Name, p.Level)
	}
}
