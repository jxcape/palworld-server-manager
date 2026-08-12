package sav

import (
	"encoding/binary"
	"fmt"
)

// walker is a positional reader over raw GVAS bytes. It never copies: patch
// targets are reported as absolute offsets so edits happen in place, and all
// edits are same-length (16-byte GUID swaps), so no sizes ever change.
//
// Parse errors surface via panic(walkError{...}) and are converted back to
// ordinary errors at the exported boundaries — GVAS is deeply nested and
// threading an error through every helper would drown the traversal logic.
type walker struct {
	data []byte
	off  int
}

type walkError struct{ err error }

func (w *walker) fail(format string, args ...any) {
	panic(walkError{fmt.Errorf(format+" (offset %d)", append(args, w.off)...)})
}

func catchWalk(err *error) {
	if r := recover(); r != nil {
		if we, ok := r.(walkError); ok {
			*err = we.err
			return
		}
		panic(r)
	}
}

func (w *walker) need(n int) {
	if w.off+n > len(w.data) {
		w.fail("truncated: need %d bytes", n)
	}
}

func (w *walker) skip(n int)   { w.need(n); w.off += n }
func (w *walker) byte() byte   { w.need(1); b := w.data[w.off]; w.off++; return b }
func (w *walker) u16() uint16  { w.need(2); v := binary.LittleEndian.Uint16(w.data[w.off:]); w.off += 2; return v }
func (w *walker) u32() uint32  { w.need(4); v := binary.LittleEndian.Uint32(w.data[w.off:]); w.off += 4; return v }
func (w *walker) u64() uint64  { w.need(8); v := binary.LittleEndian.Uint64(w.data[w.off:]); w.off += 8; return v }
func (w *walker) i32() int32   { return int32(w.u32()) }
func (w *walker) i64() int64   { return int64(w.u64()) }

// guidOff consumes 16 GUID bytes and returns their absolute offset.
func (w *walker) guidOff() int {
	off := w.off
	w.skip(16)
	return off
}

func (w *walker) guid() GUID {
	off := w.guidOff()
	var g GUID
	copy(g[:], w.data[off:off+16])
	return g
}

// optionalGuid consumes the 1-byte presence flag (plus 16 bytes when set).
func (w *walker) optionalGuid() {
	if w.byte() != 0 {
		w.skip(16)
	}
}

// fstring reads a UE FString: i32 length prefix (negative = UTF-16),
// including the null terminator.
func (w *walker) fstring() string {
	n := w.i32()
	switch {
	case n == 0:
		return ""
	case n > 0:
		if n > 1<<20 {
			w.fail("implausible string length %d", n)
		}
		w.need(int(n))
		s := string(w.data[w.off : w.off+int(n)-1]) // drop null terminator
		w.off += int(n)
		return s
	default:
		n = -n
		if n > 1<<20 {
			w.fail("implausible utf16 string length %d", n)
		}
		w.need(int(n) * 2)
		raw := w.data[w.off : w.off+int(n)*2-2]
		w.off += int(n) * 2
		runes := make([]rune, 0, n)
		for i := 0; i+1 < len(raw); i += 2 {
			runes = append(runes, rune(binary.LittleEndian.Uint16(raw[i:])))
		}
		return string(runes)
	}
}

// skipGvasHeader validates the magic and skips to the root property list.
func (w *walker) skipGvasHeader() {
	if w.u32() != 0x53415647 { // "GVAS"
		w.fail("not a GVAS file")
	}
	if v := w.u32(); v != 3 {
		w.fail("unexpected save game version %d", v)
	}
	w.skip(8)      // package file versions (UE4, UE5)
	w.skip(2 + 2 + 2 + 4)
	w.fstring()    // engine branch
	if v := w.u32(); v != 3 {
		w.fail("unexpected custom version format %d", v)
	}
	n := w.u32() // custom versions: guid + i32 each
	w.skip(int(n) * 20)
	w.fstring() // save game class name
}

// nextProp reads the next property's name and type in a property list.
// Returns ok=false at the "None" terminator. The caller must then either
// consume the property body itself or call skipValue(typ).
func (w *walker) nextProp() (name, typ string, ok bool) {
	name = w.fstring()
	if name == "None" {
		return "", "", false
	}
	return name, w.fstring(), true
}

// skipValue consumes a property body (header extras + value) generically.
// The u64 size covers the value only, never the extras or the optional-guid
// flag, mirroring palworld-save-tools' reader.
func (w *walker) skipValue(typ string) {
	size := int(w.u64())
	switch typ {
	case "StructProperty":
		w.fstring() // struct type
		w.skip(16)  // struct id
		w.optionalGuid()
	case "ArrayProperty", "SetProperty":
		w.fstring() // element type
		w.optionalGuid()
	case "MapProperty":
		w.fstring() // key type
		w.fstring() // value type
		w.optionalGuid()
	case "EnumProperty", "ByteProperty":
		w.fstring() // enum type
		w.optionalGuid()
	case "BoolProperty":
		w.skip(1) // value lives in the header
		w.optionalGuid()
	default:
		w.optionalGuid()
	}
	w.skip(size)
}

// enterStruct consumes a StructProperty header and positions the walker at
// its body (a nested property list for non-atomic structs), returning the
// struct type name.
func (w *walker) enterStruct() string {
	st, _ := w.enterStructAt()
	return st
}

// enterStructAt is enterStruct that also reports where the struct's size
// field lives, which an edit changing a nested value's length must fix up.
func (w *walker) enterStructAt() (string, int) {
	sizeOff := w.off
	w.u64() // size
	st := w.fstring()
	w.skip(16)
	w.optionalGuid()
	return st, sizeOff
}

// structGuidOff consumes a StructProperty that must be a Guid leaf and
// returns the offset of its 16 value bytes.
func (w *walker) structGuidOff(name string) int {
	if st := w.enterStruct(); st != "Guid" {
		w.fail("property %s: expected Guid struct, got %q", name, st)
	}
	return w.guidOff()
}

// mapHeader consumes a MapProperty header and returns key/value type names
// and the entry count.
func (w *walker) mapHeader() (keyType, valueType string, count int) {
	w.u64() // size
	keyType = w.fstring()
	valueType = w.fstring()
	w.optionalGuid()
	w.u32() // "removed" count, always 0 in practice
	return keyType, valueType, int(w.u32())
}

// skipStructBody consumes a nested property list until its None terminator.
func (w *walker) skipStructBody() {
	for {
		name, typ, ok := w.nextProp()
		_ = name
		if !ok {
			return
		}
		w.skipValue(typ)
	}
}
