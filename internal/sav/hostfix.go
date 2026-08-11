package sav

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// CoopHostID is the fixed player id Palworld gives the host of a co-op
// world. A dedicated server issues the same person a real account-derived id
// instead, which is why an imported co-op host must be rebound.
const CoopHostID = "00000000000000000000000000000001"

// patch is a pending same-length edit: 16 GUID bytes at an absolute offset.
type patch struct {
	off int
	val GUID
}

func (p patch) apply(data []byte) { copy(data[p.off:p.off+16], p.val[:]) }

// swapper maps between the two ids of a swap.
type swapper struct{ a, b GUID }

// other returns the counterpart when cur is one of the pair.
func (s swapper) other(cur []byte) (GUID, bool) {
	if bytes.Equal(cur, s.a[:]) {
		return s.b, true
	}
	if bytes.Equal(cur, s.b[:]) {
		return s.a, true
	}
	return GUID{}, false
}

// FixHostSave rebinds the character saved under oldHex to newHex inside
// worldDir. World data (character-map keys, guild rosters, and every
// OwnerPlayerUId pal-ownership reference) is swapped between the two ids the
// way current community tools do; the throwaway character's map entries park
// under the old id. Its player FILE is deleted rather than re-keyed — the
// old id is unreachable on a dedicated server, and its absence is what tells
// the panel the world no longer needs fixing (also preventing an accidental
// second run from swapping everything back). All parsing must succeed before
// a single byte is written; files are rewritten as PlZ. The server must be
// stopped and the caller is responsible for backups.
func FixHostSave(worldDir, oldHex, newHex string, log io.Writer) error {
	oldG, err := ParseGUID(oldHex)
	if err != nil {
		return err
	}
	newG, err := ParseGUID(newHex)
	if err != nil {
		return err
	}
	if oldG == newG {
		return fmt.Errorf("이전할 ID와 새 ID가 같습니다")
	}
	swap := swapper{oldG, newG}

	playersDir := filepath.Join(worldDir, "Players")
	oldPath := filepath.Join(playersDir, oldG.Hex()+".sav")
	newPath := filepath.Join(playersDir, newG.Hex()+".sav")
	levelPath := filepath.Join(worldDir, "Level.sav")

	oldRaw, err := os.ReadFile(oldPath)
	if err != nil {
		return fmt.Errorf("이전할 캐릭터 파일이 없습니다: %w", err)
	}
	levelRaw, err := os.ReadFile(levelPath)
	if err != nil {
		return err
	}

	oldSav, err := Read(oldRaw)
	if err != nil {
		return fmt.Errorf("%s: %w", oldPath, err)
	}
	level, err := Read(levelRaw)
	if err != nil {
		return fmt.Errorf("%s: %w", levelPath, err)
	}

	oldPatches, oldInst, err := planPlayerPatches(oldSav.Data, oldG, newG)
	if err != nil {
		return fmt.Errorf("기존 캐릭터 파일 분석 실패: %w", err)
	}

	// A throwaway character under the new id is optional: with the id
	// computed from the Steam account there is nothing to park, so its
	// patches and instance simply don't exist (zero instance matches
	// nothing during the level scan).
	var newSav *File
	var newPatches []patch
	var newInst GUID
	if newRaw, err := os.ReadFile(newPath); err == nil {
		if newSav, err = Read(newRaw); err != nil {
			return fmt.Errorf("%s: %w", newPath, err)
		}
		if newPatches, newInst, err = planPlayerPatches(newSav.Data, newG, oldG); err != nil {
			return fmt.Errorf("새 캐릭터 파일 분석 실패: %w", err)
		}
		fmt.Fprintf(log, "캐릭터 인스턴스: 기존 %s / 임시 %s\n", oldInst.Hex(), newInst.Hex())
	} else {
		fmt.Fprintf(log, "캐릭터 인스턴스: 기존 %s (임시 캐릭터 없이 진행)\n", oldInst.Hex())
	}

	levelPatches, stats, err := planLevelPatches(level.Data, swap, oldInst, newInst)
	if err != nil {
		return fmt.Errorf("Level.sav 분석 실패: %w", err)
	}
	fmt.Fprintf(log, "월드 재연결: 캐릭터 맵 %d건, 길드 참조 %d건, 팰 소유권 %d건, 건물 %d건(오프셋 %d)\n",
		stats.charKeys, stats.guildRefs, stats.owners, stats.built, stats.builtOffset)

	// All parsing succeeded — mutate in memory, then write.
	for _, p := range oldPatches {
		p.apply(oldSav.Data)
	}
	if newSav != nil {
		for _, p := range newPatches {
			p.apply(newSav.Data)
		}
	}
	for _, p := range levelPatches {
		p.apply(level.Data)
	}
	if err := clearAtomicSaveState(worldDir, log); err != nil {
		return err
	}
	if err := os.WriteFile(levelPath, level.WritePlZ(), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(newPath, oldSav.WritePlZ(), 0o644); err != nil {
		return err
	}
	if err := os.Remove(oldPath); err != nil {
		fmt.Fprintf(log, "경고: 임시 캐릭터 파일(%s) 삭제 실패: %v\n", filepath.Base(oldPath), err)
	} else {
		fmt.Fprintf(log, "임시 캐릭터 파일(%s)을 삭제했습니다 (월드 백업에 보존됨).\n", filepath.Base(oldPath))
	}
	swapDPSFiles(playersDir, oldG, newG, swap, log)
	fmt.Fprintf(log, "완료: %s -> %s\n", oldG.Hex(), newG.Hex())
	return nil
}

// clearAtomicSaveState removes Palworld 1.0's transactional save leftovers
// from a world before we modify it. The server keeps the previous save in
// world_save_bak plus a staged copy in world_save_temp, coordinated by a
// manifest — and on boot it silently rolls the world back from world_save_bak
// when that state disagrees with the save files, which would wipe our edits
// (verified empirically 2026-07-17; no community tool documents this). The
// caller's backup has already preserved copies of everything removed here.
func clearAtomicSaveState(worldDir string, log io.Writer) error {
	removed := []string{}
	for _, dir := range []string{"world_save_bak", "world_save_temp"} {
		path := filepath.Join(worldDir, dir)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("%s 제거 실패 — 서버가 부팅 시 수정을 되돌릴 수 있어 중단합니다: %w", dir, err)
		}
		removed = append(removed, dir)
	}
	manifest := filepath.Join(worldDir, ".atomic_save_update_manifest_world.json")
	if err := os.Remove(manifest); err == nil {
		removed = append(removed, filepath.Base(manifest))
	}
	tmps, _ := filepath.Glob(filepath.Join(worldDir, "*.new_tmp"))
	playerTmps, _ := filepath.Glob(filepath.Join(worldDir, "Players", "*.new_tmp"))
	for _, t := range append(tmps, playerTmps...) {
		if err := os.Remove(t); err == nil {
			removed = append(removed, filepath.Base(t))
		}
	}
	if len(removed) > 0 {
		fmt.Fprintf(log, "이전 저장 트랜잭션 상태 정리(부팅 롤백 방지): %v\n", removed)
	}
	return nil
}

