package sav

import (
	"fmt"
	"os"
)

// PlayerInfo summarizes one player character found in a world's character map.
type PlayerInfo struct {
	UID   string `json:"uid"` // 32-hex display form
	Name  string `json:"name"`
	Level int    `json:"level"`
}

// ListPlayers reads a world's Level.sav and returns its player characters
// (entries whose SaveParameter carries IsPlayer=true), so the panel can show
// who an id belongs to instead of a bare GUID.
func ListPlayers(levelPath string) ([]PlayerInfo, error) {
	raw, err := os.ReadFile(levelPath)
	if err != nil {
		return nil, err
	}
	f, err := Read(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", levelPath, err)
	}
	return listPlayers(f.Data)
}

func listPlayers(data []byte) (players []PlayerInfo, err error) {
	defer catchWalk(&err)
	w := &walker{data: data}
	w.skipGvasHeader()

	for {
		name, typ, ok := w.nextProp()
		if !ok {
			break
		}
		if name != "worldSaveData" || typ != "StructProperty" {
			w.skipValue(typ)
			continue
		}
		w.enterStruct()
		for {
			n, t, ok := w.nextProp()
			if !ok {
				break
			}
			if n != "CharacterSaveParameterMap" || t != "MapProperty" {
				w.skipValue(t)
				continue
			}
			keyType, valueType, count := w.mapHeader()
			if keyType != "StructProperty" || valueType != "StructProperty" {
				return nil, fmt.Errorf("CharacterSaveParameterMap: 예상 밖의 타입 %s/%s", keyType, valueType)
			}
			for i := 0; i < count; i++ {
				players = scanCharacterEntry(w, players)
			}
			return players, nil
		}
		break
	}
	return nil, fmt.Errorf("월드에서 캐릭터 맵을 찾지 못했습니다")
}

// scanCharacterEntry consumes one map entry, appending it to players when it
// is a player character.
func scanCharacterEntry(w *walker, players []PlayerInfo) []PlayerInfo {
	uidOff := -1
	for {
		n, t, ok := w.nextProp()
		if !ok {
			break
		}
		if n == "PlayerUId" && t == "StructProperty" {
			uidOff = w.structGuidOff(n)
		} else {
			w.skipValue(t)
		}
	}

	info := PlayerInfo{Level: 1}
	isPlayer := false
	for { // entry value: property list holding the RawData blob
		n, t, ok := w.nextProp()
		if !ok {
			break
		}
		if n != "RawData" || t != "ArrayProperty" {
			w.skipValue(t)
			continue
		}
		w.u64() // size
		if at := w.fstring(); at != "ByteProperty" {
			w.fail("CharacterSaveParameterMap RawData: 예상 밖의 배열 타입 %s", at)
		}
		w.optionalGuid()
		blobLen := int(w.u32())
		blobEnd := w.off + blobLen
		// The blob is itself GVAS-encoded: a property list with SaveParameter.
		inner := &walker{data: w.data[:blobEnd], off: w.off}
		func() {
			defer func() { recover() }() // a malformed blob just yields no info
			for {
				bn, bt, ok := inner.nextProp()
				if !ok {
					return
				}
				if bn != "SaveParameter" || bt != "StructProperty" {
					inner.skipValue(bt)
					continue
				}
				inner.enterStruct()
				for {
					pn, pt, ok := inner.nextProp()
					if !ok {
						return
					}
					switch {
					case pn == "NickName" && pt == "StrProperty":
						inner.u64()
						inner.optionalGuid()
						info.Name = inner.fstring()
					case pn == "Level" && (pt == "IntProperty" || pt == "Int64Property" || pt == "ByteProperty"):
						size := int(inner.u64())
						if pt == "ByteProperty" {
							inner.fstring()
						}
						inner.optionalGuid()
						start := inner.off
						inner.skip(size)
						switch size {
						case 1:
							info.Level = int(inner.data[start])
						case 4, 8:
							info.Level = int(int32(uint32(inner.data[start]) | uint32(inner.data[start+1])<<8 |
								uint32(inner.data[start+2])<<16 | uint32(inner.data[start+3])<<24))
						}
					case pn == "IsPlayer" && pt == "BoolProperty":
						inner.u64()
						isPlayer = inner.byte() != 0
						inner.optionalGuid()
					default:
						inner.skipValue(pt)
					}
				}
			}
		}()
		w.skip(blobLen)
	}

	if isPlayer && uidOff >= 0 {
		var g GUID
		copy(g[:], w.data[uidOff:uidOff+16])
		info.UID = g.Hex()
		players = append(players, info)
	}
	return players
}
