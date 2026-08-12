package sav

import (
	"encoding/binary"
	"fmt"
	"os"
)

// A world carries its own copy of the game settings in WorldOption.sav, and
// while that file exists the server prefers it over PalWorldSettings.ini —
// so a world imported from co-op ignores the panel's settings entirely.
// Deleting the file would hand every gameplay rate back to the ini (changing
// how the world plays), so instead we edit single values in place. Only
// same-length edits are possible: a bool is one byte, an int four.

// WorldOptionBool reads a BoolProperty from a world's settings.
func WorldOptionBool(path, name string) (bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	f, err := Read(raw)
	if err != nil {
		return false, err
	}
	off, err := findWorldOptionBool(f.Data, name)
	if err != nil {
		return false, err
	}
	return f.Data[off] != 0, nil
}

// SetWorldOptionBool flips a BoolProperty in a world's settings and rewrites
// the file. Reports whether anything changed.
func SetWorldOptionBool(path, name string, value bool) (bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	f, err := Read(raw)
	if err != nil {
		return false, err
	}
	off, err := findWorldOptionBool(f.Data, name)
	if err != nil {
		return false, err
	}
	want := byte(0)
	if value {
		want = 1
	}
	if f.Data[off] == want {
		return false, nil
	}
	f.Data[off] = want
	if err := os.WriteFile(path, f.WritePlZ(), 0o644); err != nil {
		return false, err
	}
	return true, nil
}

