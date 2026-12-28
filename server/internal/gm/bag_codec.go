package gm

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
)

const SlotSize = 61

const maxBlob = 1 << 20

const (
	ItemEmpty         = 0
	ItemEquipment     = 1
	ItemConsumable    = 2
	ItemMaterial      = 3
	ItemQuest         = 4
	ItemCreatureEquip = 10
)

var errBlob = errors.New("damaged container data")

type Slot [SlotSize]byte

func (s *Slot) u16(at int) uint16       { return binary.LittleEndian.Uint16(s[at:]) }
func (s *Slot) u32(at int) uint32       { return binary.LittleEndian.Uint32(s[at:]) }
func (s *Slot) putU16(at int, v uint16) { binary.LittleEndian.PutUint16(s[at:], v) }
func (s *Slot) putU32(at int, v uint32) { binary.LittleEndian.PutUint32(s[at:], v) }

const (
	offSeal         = 0
	offType         = 1
	offItemID       = 2
	offUpgrade      = 6
	offCountOrGrade = 7
	offEndurance    = 11
	offEnchant      = 13
	offAmpOption    = 17
	offAmpValue     = 18
	offAura         = 31
	offMagicSeal    = 37
	offSeperate     = 51
	magicSealSize   = 14
)

func (s *Slot) ItemID() uint32 { return s.u32(offItemID) }
func (s *Slot) Type() uint8    { return s[offType] }

// The game leaves stale bytes in some emptied slots: item ID 0 alone means empty.
func (s *Slot) Empty() bool { return s.ItemID() == 0 }

func (s *Slot) Hex() string { return hex.EncodeToString(s[:]) }

func ParseSlot(raw string) (s Slot, err error) {
	b, err := hex.DecodeString(raw)
	if err != nil || len(b) != SlotSize {
		return s, fmt.Errorf("raw_hex must be %d hexadecimal bytes", SlotSize)
	}
	copy(s[:], b)
	return s, nil
}

// DNF containers are 61-byte slots in MySQL COMPRESS() format: 4-byte LE uncompressed
// length, then zlib. Some tools write other headers (04 00 00 00), which must survive.
type Blob struct {
	Header [4]byte
	Slots  []Slot

	original []byte
	decoded  []Slot
}

func NewBlob(slots int) *Blob {
	return &Blob{Header: lengthHeader(slots), Slots: make([]Slot, slots)}
}

func lengthHeader(slots int) (h [4]byte) {
	binary.LittleEndian.PutUint32(h[:], uint32(slots*SlotSize))
	return h
}

func DecodeBlob(raw []byte) (*Blob, error) {
	if len(raw) < 6 {
		return nil, fmt.Errorf("%w: only %d bytes", errBlob, len(raw))
	}
	b := &Blob{Header: [4]byte(raw[:4]), original: raw}
	zr, err := zlib.NewReader(bytes.NewReader(raw[4:]))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errBlob, err)
	}
	defer zr.Close()
	data, err := io.ReadAll(io.LimitReader(zr, maxBlob+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errBlob, err)
	}
	if len(data) > maxBlob {
		return nil, fmt.Errorf("%w: more than %d bytes", errBlob, maxBlob)
	}
	if len(data)%SlotSize != 0 {
		return nil, fmt.Errorf("%w: %d bytes are not a whole number of %d-byte slots", errBlob, len(data), SlotSize)
	}
	b.Slots = make([]Slot, len(data)/SlotSize)
	for i := range b.Slots {
		copy(b.Slots[i][:], data[i*SlotSize:])
	}
	b.decoded = slices.Clone(b.Slots)
	return b, nil
}

func (b *Blob) Bytes() []byte {
	out := make([]byte, 0, len(b.Slots)*SlotSize)
	for i := range b.Slots {
		out = append(out, b.Slots[i][:]...)
	}
	return out
}

func (b *Blob) Changed() bool { return b.original == nil || !slices.Equal(b.Slots, b.decoded) }

func (b *Blob) Encode() []byte {
	if !b.Changed() {
		return b.original
	}
	header := b.Header
	if header == lengthHeader(len(b.decoded)) {
		header = lengthHeader(len(b.Slots))
	}
	var out bytes.Buffer
	out.Write(header[:])
	zw := zlib.NewWriter(&out)
	_, _ = zw.Write(b.Bytes())
	_ = zw.Close()
	return out.Bytes()
}