// swapDPSFiles trades the Dimensional Pal Storage sidecar files, patching
// owner references inside. Best-effort: worlds without DPS have none.
func swapDPSFiles(playersDir string, oldG, newG GUID, swap swapper, log io.Writer) {
	oldPath := filepath.Join(playersDir, oldG.Hex()+"_dps.sav")
	newPath := filepath.Join(playersDir, newG.Hex()+"_dps.sav")
	load := func(path string) *File {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		f, err := Read(raw)
		if err != nil {
			fmt.Fprintf(log, "경고: %s 해석 실패(%v) — 그대로 둡니다\n", filepath.Base(path), err)
			return nil
		}
		for _, p := range ownerUIDPatches(f.Data, swap) {
			p.apply(f.Data)
		}
		return f
	}
	oldDPS, newDPS := load(oldPath), load(newPath)
	if oldDPS == nil && newDPS == nil {
		return
	}
	_ = os.Remove(oldPath)
	_ = os.Remove(newPath)
	if oldDPS != nil {
		_ = os.WriteFile(newPath, oldDPS.WritePlZ(), 0o644)
	}
	if newDPS != nil {
		_ = os.WriteFile(oldPath, newDPS.WritePlZ(), 0o644)
	}
	fmt.Fprintln(log, "차원 팰 보관함(_dps) 파일도 교환했습니다.")
}

