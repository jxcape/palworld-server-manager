package sav

import (
	"fmt"
)

// Character containers hold a player's pals: the party, the Pal Box, and a
// base's storage. Ownership is NOT recorded in them — the link runs the other
// way, from the player save's PalStorageContainerId/OtomoCharacterContainerId
// to a container id. (Each slot does carry a 16-byte field that looks like a
// player id, but it reads 00..01 for every player in a co-op-imported world,
// so it is not an owner and must not be rewritten during a rebind.)
//
// What is worth checking after a rebind is that every occupied slot still
// points at a pal that exists in the world.

// Container is one CharacterContainerSaveData entry.
type Container struct {
	ID       string
	Capacity int      // SlotNum: total size; the slot array only stores used slots
	PalIDs   []string // InstanceId of each occupied slot
}

// ListContainers reports the character containers in a world.
func ListContainers(levelData []byte) (containers []Container, err error) {
	defer catchWalk(&err)
	w := &walker{data: levelData}
	w.skipGvasHeader()
	off, ok := findWorldMap(w, "CharacterContainerSaveData")
	if !ok {
		return nil, fmt.Errorf("월드에서 CharacterContainerSaveData를 찾지 못했습니다")
	}
	w.off = off
	return scanContainers(w)
}

// findWorldMap positions the walker at the body of a named map inside
// worldSaveData, returning that offset.
func findWorldMap(w *walker, name string) (int, bool) {
	for {
		n, typ, ok := w.nextProp()
		if !ok {
			return 0, false
		}
		if n != "worldSaveData" || typ != "StructProperty" {
			w.skipValue(typ)
			continue
		}
		w.enterStruct()
		for {
			n2, t2, ok := w.nextProp()
			if !ok {
				return 0, false
			}
			if n2 == name && t2 == "MapProperty" {
				return w.off, true
			}
			w.skipValue(t2)
		}
	}
}

func scanContainers(w *walker) ([]Container, error) {
	keyType, valueType, count := w.mapHeader()
	if keyType != "StructProperty" || valueType != "StructProperty" {
		return nil, fmt.Errorf("CharacterContainerSaveData: 예상 밖의 타입 %s/%s", keyType, valueType)
	}
	out := make([]Container, 0, count)
	for i := 0; i < count; i++ {
		var id GUID
		for { // key: property list holding ID
			n, t, ok := w.nextProp()
			if !ok {
				break
			}
			if n == "ID" && t == "StructProperty" {
				off := w.structGuidOff(n)
				copy(id[:], w.data[off:off+16])
			} else {
				w.skipValue(t)
			}
		}
		c := Container{ID: id.Hex()}
		for { // value
			n, t, ok := w.nextProp()
			if !ok {
				break
			}
			switch {
			case n == "Slots" && t == "ArrayProperty":
				pals, err := scanContainerSlots(w)
				if err != nil {
					return nil, err
				}
				c.PalIDs = pals
			case n == "SlotNum" && t == "IntProperty":
				w.u64()
				w.optionalGuid()
				c.Capacity = int(w.i32())
			default:
				w.skipValue(t)
			}
		}
		out = append(out, c)
	}
	return out, nil
}

// scanContainerSlots returns the pal instance id held by each occupied slot.
// A slot's RawData is (unused id, instance_id, permission byte).
func scanContainerSlots(w *walker) ([]string, error) {
	w.u64() // property size
	if et := w.fstring(); et != "StructProperty" {
		return nil, fmt.Errorf("Slots: 예상 밖의 배열 타입 %s", et)
	}
	w.optionalGuid()
	count := int(w.u32())
	w.fstring() // prop name
	w.fstring() // prop type
	w.u64()     // inner size
	w.fstring() // struct type name
	w.skip(16)  // struct id
	w.skip(1)

	var pals []string
	for i := 0; i < count; i++ {
		for {
			n, t, ok := w.nextProp()
			if !ok {
				break
			}
			if n != "RawData" || t != "ArrayProperty" {
				w.skipValue(t)
				continue
			}
			w.u64()
			if at := w.fstring(); at != "ByteProperty" {
				return nil, fmt.Errorf("슬롯 RawData: 예상 밖의 배열 타입 %s", at)
			}
			w.optionalGuid()
			blobLen := int(w.u32())
			start := w.off
			w.skip(blobLen)
			if blobLen >= 32 {
				var inst GUID
				copy(inst[:], w.data[start+16:start+32])
				if hex := inst.Hex(); hex != emptyGUIDHex {
					pals = append(pals, hex)
				}
			}
		}
	}
	return pals, nil
}

const emptyGUIDHex = "00000000000000000000000000000000"

// CharacterInstanceIDs returns every InstanceId key in the world's character
// map.
func CharacterInstanceIDs(levelData []byte) (ids map[string]bool, err error) {
	defer catchWalk(&err)
	w := &walker{data: levelData}
	w.skipGvasHeader()
	off, ok := findWorldMap(w, "CharacterSaveParameterMap")
	if !ok {
		return nil, fmt.Errorf("월드에서 CharacterSaveParameterMap을 찾지 못했습니다")
	}
	w.off = off
	_, _, count := w.mapHeader()
	ids = make(map[string]bool, count)
	for i := 0; i < count; i++ {
		var inst GUID
		for {
			n, t, ok := w.nextProp()
			if !ok {
				break
			}
			if n == "InstanceId" && t == "StructProperty" {
				o := w.structGuidOff(n)
				copy(inst[:], w.data[o:o+16])
			} else {
				w.skipValue(t)
			}
		}
		w.skipStructBody() // entry value
		ids[inst.Hex()] = true
	}
	return ids, nil
}

// DanglingPalRefs counts container slots pointing at pals that are not in the
// world's character map — a sign that a save edit lost data.
func DanglingPalRefs(levelData []byte) (int, error) {
	containers, err := ListContainers(levelData)
	if err != nil {
		return 0, err
	}
	ids, err := CharacterInstanceIDs(levelData)
	if err != nil {
		return 0, err
	}
	missing := 0
	for _, c := range containers {
		for _, pal := range c.PalIDs {
			if !ids[pal] {
				missing++
			}
		}
	}
	return missing, nil
}

// CountOwnerUIDs tallies every serialized OwnerPlayerUId value, keyed by the
// 32-hex player id. Pals record their owner this way, so this shows whether a
// rebind reached all of a player's pals.
func CountOwnerUIDs(data []byte) map[string]int {
	prefix := ownerUIDPrefix()
	counts := map[string]int{}
	for off := 0; ; {
		i := indexFrom(data, prefix, off)
		if i < 0 {
			break
		}
		valOff := i + len(prefix)
		if valOff+16 > len(data) {
			break
		}
		var g GUID
		copy(g[:], data[valOff:valOff+16])
		counts[g.Hex()]++
		off = valOff
	}
	return counts
}
