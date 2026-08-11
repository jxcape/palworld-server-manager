package sav

import (
	"bytes"
	"testing"
)

// fakeBlobs builds map-object blobs of the real shape: a builder id sits at
// buildOwnerOffset, and unowned structures leave it zero — which puts the
// co-op host's byte pattern (twelve zeros then 01 00 00 00) four bytes later,
// the exact trap a naive search falls into.
func fakeBlobs(t *testing.T, owners []string, unowned int) ([]byte, []MapObjectBlob) {
	t.Helper()
	const blobLen = 260
	var data []byte
	var blobs []MapObjectBlob

	add := func(owner GUID, restrictType byte) {
		blob := make([]byte, blobLen)
		copy(blob[buildOwnerOffset:], owner[:])
		blob[buildOwnerOffset+16] = restrictType // interact_restrict_type
		blobs = append(blobs, MapObjectBlob{Start: len(data), Len: blobLen})
		data = append(data, blob...)
	}
	for _, hex := range owners {
		g, err := ParseGUID(hex)
		if err != nil {
			t.Fatal(err)
		}
		add(g, 0)
	}
	for i := 0; i < unowned; i++ {
		add(GUID{}, 1) // zero owner + restrict type 1 == the decoy pattern
	}
	return data, blobs
}

func TestDeriveBuildOwnerOffset(t *testing.T) {
	friend := "8F3D3B7C000000000000000000000000"
	data, blobs := fakeBlobs(t, []string{friend, friend, CoopHostID}, 3)

	fg, _ := ParseGUID(friend)
	off, votes := deriveBuildOwnerOffset(data, blobs, []GUID{fg})
	if off != buildOwnerOffset {
		t.Errorf("offset = %d, want %d", off, buildOwnerOffset)
	}
	if votes != 2 {
		t.Errorf("votes = %d, want 2 (the friend's two structures)", votes)
	}

	// With no reference player we fall back to the documented offset.
	off, votes = deriveBuildOwnerOffset(data, blobs, nil)
	if off != buildOwnerOffset || votes != 0 {
		t.Errorf("fallback = (%d, %d), want (%d, 0)", off, votes, buildOwnerOffset)
	}
}

func TestPlanMapObjectPatchesLeavesUnownedAlone(t *testing.T) {
	friend := "8F3D3B7C000000000000000000000000"
	newID := "EBEBBA38000000000000000000000000"
	data, blobs := fakeBlobs(t, []string{friend, CoopHostID, CoopHostID}, 4)

	oldG, _ := ParseGUID(CoopHostID)
	newG, _ := ParseGUID(newID)
	fg, _ := ParseGUID(friend)
	swap := swapper{oldG, newG}

	offset, _ := deriveBuildOwnerOffset(data, blobs, []GUID{fg})
	var patches []patch
	for _, b := range blobs {
		at := b.Start + offset
		if next, ok := swap.other(data[at : at+16]); ok {
			patches = append(patches, patch{at, next})
		}
	}
	if len(patches) != 2 {
		t.Fatalf("patched %d structures, want 2 (the host's)", len(patches))
	}
	for _, p := range patches {
		p.apply(data)
	}

	// The host's structures moved; the friend's and the unowned ones did not.
	if got := bytes.Count(data, newG[:]); got != 2 {
		t.Errorf("new owner appears %d times, want 2", got)
	}
	if got := bytes.Count(data, fg[:]); got != 1 {
		t.Errorf("friend's structure was disturbed (%d occurrences, want 1)", got)
	}
	// Every unowned structure must still read as zero-owner.
	for _, b := range blobs[3:] {
		at := b.Start + offset
		if !bytes.Equal(data[at:at+16], make([]byte, 16)) {
			t.Errorf("unowned structure at %d was rewritten", b.Start)
		}
	}
	// The decoy pattern (zeros + 01) is still present and untouched: proof we
	// keyed on the field position, not on a byte search.
	if got := bytes.Count(data, oldG[:]); got != 4 {
		t.Errorf("decoy pattern count = %d, want 4 (one per unowned structure)", got)
	}
}

func TestRebindBuildingsRejectsBadIDs(t *testing.T) {
	if _, err := RebindBuildings(t.TempDir(), "nope", "EBEBBA38000000000000000000000000", nil); err == nil {
		t.Error("expected error for a malformed old id")
	}
	if _, err := RebindBuildings(t.TempDir(), CoopHostID, "short", nil); err == nil {
		t.Error("expected error for a malformed new id")
	}
}