// planPlayerPatches locates the two PlayerUId fields in a player save
// (which must currently equal cur), captures the character's InstanceId,
// and plans their replacement with next.
func planPlayerPatches(data []byte, cur, next GUID) (patches []patch, instance GUID, err error) {
	defer catchWalk(&err)
	w := &walker{data: data}
	w.skipGvasHeader()

	var foundSave, foundUID, foundInd, foundInst bool
	for {
		name, typ, ok := w.nextProp()
		if !ok {
			break
		}
		if name != "SaveData" || typ != "StructProperty" {
			w.skipValue(typ)
			continue
		}
		foundSave = true
		w.enterStruct()
		for {
			n, t, ok := w.nextProp()
			if !ok {
				break
			}
			switch {
			case n == "PlayerUId" && t == "StructProperty":
				off := w.structGuidOff(n)
				if !bytes.Equal(data[off:off+16], cur[:]) {
					return nil, instance, fmt.Errorf("PlayerUId가 %s이(가) 아닙니다", cur.Hex())
				}
				patches = append(patches, patch{off, next})
				foundUID = true
			case n == "IndividualId" && t == "StructProperty":
				foundInd = true
				w.enterStruct()
				for {
					n2, t2, ok := w.nextProp()
					if !ok {
						break
					}
					switch {
					case n2 == "PlayerUId" && t2 == "StructProperty":
						patches = append(patches, patch{w.structGuidOff(n2), next})
					case n2 == "InstanceId" && t2 == "StructProperty":
						off := w.structGuidOff(n2)
						copy(instance[:], data[off:off+16])
						foundInst = true
					default:
						w.skipValue(t2)
					}
				}
			default:
				w.skipValue(t)
			}
		}
		break
	}
	if !foundSave || !foundUID || !foundInd || !foundInst {
		return nil, instance, fmt.Errorf("캐릭터 파일에서 식별자를 찾지 못했습니다 (SaveData=%v PlayerUId=%v IndividualId=%v InstanceId=%v)",
			foundSave, foundUID, foundInd, foundInst)
	}
	return patches, instance, nil
}

type levelStats struct {
	charKeys    int
	guildRefs   int
	owners      int
	built       int
	builtOffset int
}

// planLevelPatches locates both character-map keys, guild-roster references,
// and every OwnerPlayerUId occurrence for the swap.
func planLevelPatches(data []byte, swap swapper, oldInst, newInst GUID) (patches []patch, stats levelStats, err error) {
	defer catchWalk(&err)

	// Players who already own structures tell us where the builder field
	// sits, so the raw-blob patch below never guesses at an offset.
	var playerUIDs []GUID
	if list, e := listPlayers(data); e == nil {
		for _, p := range list {
			if g, e := ParseGUID(p.UID); e == nil {
				playerUIDs = append(playerUIDs, g)
			}
		}
	}

	w := &walker{data: data}
	w.skipGvasHeader()

	charDone, groupsDone := false, false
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
		for !(charDone && groupsDone) {
			n, t, ok := w.nextProp()
			if !ok {
				break
			}
			switch {
			case n == "CharacterSaveParameterMap" && t == "MapProperty":
				p, err2 := scanCharacterMap(w, swap, oldInst, newInst)
				if err2 != nil {
					return nil, stats, err2
				}
				patches = append(patches, p...)
				stats.charKeys = len(p)
				charDone = true
			case n == "GroupSaveDataMap" && t == "MapProperty":
				p, err2 := scanGroupMap(w, swap, oldInst, newInst)
				if err2 != nil {
					return nil, stats, err2
				}
				patches = append(patches, p...)
				stats.guildRefs = len(p)
				groupsDone = true
			default:
				w.skipValue(t)
			}
		}
		break
	}
	if !charDone {
		return nil, stats, fmt.Errorf("월드에서 캐릭터 맵(CharacterSaveParameterMap)을 찾지 못했습니다")
	}
	if !groupsDone {
		return nil, stats, fmt.Errorf("월드에서 길드 데이터(GroupSaveDataMap)를 찾지 못했습니다")
	}

	owners := ownerUIDPatches(data, swap)
	stats.owners = len(owners)
	patches = append(patches, owners...)

	// Structures record their builder inside raw blobs, which the property
	// scan above cannot see. Without this the base still belongs to the old
	// id: storage boxes show an empty owner name and refuse to open.
	built, offset, err := planMapObjectPatches(data, swap, playerUIDs)
	if err != nil {
		return nil, stats, fmt.Errorf("건물 소유권 분석 실패: %w", err)
	}
	stats.built = len(built)
	stats.builtOffset = offset
	return append(patches, built...), stats, nil
}

