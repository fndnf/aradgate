package pvf

import (
	"encoding/binary"
	"math"
	"strings"
)

const (
	tagInt      = 0x02
	tagFloat    = 0x04
	tagLabel    = 0x05
	tagCommand  = 0x06
	tagString   = 0x07
	tagEnd      = 0x08
	tagLinkFile = 0x09
	tagLinkKey  = 0x0A
)

type token struct {
	tag byte
	val uint32
}

func (t token) int() int64 {
	if t.tag == tagFloat {
		return int64(math.Float32frombits(t.val))
	}
	return int64(int32(t.val))
}

func parseScript(data []byte) (tokens []token, ok bool) {
	if len(data) < 2 || data[0] != 0xB0 || data[1] != 0xD0 {
		return nil, false
	}
	data = data[2:]
	tokens = make([]token, 0, len(data)/5)
	for ; len(data) >= 5; data = data[5:] {
		tokens = append(tokens, token{data[0], binary.LittleEndian.Uint32(data[1:])})
	}
	return tokens, true
}

type stringTable struct {
	raw     []byte
	offsets []byte
	count   int
	legacy  legacyDecoder
}

func parseStringTable(raw []byte) (*stringTable, error) {
	if len(raw) < 8 {
		return nil, formatError("stringtable.bin is truncated")
	}
	count := int64(binary.LittleEndian.Uint32(raw))
	if 4+4*(count+1) > int64(len(raw)) {
		return nil, formatError("stringtable.bin declares %d strings but is too short", count)
	}
	t := &stringTable{raw: raw, offsets: raw[4 : 4+4*(count+1)], count: int(count)}
	t.legacy = detectLegacy(func(yield func([]byte) bool) {
		for i := range t.count {
			if !yield(t.bytes(uint32(i))) {
				return
			}
		}
	})
	return t, nil
}

func (t *stringTable) bytes(i uint32) []byte {
	if int64(i) >= int64(t.count) {
		return nil
	}
	from := int64(binary.LittleEndian.Uint32(t.offsets[4*i:])) + 4
	to := int64(binary.LittleEndian.Uint32(t.offsets[4*i+4:])) + 4
	if from > to || to > int64(len(t.raw)) {
		return nil
	}
	return t.raw[from:to]
}

func (t *stringTable) text(i uint32) string { return t.legacy.decode(t.bytes(i)) }

type links struct {
	files map[uint32]map[string]string
}

func loadLinks(a *Archive, st *stringTable) links {
	l := links{files: map[uint32]map[string]string{}}
	raw, err := a.ReadFile("n_string.lst")
	if err != nil {
		return l
	}
	for id, name := range parseList(raw, st) {
		content, err := a.ReadFile(name)
		if err != nil {
			continue
		}
		dec := detectLegacy(func(yield func([]byte) bool) { yield(content) })
		table := map[string]string{}
		for line := range strings.Lines(dec.decode(content)) {
			if key, value, ok := strings.Cut(strings.TrimRight(line, "\r\n"), ">"); ok {
				table[strings.TrimSpace(strings.TrimPrefix(key, "\ufeff"))] = value
			}
		}
		l.files[id] = table
	}
	return l
}

func (l links) text(file uint32, key string) string { return l.files[file][key] }

func parseList(raw []byte, st *stringTable) map[uint32]string {
	tokens, _ := parseScript(raw)
	out := make(map[uint32]string, len(tokens)/2)
	for i := 0; i+1 < len(tokens); i++ {
		if tokens[i].tag != tagInt {
			continue
		}
		switch tokens[i+1].tag {
		case tagCommand, tagString, tagEnd:
			if p := st.text(tokens[i+1].val); p != "" {
				out[tokens[i].val] = p
			}
			i++
		}
	}
	return out
}
