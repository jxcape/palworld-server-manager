package sav

import (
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