// scanCharacterMap walks CharacterSaveParameterMap (struct keys holding
// PlayerUId + InstanceId) and swaps the key ids of the two characters.
// Pal entries also carry a PlayerUId in their keys, but reference tools leave
// those untouched — pal ownership lives in OwnerPlayerUId, handled elsewhere.
func scanCharacterMap(w *walker, swap swapper, oldInst, newInst GUID) ([]patch, error) {
	keyType, valueType, count := w.mapHeader()
	if keyType != "StructProperty" || valueType != "StructProperty" {
		return nil, fmt.Errorf("CharacterSaveParameterMap: 예상 밖의 타입 %s/%s", keyType, valueType)
	}
	var patches []patch
	foundOld := false
	for i := 0; i < count; i++ {
		uidOff, instOff := -1, -1
		for {
			n, t, ok := w.nextProp()
			if !ok {
				break
			}
			switch {
			case n == "PlayerUId" && t == "StructProperty":
				uidOff = w.structGuidOff(n)
			case n == "InstanceId" && t == "StructProperty":
				instOff = w.structGuidOff(n)
			default:
				w.skipValue(t)
			}
		}
		w.skipStructBody() // entry value
		if uidOff < 0 || instOff < 0 {
			continue
		}
		inst := w.data[instOff : instOff+16]
		if bytes.Equal(inst, oldInst[:]) {
			patches = append(patches, patch{uidOff, swap.b})
			foundOld = true
		} else if newInst != (GUID{}) && bytes.Equal(inst, newInst[:]) {
			patches = append(patches, patch{uidOff, swap.a})
		}
	}
	if !foundOld {
		return nil, fmt.Errorf("캐릭터 맵 %d건 중 기존 캐릭터(인스턴스 %s)를 찾지 못했습니다", count, oldInst.Hex())
	}
	return patches, nil
}

// scanGroupMap walks GroupSaveDataMap (guid keys, struct values whose RawData
// bytes hold the roster) and swaps roster references in every guild.
func scanGroupMap(w *walker, swap swapper, oldInst, newInst GUID) ([]patch, error) {
	// On disk the key type reads "StructProperty"; palworld-save-tools' type
	// hints resolve that struct to a bare Guid (16 raw bytes, no header).
	keyType, valueType, count := w.mapHeader()
	if keyType != "StructProperty" || valueType != "StructProperty" {
		return nil, fmt.Errorf("GroupSaveDataMap: 예상 밖의 타입 %s/%s", keyType, valueType)
	}
	var patches []patch
	for i := 0; i < count; i++ {
		w.skip(16) // key guid
		groupType := ""
		rawStart, rawLen := -1, 0
		for {
			n, t, ok := w.nextProp()
			if !ok {
				break
			}
			switch {
			case n == "GroupType" && t == "EnumProperty":
				w.u64() // size
				w.fstring()
				w.optionalGuid()
				groupType = w.fstring()
			case n == "RawData" && t == "ArrayProperty":
				w.u64() // size
				if at := w.fstring(); at != "ByteProperty" {
					return nil, fmt.Errorf("GroupSaveDataMap RawData: 예상 밖의 배열 타입 %s", at)
				}
				w.optionalGuid()
				rawLen = int(w.u32())
				rawStart = w.off
				w.skip(rawLen)
			default:
				w.skipValue(t)
			}
		}
		if groupType == "EPalGroupType::Guild" && rawStart >= 0 {
			p, err := planGuildRawPatches(w.data, rawStart, rawLen, swap, oldInst, newInst)
			if err != nil {
				return nil, err
			}
			patches = append(patches, p...)
		}
	}
	return patches, nil
}

