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
