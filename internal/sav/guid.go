package sav

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
)

// GUID is the 16-byte on-disk form of an Unreal FGuid: four little-endian
// uint32 groups. Palworld's player ids (save filenames, panel input) are the
// 32-hex-digit display form, which is simply each group printed as %08X.
type GUID [16]byte

// ParseGUID converts a 32-hex player id (e.g. a Players/*.sav filename
// without extension) into its on-disk bytes.
func ParseGUID(s string) (GUID, error) {
	s = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), "-", ""))
	var g GUID
	if len(s) != 32 {
		return g, fmt.Errorf("player id must be 32 hex chars, got %q", s)
	}
	raw, err := hex.DecodeString(s)
	if err != nil {
		return g, fmt.Errorf("invalid player id %q: %w", s, err)
	}
	for i := 0; i < 4; i++ {
		group := binary.BigEndian.Uint32(raw[i*4:]) // display order
		binary.LittleEndian.PutUint32(g[i*4:], group)
	}
	return g, nil
}

// Hex returns the 32-hex uppercase display form (as used in filenames).
func (g GUID) Hex() string {
	var out [16]byte
	for i := 0; i < 4; i++ {
		group := binary.LittleEndian.Uint32(g[i*4:])
		binary.BigEndian.PutUint32(out[i*4:], group)
	}
	return strings.ToUpper(hex.EncodeToString(out[:]))
}