// SetWorldOptionString rewrites a StrProperty in a world's settings. Unlike
// a bool, this changes the file's length, so the size fields of the property
// and of every struct containing it are corrected too — otherwise the game
// reads past the end of one field into the next and the save is ruined.
func SetWorldOptionString(path, name, value string) (bool, error) {
	for _, r := range value {
		if r > 0x7e || r < 0x20 {
			return false, fmt.Errorf("%s 값은 ASCII 문자만 지원합니다", name)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	f, err := Read(raw)
	if err != nil {
		return false, err
	}
	loc, err := findWorldOptionString(f.Data, name)
	if err != nil {
		return false, err
	}
	if loc.current == value {
		return false, nil
	}

	encoded := encodeFString(value)
	delta := len(encoded) - loc.length
	out := make([]byte, 0, len(f.Data)+delta)
	out = append(out, f.Data[:loc.start]...)
	out = append(out, encoded...)
	out = append(out, f.Data[loc.start+loc.length:]...)

	// Every recorded size field precedes the edit, so the offsets still hold.
	for _, sizeOff := range loc.sizeFields {
		v := binary.LittleEndian.Uint64(out[sizeOff:])
		binary.LittleEndian.PutUint64(out[sizeOff:], uint64(int64(v)+int64(delta)))
	}
	f.Data = out

	// Re-read the result before overwriting the file: a bad size fix would
	// otherwise only surface when the game refuses to load the world.
	check, err := findWorldOptionString(f.Data, name)
	if err != nil {
		return false, fmt.Errorf("수정 후 검증 실패(파일을 쓰지 않았습니다): %w", err)
	}
	if check.current != value {
		return false, fmt.Errorf("수정 후 값이 %q로 읽힙니다(파일을 쓰지 않았습니다)", check.current)
	}
	if err := os.WriteFile(path, f.WritePlZ(), 0o644); err != nil {
		return false, err
	}
	return true, nil
}

// WorldOptionString reads a StrProperty from a world's settings.
func WorldOptionString(path, name string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	f, err := Read(raw)
	if err != nil {
		return "", err
	}
	loc, err := findWorldOptionString(f.Data, name)
	if err != nil {
		return "", err
	}
	return loc.current, nil
}

// strLoc locates a StrProperty value and the size fields covering it.
type strLoc struct {
	start      int   // first byte of the encoded string
	length     int   // its encoded length
	current    string
	sizeFields []int // offsets of u64 sizes to adjust when the length changes
}

func encodeFString(s string) []byte {
	if s == "" {
		return []byte{0, 0, 0, 0}
	}
	out := make([]byte, 4, 5+len(s))
	binary.LittleEndian.PutUint32(out, uint32(len(s)+1))
	out = append(out, s...)
	return append(out, 0)
}

func findWorldOptionString(data []byte, name string) (loc strLoc, err error) {
	defer catchWalk(&err)
	w := &walker{data: data}
	w.skipGvasHeader()

	settings, sizes, ok := findOptionSettingsWithSizes(w)
	if !ok {
		return loc, fmt.Errorf("WorldOption에서 설정 구조를 찾지 못했습니다")
	}
	w.off = settings
	for {
		n, t, ok := w.nextProp()
		if !ok {
			return loc, fmt.Errorf("WorldOption에 %s 설정이 없습니다", name)
		}
		if n != name {
			w.skipValue(t)
			continue
		}
		if t != "StrProperty" {
			return loc, fmt.Errorf("%s는 StrProperty가 아니라 %s입니다", name, t)
		}
		propSize := w.off
		w.u64()
		w.optionalGuid()
		start := w.off
		cur := w.fstring()
		return strLoc{
			start:      start,
			length:     w.off - start,
			current:    cur,
			sizeFields: append(sizes, propSize),
		}, nil
	}
}

// findOptionSettingsWithSizes is findOptionSettings that also collects the
// size fields of the structs it descends into.
func findOptionSettingsWithSizes(w *walker) (int, []int, bool) {
	for {
		n, t, ok := w.nextProp()
		if !ok {
			return 0, nil, false
		}
		if t != "StructProperty" || (n != "OptionWorldData" && n != "SaveData") {
			w.skipValue(t)
			continue
		}
		_, outer := w.enterStructAt()
		for {
			n2, t2, ok := w.nextProp()
			if !ok {
				return 0, nil, false
			}
			if n2 == "Settings" && t2 == "StructProperty" {
				_, inner := w.enterStructAt()
				return w.off, []int{outer, inner}, true
			}
			w.skipValue(t2)
		}
	}
}

// findWorldOptionBool returns the offset of a named BoolProperty's value byte
// inside the settings struct. The walk is structural rather than a byte
// search so a name appearing in unrelated data cannot be hit by accident.
func findWorldOptionBool(data []byte, name string) (off int, err error) {
	defer catchWalk(&err)
	w := &walker{data: data}
	w.skipGvasHeader()

	settings, ok := findOptionSettings(w)
	if !ok {
		return 0, fmt.Errorf("WorldOption에서 설정 구조를 찾지 못했습니다")
	}
	w.off = settings
	for {
		n, t, ok := w.nextProp()
		if !ok {
			return 0, fmt.Errorf("WorldOption에 %s 설정이 없습니다", name)
		}
		if n != name {
			w.skipValue(t)
			continue
		}
		if t != "BoolProperty" {
			return 0, fmt.Errorf("%s는 BoolProperty가 아니라 %s입니다", name, t)
		}
		w.u64() // size, always 0 for bools: the value lives in the header
		return w.off, nil
	}
}

// findOptionSettings positions past the header of the settings property list
// (OptionWorldData.Settings), returning its offset.
func findOptionSettings(w *walker) (int, bool) {
	for {
		n, t, ok := w.nextProp()
		if !ok {
			return 0, false
		}
		if t != "StructProperty" {
			w.skipValue(t)
			continue
		}
		if n != "OptionWorldData" && n != "SaveData" {
			w.skipValue(t)
			continue
		}
		w.enterStruct()
		for {
			n2, t2, ok := w.nextProp()
			if !ok {
				return 0, false
			}
			if n2 == "Settings" && t2 == "StructProperty" {
				w.enterStruct()
				return w.off, true
			}
			w.skipValue(t2)
		}
	}
}
