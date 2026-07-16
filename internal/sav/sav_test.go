package sav

import (
	"bytes"
	"testing"
)

func TestGUIDRoundTrip(t *testing.T) {
	cases := map[string][16]byte{
		// The co-op host id: last display group 0x00000001 → LE byte at index 12.
		"00000000000000000000000000000001": {0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0},
		// First display group 0xEBEBBA38 → LE bytes 38 BA EB EB.
		"EBEBBA38000000000000000000000000": {0x38, 0xBA, 0xEB, 0xEB},
		"0123456789ABCDEF0123456789ABCDEF": {0x67, 0x45, 0x23, 0x01, 0xEF, 0xCD, 0xAB, 0x89, 0x67, 0x45, 0x23, 0x01, 0xEF, 0xCD, 0xAB, 0x89},
	}
	for hex, want := range cases {
		g, err := ParseGUID(hex)
		if err != nil {
			t.Fatalf("ParseGUID(%s): %v", hex, err)
		}
		if g != GUID(want) {
			t.Errorf("ParseGUID(%s) = % x, want % x", hex, g[:], want[:])
		}
		if got := g.Hex(); got != hex {
			t.Errorf("round trip %s -> %s", hex, got)
		}
	}
	if _, err := ParseGUID("nope"); err == nil {
		t.Error("expected error for short id")
	}
}

func TestSteamIDToUID(t *testing.T) {
	// Real account/world pair this project was validated against.
	g, err := SteamIDToUID("76561198171082033")
	if err != nil {
		t.Fatal(err)
	}
	if got := g.Hex(); got != "EBEBBA38000000000000000000000000" {
		t.Errorf("SteamIDToUID = %s, want EBEBBA38000000000000000000000000", got)
	}
	for _, bad := range []string{"", "12345", "7656119817108203a", "86561198171082033"} {
		if _, err := SteamIDToUID(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestPlZRoundTrip(t *testing.T) {
	payload := bytes.Repeat([]byte("GVAS fake payload "), 100)
	for _, saveType := range []byte{0x31, 0x32} {
		f := &File{Data: payload, SaveType: saveType}
		enc := f.WritePlZ()
		got, err := Read(enc)
		if err != nil {
			t.Fatalf("type 0x%x: %v", saveType, err)
		}
		if !bytes.Equal(got.Data, payload) || got.SaveType != saveType {
			t.Errorf("type 0x%x: round trip mismatch", saveType)
		}
	}
}

func TestReadRejectsGarbage(t *testing.T) {
	if _, err := Read([]byte("short")); err == nil {
		t.Error("expected error for short input")
	}
	bad := make([]byte, 64)
	copy(bad[8:], "XyZ")
	bad[11] = 0x31
	if _, err := Read(bad); err == nil {
		t.Error("expected error for unknown magic")
	}
}
