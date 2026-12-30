package files

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
)

// Wire messages for file transfer (sent inside SecureConn frames).

const (
	TypeData byte = 0x01 // binary data chunk (hot path)
)

type SearchReq struct {
	Query string `json:"query"`
	Kind  string `json:"kind,omitempty"` // image, audio, video, doc, archive; empty means every type
}

type SearchResp struct {
	Files []FileMeta `json:"files"`
}

type GetReq struct {
	Name   string `json:"name"`
	Hash   string `json:"hash,omitempty"` // selects one file when several share the name
	Offset int64  `json:"offset"`
	Length int64  `json:"length"` // 0 = to EOF
}

// EncodeBinaryData creates a compact binary frame for file data:
// [1 byte type=0x01][8 byte offset][4 byte nameLen][name][4 byte dataLen][data][1 byte eof]
func EncodeBinaryData(name string, offset int64, data []byte, eof bool) []byte {
	nameB := []byte(name)
	buf := make([]byte, 1+8+4+len(nameB)+4+len(data)+1)
	buf[0] = TypeData
	binary.BigEndian.PutUint64(buf[1:9], uint64(offset))
	binary.BigEndian.PutUint32(buf[9:13], uint32(len(nameB)))
	copy(buf[13:], nameB)
	off := 13 + len(nameB)
	binary.BigEndian.PutUint32(buf[off:off+4], uint32(len(data)))
	copy(buf[off+4:], data)
	if eof {
		buf[len(buf)-1] = 1
	}
	return buf
}

// DecodeBinaryData parses a binary data frame. Returns false if not a data frame.
func DecodeBinaryData(raw []byte) (name string, offset int64, data []byte, eof bool, ok bool) {
	if len(raw) < 1 || raw[0] != TypeData {
		return "", 0, nil, false, false
	}
	if len(raw) < 1+8+4 {
		return "", 0, nil, false, false
	}
	offset = int64(binary.BigEndian.Uint64(raw[1:9]))
	nameLen := int(binary.BigEndian.Uint32(raw[9:13]))
	if len(raw) < 13+nameLen+4+1 {
		return "", 0, nil, false, false
	}
	name = string(raw[13 : 13+nameLen])
	off := 13 + nameLen
	dataLen := int(binary.BigEndian.Uint32(raw[off : off+4]))
	off += 4
	if len(raw) < off+dataLen+1 {
		return "", 0, nil, false, false
	}
	data = raw[off : off+dataLen]
	eof = raw[off+dataLen] == 1
	return name, offset, data, eof, true
}

func Encode(typ string, v any) ([]byte, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return []byte(fmt.Sprintf("%s %s", typ, payload)), nil
}

func Decode(raw []byte) (typ string, payload []byte, err error) {
	s := string(raw)
	for i, c := range s {
		if c == ' ' {
			return s[:i], []byte(s[i+1:]), nil
		}
	}
	return "", nil, fmt.Errorf("no type")
}