// planGuildRawPatches parses one guild's RawData blob and swaps roster
// references. The layout mirrors PalworldSaveTools' 1.0-era group parser:
// after the guild header there are two tail variants with no version flag —
// v2 (2026-07 update: chest roles, per-player role, permission table) and the
// older v1 — told apart by which one lands exactly on the blob's end.
func planGuildRawPatches(data []byte, start, length int, swap swapper, oldInst, newInst GUID) (patches []patch, err error) {
	defer catchWalk(&err)
	w := &walker{data: data[:start+length], off: start}
	end := start + length

	swapAt := func(off int) {
		if next, ok := swap.other(w.data[off : off+16]); ok {
			patches = append(patches, patch{off, next})
		}
	}

	w.skip(16)  // group_id
	w.fstring() // group_name
	handles := int(w.u32())
	for i := 0; i < handles; i++ {
		guidOff := w.guidOff()
		instOff := w.guidOff()
		inst := w.data[instOff : instOff+16]
		if bytes.Equal(inst, oldInst[:]) {
			patches = append(patches, patch{guidOff, swap.b})
		} else if newInst != (GUID{}) && bytes.Equal(inst, newInst[:]) {
			patches = append(patches, patch{guidOff, swap.a})
		}
	}
	w.byte()                  // org_type
	w.skip(4)                 // leading bytes
	w.skip(int(w.u32()) * 16) // base_ids
	w.i32()                   // unknown_1
	w.i32()                   // base_camp_level
	w.skip(int(w.u32()) * 16) // base camp points
	w.fstring()               // guild_name
	swapAt(w.guidOff())       // last_guild_name_modifier_player_uid
	markers := int(w.u32())   // guild map markers, 60 bytes each
	for i := 0; i < markers; i++ {
		w.skip(16 + 24 + 4) // marker_id, icon vector (3 doubles), icon_type
		swapAt(w.guidOff()) // owner_player_uid
	}

	for _, v2 := range []bool{true, false} {
		tail, ok := planGuildTail(w.data, w.off, end, v2, swap)
		if ok {
			return append(patches, tail...), nil
		}
	}
	return nil, fmt.Errorf("길드 데이터 꼬리 구조를 해석하지 못했습니다(크기 %d) — 게임 업데이트로 구조가 바뀐 듯합니다", length)
}

// planGuildTail attempts one tail variant from off; ok only when the parse
// consumes the blob exactly.
func planGuildTail(data []byte, off, end int, v2 bool, swap swapper) (patches []patch, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, isWalk := r.(walkError); isWalk {
				patches, ok = nil, false
				return
			}
			panic(r)
		}
	}()
	w := &walker{data: data[:end], off: off}
	swapAt := func(off int) {
		if next, ok := swap.other(w.data[off : off+16]); ok {
			patches = append(patches, patch{off, next})
		}
	}

	if v2 {
		w.skip(int(w.u32())) // guild chest allowed roles (bytes)
		w.i32()              // unknown
	}
	swapAt(w.guidOff()) // admin_player_uid
	players := int(w.u32())
	for i := 0; i < players; i++ {
		swapAt(w.guidOff()) // player_uid
		w.i64()             // last_online
		w.fstring()         // player_name
		if v2 {
			w.byte() // guild role
		}
	}
	if v2 {
		rolePerms := int(w.u32())
		for i := 0; i < rolePerms; i++ {
			w.byte()             // role
			w.skip(int(w.u32())) // permission bytes
		}
	}
	w.skip(4) // trailing bytes
	return patches, w.off == end
}

// ownerUIDPatches swaps the value of every serialized "OwnerPlayerUId" Guid
// property in data. Pal ownership is stored this way inside character
// entries' nested raw blobs — which are themselves GVAS-encoded, so the
// property's full 72-byte header (name, type, size=16, "Guid", zero struct
// id, no optional guid) is deterministic and a byte scan cannot match
// anything else.
func ownerUIDPatches(data []byte, swap swapper) []patch {
	prefix := ownerUIDPrefix()
	var patches []patch
	for off := 0; ; {
		i := bytes.Index(data[off:], prefix)
		if i < 0 {
			break
		}
		valOff := off + i + len(prefix)
		if valOff+16 > len(data) {
			break
		}
		if next, ok := swap.other(data[valOff : valOff+16]); ok {
			patches = append(patches, patch{valOff, next})
		}
		off = valOff
	}
	return patches
}

func ownerUIDPrefix() []byte {
	var b []byte
	appendFString := func(s string) {
		b = append(b, byte(len(s)+1), 0, 0, 0)
		b = append(b, s...)
		b = append(b, 0)
	}
	appendFString("OwnerPlayerUId")
	appendFString("StructProperty")
	b = append(b, 16, 0, 0, 0, 0, 0, 0, 0) // value size (u64)
	appendFString("Guid")
	b = append(b, make([]byte, 16)...) // struct id, always zero
	b = append(b, 0)                   // optional guid flag
	return b
}
