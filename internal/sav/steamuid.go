package sav

import (
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/go-faster/city"
)

// SteamIDToUID computes the player id a Palworld dedicated server assigns to
// a Steam account (with the Steam online subsystem active, i.e. every normal
// server): CityHash64 over the UTF-16LE bytes of the SteamID64 decimal
// string, then low32 + high32*23. This lets the panel rebind a co-op host
// directly — no join-once-and-make-a-throwaway-character step. Verified
// against a real account/world pair; every SteamID64 is 17 digits, so all
// inputs take the same hash path the verification covered.
func SteamIDToUID(steamID64 string) (GUID, error) {
	s := strings.TrimSpace(steamID64)
	if len(s) != 17 || strings.Trim(s, "0123456789") != "" || !strings.HasPrefix(s, "7656") {
		return GUID{}, fmt.Errorf("SteamID64는 7656으로 시작하는 17자리 숫자여야 합니다: %q", s)
	}
	utf16 := make([]byte, 0, len(s)*2)
	for _, r := range s {
		var tmp [2]byte
		binary.LittleEndian.PutUint16(tmp[:], uint16(r))
		utf16 = append(utf16, tmp[:]...)
	}
	h := city.Hash64(utf16)
	uid := uint32(h) + uint32(h>>32)*23

	var g GUID
	binary.LittleEndian.PutUint32(g[0:4], uid) // display group 1; rest zero
	return g, nil
}
