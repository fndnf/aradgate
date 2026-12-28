package pvftest

import (
	"encoding/binary"
	"math/bits"
	"sort"
)

type Builder struct {
	strings [][]byte
	index   map[string]uint32
	files   map[string][]byte
	Encode  func(string) []byte
}

func (b *Builder) str(s string) uint32 {
	if b.index == nil {
		b.index = map[string]uint32{}
	}
	i, ok := b.index[s]
	if !ok {
		raw := []byte(s)
		if b.Encode != nil {
			raw = b.Encode(s)
		}
		i = uint32(len(b.strings))
		b.index[s] = i
		b.strings = append(b.strings, raw)
	}
	return i
}

type (
	Label string
	Link  struct {
		File int
		Key  string
	}
)

func (b *Builder) Script(name string, tokens ...any) {
	out := []byte{0xB0, 0xD0}
	add := func(tag byte, v uint32) { out = binary.LittleEndian.AppendUint32(append(out, tag), v) }
	for _, t := range tokens {
		switch t := t.(type) {
		case Label:
			add(0x05, b.str(string(t)))
		case string:
			add(0x07, b.str(t))
		case int:
			add(0x02, uint32(int32(t)))
		case Link:
			add(0x09, uint32(t.File))
			add(0x0A, b.str(t.Key))
		default:
			panic("pvftest: unsupported token")
		}
	}
	b.Raw(name, out)
}

func (b *Builder) Raw(name string, content []byte) {
	if b.files == nil {
		b.files = map[string][]byte{}
	}
	b.files[name] = content
}

func encrypt(data []byte, checksum uint32) []byte {
	out := make([]byte, (len(data)+3)&^3)
	copy(out, data)
	for i := 0; i < len(out); i += 4 {
		v := bits.RotateLeft32(binary.LittleEndian.Uint32(out[i:]), 6)
		binary.LittleEndian.PutUint32(out[i:], v^0x81A79011^checksum)
	}
	return out
}

func (b *Builder) Bytes() []byte {
	le := binary.LittleEndian
	table := le.AppendUint32(nil, uint32(len(b.strings)))
	offset := uint32(4 * (len(b.strings) + 1))
	for _, s := range b.strings {
		table = le.AppendUint32(table, offset)
		offset += uint32(len(s))
	}
	table = le.AppendUint32(table, offset)
	for _, s := range b.strings {
		table = append(table, s...)
	}
	files := map[string][]byte{"stringtable.bin": table}
	for name, content := range b.files {
		files[name] = content
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	var tree, data []byte
	for i, name := range names {
		checksum := 0x9E3779B9 * uint32(i+1)
		tree = le.AppendUint32(tree, uint32(i))
		tree = le.AppendUint32(tree, uint32(len(name)))
		tree = append(tree, name...)
		tree = le.AppendUint32(tree, uint32(len(files[name])))
		tree = le.AppendUint32(tree, checksum)
		tree = le.AppendUint32(tree, uint32(len(data)))
		data = append(data, encrypt(files[name], checksum)...)
	}
	const treeChecksum = 0x55667788
	enc := encrypt(tree, treeChecksum)
	const guid = "fa08bf71-4395-6a4b-a3e3-2617c9fee116"
	out := le.AppendUint32(nil, uint32(len(guid)))
	out = append(out, guid...)
	for _, v := range []uint32{48984, uint32(len(enc)), treeChecksum, uint32(len(names))} {
		out = le.AppendUint32(out, v)
	}
	return append(append(out, enc...), data...)
}

func Sample() *Builder {
	b := &Builder{}
	b.Script("equipment/equipment.lst",
		10001, "sword/test_sword.equ",
		20001, "character/swordman/avatar/hat/20001.equ",
		30001, "creature/egg_fairy.equ",
		30002, "creature/fairy.equ",
		30003, "creature/artifact_red/eye.equ")
	b.Script("equipment/sword/test_sword.equ", Label("[name]"), "無影劍-艾雷諾", Label("[rarity]"), 4,
		Label("[minimum level]"), 50, Label("[equipment type]"), "[weapon]", 10)
	b.Script("equipment/character/swordman/avatar/hat/20001.equ", Label("[name]"), "Party Hat [A Type]", Label("[equipment type]"), "[hat avatar]", 0)
	b.Script("equipment/creature/egg_fairy.equ", Label("[name]"), "精靈的蛋", Label("[equipment type]"), "[creature]", 0, Label("[output index]"), 30002)
	b.Script("equipment/creature/fairy.equ", Label("[name]"), "精靈", Label("[equipment type]"), "[creature]", 0)
	b.Script("equipment/creature/artifact_red/eye.equ", Label("[name]"), "石像怪的眼睛", Label("[equipment type]"), "[artifact red]", 17)
	b.Script("stackable/stackable.lst", 3037, "material/cube.stk", 1031, "potion.stk")
	b.Script("stackable/material/cube.stk", Label("[name]"), Link{0, "name_3037"}, Label("[rarity]"), 0, Label("[stackable type]"), "[material]", 1)
	b.Script("stackable/potion.stk", Label("[name]"), "HP 100% potion", Label("[stackable type]"), "[waste]", 0)
	b.Script("n_string.lst", 0, "Stackable/Stackable.kor.str")
	b.Raw("stackable/stackable.kor.str", []byte("name_3037>無色小晶塊\r\nname_1>x\r\n"))
	b.Script("creature/creature.lst", 10166, "fairy/fairy.cre")
	b.Script("creature/fairy/fairy.cre", Label("[name]"), "fairy species")
	return b
}
