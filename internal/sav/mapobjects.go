package sav

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// indexFrom finds sep in data at or after off, returning an absolute index.
func indexFrom(data, sep []byte, off int) int {
	i := bytes.Index(data[off:], sep)
	if i < 0 {
		return -1
	}
	return off + i
}

// MapObjectBlob is one raw byte payload belonging to a map object (a built
// structure). Palworld stores a structure's builder/owner inside these blobs
// rather than as GVAS properties, and the layout changed enough in 1.0 that
// even the reference Python tools disable parsing them — so rather than
// assume field offsets, callers locate ids by matching known player ids.
type MapObjectBlob struct {
	Prop  string // which RawData this is (Model, ConcreteModel, ...)
	Start int    // absolute offset of the blob in the level data
	Len   int
}

// ScanMapObjectBlobs returns every raw blob under MapObjectSaveData.
func ScanMapObjectBlobs(levelData []byte) (blobs []MapObjectBlob, err error) {
	defer catchWalk(&err)
	w := &walker{data: levelData}
	w.skipGvasHeader()

	for {
		n, typ, ok := w.nextProp()
		if !ok {
			return nil, fmt.Errorf("월드에서 worldSaveData를 찾지 못했습니다")
		}
		if n != "worldSaveData" || typ != "StructProperty" {
			w.skipValue(typ)
			continue
		}
		w.enterStruct()
		break
	}
	for {
		n, t, ok := w.nextProp()
		if !ok {
			return blobs, nil
		}
		if n != "MapObjectSaveData" || t != "ArrayProperty" {
			w.skipValue(t)
			continue
		}
		return scanArrayOfStructBlobs(w)
	}
}

// scanArrayOfStructBlobs walks an array of structs, collecting every nested
// RawData byte array it can reach.
func scanArrayOfStructBlobs(w *walker) ([]MapObjectBlob, error) {
	w.u64() // property size
	if et := w.fstring(); et != "StructProperty" {
		return nil, fmt.Errorf("MapObjectSaveData: 예상 밖의 배열 타입 %s", et)
	}
	w.optionalGuid()
	count := int(w.u32())
	w.fstring() // prop name
	w.fstring() // prop type
	w.u64()     // inner size
	w.fstring() // struct type
	w.skip(16)  // struct id
	w.skip(1)

	var blobs []MapObjectBlob
	for i := 0; i < count; i++ {
		blobs = append(blobs, collectRawData(w, "")...)
	}
	return blobs, nil
}

// collectRawData consumes one property list, descending into structs and
// recording every RawData byte array.
func collectRawData(w *walker, path string) []MapObjectBlob {
	var blobs []MapObjectBlob
	for {
		n, t, ok := w.nextProp()
		if !ok {
			return blobs
		}
		switch {
		case n == "RawData" && t == "ArrayProperty":
			w.u64()
			if at := w.fstring(); at != "ByteProperty" {
				w.fail("RawData: 예상 밖의 배열 타입 %s", at)
			}
			w.optionalGuid()
			blobLen := int(w.u32())
			blobs = append(blobs, MapObjectBlob{Prop: path, Start: w.off, Len: blobLen})
			w.skip(blobLen)
		case t == "StructProperty":
			st := w.enterStruct()
			switch st {
			case "Vector", "Quat", "LinearColor", "DateTime", "Guid":
				// atomic structs the generic skipper already handled
				w.fail("unexpected atomic struct %s in map object", st)
			default:
				blobs = append(blobs, collectRawData(w, path+"."+n)...)
			}
		default:
			w.skipValue(t)
		}
	}
}

// buildOwnerOffset is where a built structure records the player who built
// it, inside its Model.RawData blob. It matches palworld-save-tools'
// map_model layout (four guids, hp, transform, three guids), but we verify it
// against players who actually own structures rather than trusting it blind.
const buildOwnerOffset = 200

// deriveBuildOwnerOffset finds the offset at which known player ids appear
// inside map-object blobs. Returns the dominant offset and how many
// structures confirmed it. A world where nobody else has built anything
// yields (buildOwnerOffset, 0) — the documented default.
func deriveBuildOwnerOffset(levelData []byte, blobs []MapObjectBlob, players []GUID) (int, int) {
	votes := map[int]int{}
	for _, p := range players {
		for off, n := range FindGUIDInBlobs(levelData, blobs, p) {
			votes[off] += n
		}
	}
	best, bestN := buildOwnerOffset, 0
	for off, n := range votes {
		if n > bestN {
			best, bestN = off, n
		}
	}
	return best, bestN
}

