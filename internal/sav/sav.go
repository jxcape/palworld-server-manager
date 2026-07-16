// Package sav reads and writes Palworld's compressed .sav container and
// performs targeted, same-length edits on the GVAS data inside — enough to
// rebind a co-op host character to a dedicated-server player id without a
// full save-format implementation.
//
// Container format (12-byte header + payload):
//
//	0..3  uncompressed length (LE)
//	4..7  compressed length   (LE)
//	8..10 magic: "PlZ" (zlib, pre-1.0) or "PlM" (Oodle, 1.0+)
//	11    save type: 0x31 (single pass) or 0x32 (double zlib)
//
// Reading handles both magics (PlM via the open-source ooz decompressor).
// Writing always emits PlZ: every Palworld build still loads the legacy
// container and silently re-saves it in its own current format.
package sav

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/oriath-net/gooz"
)

const headerLen = 12

// File is a decompressed save plus the metadata needed to write it back.
type File struct {
	Data     []byte // raw GVAS bytes, mutated in place by patch operations
	SaveType byte
}

// Read decompresses a .sav container.
func Read(raw []byte) (*File, error) {
	if len(raw) < headerLen {
		return nil, fmt.Errorf("save too short (%d bytes)", len(raw))
	}
	uncompressedLen := int(binary.LittleEndian.Uint32(raw[0:4]))
	compressedLen := int(binary.LittleEndian.Uint32(raw[4:8]))
	magic := string(raw[8:11])
	saveType := raw[11]
	body := raw[headerLen:]

	if saveType != 0x31 && saveType != 0x32 {
		return nil, fmt.Errorf("unhandled save type 0x%x", saveType)
	}

	var data []byte
	switch magic {
	case "PlZ":
		if saveType == 0x31 && compressedLen != len(body) {
			return nil, fmt.Errorf("PlZ length mismatch: header says %d, have %d", compressedLen, len(body))
		}
		out, err := zlibDecompress(body)
		if err != nil {
			return nil, err
		}
		if saveType == 0x32 {
			if compressedLen != len(out) {
				return nil, fmt.Errorf("PlZ inner length mismatch: header says %d, got %d", compressedLen, len(out))
			}
			if out, err = zlibDecompress(out); err != nil {
				return nil, err
			}
		}
		data = out
	case "PlM":
		if compressedLen > len(body) {
			return nil, fmt.Errorf("PlM length mismatch: header says %d, have %d", compressedLen, len(body))
		}
		data = make([]byte, uncompressedLen)
		n, err := gooz.Decompress(body[:compressedLen], data)
		if err != nil {
			return nil, fmt.Errorf("oodle decompress: %w", err)
		}
		data = data[:n]
	default:
		return nil, fmt.Errorf("not a Palworld save: magic %q", magic)
	}

	if len(data) != uncompressedLen {
		return nil, fmt.Errorf("uncompressed length mismatch: header says %d, got %d", uncompressedLen, len(data))
	}
	return &File{Data: data, SaveType: saveType}, nil
}

// WritePlZ encodes the file as a legacy zlib container.
func (f *File) WritePlZ() []byte {
	compressed := zlibCompress(f.Data)
	compressedLen := len(compressed)
	if f.SaveType == 0x32 {
		compressed = zlibCompress(compressed)
	}
	out := make([]byte, 0, headerLen+len(compressed))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(f.Data)))
	out = binary.LittleEndian.AppendUint32(out, uint32(compressedLen))
	out = append(out, 'P', 'l', 'Z', f.SaveType)
	return append(out, compressed...)
}

func zlibDecompress(b []byte) ([]byte, error) {
	r, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

func zlibCompress(b []byte) []byte {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	_, _ = w.Write(b)
	_ = w.Close()
	return buf.Bytes()
}
