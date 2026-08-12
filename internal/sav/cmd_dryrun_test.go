package sav

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// These tests are manual tools rather than assertions: they only run when
// pointed at real save files through environment variables, and exist so a
// live world can be inspected or repaired without writing throwaway code.
// The hermetic coverage lives in the other _test.go files.

// TestFixHostSaveRealWorld runs the full rebind against a world folder copy.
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

// TestRebindBuildingsRealWorld repairs structure ownership in a world that
// was already character-rebound (PALFIX_WORLD, PALFIX_NEW).
func TestRebindBuildingsRealWorld(t *testing.T) {
	dir := os.Getenv("PALFIX_WORLD")
	newID := os.Getenv("PALFIX_NEW")
	if dir == "" || newID == "" {
		t.Skip("set PALFIX_WORLD and PALFIX_NEW to run")
	}
	n, err := RebindBuildings(dir, CoopHostID, newID, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("rebound %d structures", n)
}

// loadLevel reads the Level.sav named by PALLIST_LEVEL.
func loadLevel(t *testing.T) *File {
	t.Helper()
	path := os.Getenv("PALLIST_LEVEL")
	if path == "" {
		t.Skip("set PALLIST_LEVEL to a Level.sav to run")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Read(raw)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestListPlayersRealWorld prints a world's player roster.
func TestListPlayersRealWorld(t *testing.T) {
	f := loadLevel(t)
	players, err := listPlayers(f.Data)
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

// TestWorldIntegrity reports container health and pal ownership — the checks
// worth running after any save edit.
func TestWorldIntegrity(t *testing.T) {
	f := loadLevel(t)
	containers, err := ListContainers(f.Data)
	if err != nil {
		t.Fatal(err)
	}
	held := 0
	for _, c := range containers {
		held += len(c.PalIDs)
	}
	t.Logf("containers: %d (occupied slots: %d)", len(containers), held)

	dangling, err := DanglingPalRefs(f.Data)
	if err != nil {
		t.Fatal(err)
	}
	if dangling > 0 {
		t.Errorf("%d container slots point at pals missing from the world", dangling)
	}
	t.Log("pal ownership (OwnerPlayerUId):")
	for uid, n := range CountOwnerUIDs(f.Data) {
		t.Logf("  %s -> %d", uid, n)
	}
}

// TestMapObjectOwners shows where player ids sit inside map-object blobs,
// which is how the builder field's offset was established.
func TestMapObjectOwners(t *testing.T) {
	f := loadLevel(t)
	blobs, err := ScanMapObjectBlobs(f.Data)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, b := range blobs {
		total += b.Len
	}
	t.Logf("map object blobs: %d (%d bytes)", len(blobs), total)

	ids := []string{CoopHostID}
	if players, err := listPlayers(f.Data); err == nil {
		for _, p := range players {
			ids = append(ids, p.UID)
		}
	}
	for _, id := range ids {
		g, err := ParseGUID(id)
		if err != nil {
			continue
		}
		hits := FindGUIDInBlobs(f.Data, blobs, g)
		n := 0
		for _, c := range hits {
			n += c
		}
		t.Logf("  %s: %d blobs, offsets=%v", id, n, hits)
	}
}

// TestCountOwnersInFile tallies OwnerPlayerUId in any single .sav
// (PALCOUNT_FILE), e.g. a Dimensional Pal Storage sidecar.
func TestCountOwnersInFile(t *testing.T) {
	path := os.Getenv("PALCOUNT_FILE")
	if path == "" {
		t.Skip("set PALCOUNT_FILE to a .sav to run")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Read(raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: %d bytes decompressed (saveType 0x%x)", path, len(f.Data), f.SaveType)
	for uid, n := range CountOwnerUIDs(f.Data) {
		t.Logf("  %s -> %d", uid, n)
	}
}

// TestFindGUIDInFile counts raw occurrences of 32-hex ids (PALFIND_IDS,
// comma separated) inside PALCOUNT_FILE.
func TestFindGUIDInFile(t *testing.T) {
	path := os.Getenv("PALCOUNT_FILE")
	ids := os.Getenv("PALFIND_IDS")
	if path == "" || ids == "" {
		t.Skip("set PALCOUNT_FILE and PALFIND_IDS to run")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Read(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, hex := range strings.Split(ids, ",") {
		hex = strings.TrimSpace(hex)
		if hex == "" {
			continue
		}
		g, err := ParseGUID(hex)
		if err != nil {
			t.Errorf("%s: %v", hex, err)
			continue
		}
		t.Logf("%s -> %d occurrences", hex, bytes.Count(f.Data, g[:]))
	}
}

// TestDiffSaves reports how two saves' payloads differ (PALDIFF_A/B), used to
// confirm a patch changed only what it meant to.
func TestDiffSaves(t *testing.T) {
	pa, pb := os.Getenv("PALDIFF_A"), os.Getenv("PALDIFF_B")
	if pa == "" || pb == "" {
		t.Skip("set PALDIFF_A and PALDIFF_B to run")
	}
	load := func(p string) *File {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		f, err := Read(raw)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		return f
	}
	a, b := load(pa), load(pb)
	t.Logf("A: %d bytes (saveType 0x%x)", len(a.Data), a.SaveType)
	t.Logf("B: %d bytes (saveType 0x%x)", len(b.Data), b.SaveType)
	if len(a.Data) != len(b.Data) {
		t.Fatalf("길이가 다릅니다: %d vs %d", len(a.Data), len(b.Data))
	}
	runs, start := 0, -1
	for i := range a.Data {
		if a.Data[i] != b.Data[i] {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			if runs < 8 {
				t.Logf("  차이 #%d: offset %d, 길이 %d", runs+1, start, i-start)
			}
			runs++
			start = -1
		}
	}
	if start >= 0 {
		runs++
	}
	t.Logf("총 %d개 구간이 다릅니다", runs)
}

// TestWorldOptionBool reads (PALOPT_FILE, PALOPT_NAME) and, when PALOPT_SET
// is "true"/"false", writes it.
func TestWorldOptionBool(t *testing.T) {
	path, name := os.Getenv("PALOPT_FILE"), os.Getenv("PALOPT_NAME")
	if path == "" || name == "" {
		t.Skip("set PALOPT_FILE and PALOPT_NAME to run")
	}
	cur, err := WorldOptionBool(path, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s = %v", name, cur)
	switch os.Getenv("PALOPT_SET") {
	case "true", "false":
		want := os.Getenv("PALOPT_SET") == "true"
		changed, err := SetWorldOptionBool(path, name, want)
		if err != nil {
			t.Fatal(err)
		}
		got, err := WorldOptionBool(path, name)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("set %s -> %v (changed=%v, verified=%v)", name, want, changed, got)
		if got != want {
			t.Errorf("after write, %s = %v, want %v", name, got, want)
		}
	}
}

// TestWorldOptionString reads (PALOPT_FILE, PALOPT_NAME) and writes
// PALOPT_SETSTR when given.
func TestWorldOptionString(t *testing.T) {
	path, name := os.Getenv("PALOPT_FILE"), os.Getenv("PALOPT_NAME")
	if path == "" || name == "" {
		t.Skip("set PALOPT_FILE and PALOPT_NAME to run")
	}
	cur, err := WorldOptionString(path, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s = %q", name, cur)
	want, ok := os.LookupEnv("PALOPT_SETSTR")
	if !ok {
		return
	}
	changed, err := SetWorldOptionString(path, name, want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := WorldOptionString(path, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("set %s -> %q (changed=%v, verified=%q)", name, want, changed, got)
	if got != want {
		t.Errorf("after write, %s = %q, want %q", name, got, want)
	}
}

// TestDumpWorldOption prints the settings a world carries in WorldOption.sav
// (which overrides PalWorldSettings.ini) — PALOPT_FILE.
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
	var out []byte
	for _, b := range f.Data[i:] {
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