// planMapObjectPatches rebinds structures built by one side of the swap to
// the other. Only the verified owner field is touched: the old co-op host id
// is mostly zero bytes and matching it anywhere else in a blob would corrupt
// unrelated fields.
func planMapObjectPatches(levelData []byte, swap swapper, players []GUID) (patches []patch, offset int, err error) {
	blobs, err := ScanMapObjectBlobs(levelData)
	if err != nil {
		return nil, 0, err
	}
	offset, _ = deriveBuildOwnerOffset(levelData, blobs, players)
	for _, b := range blobs {
		at := b.Start + offset
		if offset+16 > b.Len || at+16 > len(levelData) {
			continue
		}
		if next, ok := swap.other(levelData[at : at+16]); ok {
			patches = append(patches, patch{at, next})
		}
	}
	return patches, offset, nil
}

// CountStaleBuildings reports how many structures in a compressed Level.sav
// are still owned by oldHex, so the panel can offer a repair without writing
// anything.
func CountStaleBuildings(levelRaw []byte, oldHex string) (int, error) {
	oldG, err := ParseGUID(oldHex)
	if err != nil {
		return 0, err
	}
	f, err := Read(levelRaw)
	if err != nil {
		return 0, err
	}
	blobs, err := ScanMapObjectBlobs(f.Data)
	if err != nil {
		return 0, err
	}
	var players []GUID
	if list, e := listPlayers(f.Data); e == nil {
		for _, p := range list {
			if g, e := ParseGUID(p.UID); e == nil {
				players = append(players, g)
			}
		}
	}
	offset, _ := deriveBuildOwnerOffset(f.Data, blobs, players)
	n := 0
	for _, b := range blobs {
		at := b.Start + offset
		if offset+16 > b.Len || at+16 > len(f.Data) {
			continue
		}
		if bytes.Equal(f.Data[at:at+16], oldG[:]) {
			n++
		}
	}
	return n, nil
}

// RebindBuildings repairs a world whose character was already rebound but
// whose structures still name the old player — the symptom is a storage box
// titled "'s storage" with an empty owner name. It rewrites only the verified
// builder field, one direction (oldHex -> newHex), so it is safe to run on a
// world that is otherwise already correct.
func RebindBuildings(worldDir, oldHex, newHex string, log io.Writer) (int, error) {
	oldG, err := ParseGUID(oldHex)
	if err != nil {
		return 0, err
	}
	newG, err := ParseGUID(newHex)
	if err != nil {
		return 0, err
	}
	levelPath := filepath.Join(worldDir, "Level.sav")
	raw, err := os.ReadFile(levelPath)
	if err != nil {
		return 0, err
	}
	level, err := Read(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", levelPath, err)
	}

	var playerUIDs []GUID
	if list, e := listPlayers(level.Data); e == nil {
		for _, p := range list {
			if g, e := ParseGUID(p.UID); e == nil {
				playerUIDs = append(playerUIDs, g)
			}
		}
	}
	blobs, err := ScanMapObjectBlobs(level.Data)
	if err != nil {
		return 0, err
	}
	offset, votes := deriveBuildOwnerOffset(level.Data, blobs, playerUIDs)
	fmt.Fprintf(log, "건축자 필드 오프셋 %d (다른 플레이어 건물 %d건으로 확인)\n", offset, votes)

	var patches []patch
	for _, b := range blobs {
		at := b.Start + offset
		if offset+16 > b.Len || at+16 > len(level.Data) {
			continue
		}
		if bytes.Equal(level.Data[at:at+16], oldG[:]) {
			patches = append(patches, patch{at, newG})
		}
	}
	if len(patches) == 0 {
		fmt.Fprintln(log, "옛 ID로 된 건물이 없습니다 — 변경 없음")
		return 0, nil
	}
	if err := clearAtomicSaveState(worldDir, log); err != nil {
		return 0, err
	}
	for _, p := range patches {
		p.apply(level.Data)
	}
	if err := os.WriteFile(levelPath, level.WritePlZ(), 0o644); err != nil {
		return 0, err
	}
	fmt.Fprintf(log, "건물 %d건의 소유자를 %s -> %s 로 재연결했습니다\n", len(patches), oldG.Hex(), newG.Hex())
	return len(patches), nil
}

// FindGUIDInBlobs reports, for each blob containing the id, the offset of the
// match inside that blob — enough to learn where owner fields sit without
// knowing the full layout.
func FindGUIDInBlobs(levelData []byte, blobs []MapObjectBlob, g GUID) map[int]int {
	hits := map[int]int{}
	for _, b := range blobs {
		if b.Len <= 0 || b.Start+b.Len > len(levelData) {
			continue
		}
		if i := bytes.Index(levelData[b.Start:b.Start+b.Len], g[:]); i >= 0 {
			hits[i]++
		}
	}
	return hits
}
