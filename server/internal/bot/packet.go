package bot

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
)

const (
	sendHeaderSize = 13
	recvHeaderSize = 15
	maxFrameSize   = 1 << 20
)

const (
	OpHeartbeat   uint16 = 0
	OpLogin       uint16 = 1
	OpSelect      uint16 = 4
	OpChat        uint16 = 17
	OpSetPosition uint16 = 37
	OpSetArea     uint16 = 38
)

const (
	NotiHeartbeat         uint16 = 0
	NotiCipherKeys        uint16 = 1
	NotiLoggedIn          uint16 = 53
	NotiDisconnect        uint16 = 199
	NotiEntered           uint16 = 300
	NotiAntiCheatEnvelope uint16 = 561
)

const crcPolynomial = 1303941417

var crcTable = func() (t [256]uint32) {
	for i := range t {
		c := uint32(i)
		for range 8 {
			if c&1 != 0 {
				c = c>>1 ^ crcPolynomial
			} else {
				c >>= 1
			}
		}
		t[i] = c
	}
	return t
}()

func CRC32(data []byte) uint32 {
	c := ^uint32(0)
	for _, b := range data {
		c = c>>8 ^ crcTable[byte(c)^b]
	}
	return ^c
}

func MakeChecksumTo1Byte(data *[4]byte) {
	data[0] ^= data[2] ^ data[1] ^ data[3] ^ 0x18
}

func packetHash(data []byte) uint32 {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], CRC32(data))
	MakeChecksumTo1Byte(&b)
	return binary.LittleEndian.Uint32(b[:])
}

const loginConstant = 71646901

const (
	loginShift = loginConstant >> 8 & 7
	loginXor   = loginConstant & 0xff
)

func DecryptLogin(src []byte) []byte {
	dst := make([]byte, len(src))
	for i, b := range src {
		dst[i] = bits.RotateLeft8(b, loginShift) ^ loginXor
	}
	return dst
}

func EncryptLogin(src []byte) []byte {
	dst := make([]byte, len(src))
	for i, b := range src {
		dst[i] = bits.RotateLeft8(b^loginXor, -loginShift)
	}
	return dst
}

type PacketSend struct {
	Type    uint16
	Index   uint16
	Payload []byte
}

func (p PacketSend) Wrap(c *Cipher) ([]byte, error) {
	enc, err := c.Encrypt(p.Type, p.Payload)
	if err != nil {
		return nil, fmt.Errorf("packet type %d: %w", p.Type, err)
	}
	b := make([]byte, 0, sendHeaderSize+len(enc))
	b = append(b, 1)
	b = binary.LittleEndian.AppendUint16(b, p.Type)
	b = binary.LittleEndian.AppendUint32(b, uint32(sendHeaderSize+len(enc)))
	b = binary.LittleEndian.AppendUint32(b, packetHash(append(binary.LittleEndian.AppendUint16(nil, p.Index), p.Payload...)))
	b = binary.LittleEndian.AppendUint16(b, p.Index)
	return append(b, enc...), nil
}

func ParseSend(c *Cipher, frame []byte) (p PacketSend, err error) {
	if len(frame) < sendHeaderSize || frame[0] != 1 || binary.LittleEndian.Uint32(frame[3:]) != uint32(len(frame)) {
		return p, errors.New("malformed client packet")
	}
	p.Type, p.Index = binary.LittleEndian.Uint16(frame[1:]), binary.LittleEndian.Uint16(frame[11:])
	if p.Payload, err = c.Decrypt(p.Type, frame[sendHeaderSize:]); err != nil {
		return p, err
	}
	if hash := packetHash(append(binary.LittleEndian.AppendUint16(nil, p.Index), p.Payload...)); hash != binary.LittleEndian.Uint32(frame[7:]) {
		return p, errors.New("client packet with a wrong hash")
	}
	return p, nil
}

type PacketRecv struct {
	Flag    uint8
	Type    uint16
	Size    uint32
	CRC32   uint32
	Hash    uint32
	payload []byte
}

func ParseRecv(frame []byte) (p PacketRecv, err error) {
	if len(frame) < recvHeaderSize {
		return p, fmt.Errorf("the packet has %d bytes, less than its header", len(frame))
	}
	p = PacketRecv{
		Flag: frame[0], Type: binary.LittleEndian.Uint16(frame[1:]), Size: binary.LittleEndian.Uint32(frame[3:]),
		CRC32: binary.LittleEndian.Uint32(frame[7:]), Hash: binary.LittleEndian.Uint32(frame[11:]), payload: frame[recvHeaderSize:],
	}
	if p.Size != uint32(len(frame)) {
		return p, fmt.Errorf("the packet has %d bytes, its header says %d", len(frame), p.Size)
	}
	return p, nil
}

func (p PacketRecv) Decrypt(c *Cipher) ([]byte, error) {
	if p.Flag == 0 && p.Type == NotiCipherKeys {
		return DecryptLogin(p.payload), nil
	}
	if c == nil {
		return nil, errors.New("the cipher keys have not been received")
	}
	return c.Decrypt(p.Type, p.payload)
}

func WrapRecv(c *Cipher, typ uint16, payload []byte) ([]byte, error) {
	enc := EncryptLogin(payload)
	if typ != NotiCipherKeys {
		var err error
		if enc, err = c.Encrypt(typ, payload); err != nil {
			return nil, err
		}
	}
	b := binary.LittleEndian.AppendUint16([]byte{0}, typ)
	b = binary.LittleEndian.AppendUint32(b, uint32(recvHeaderSize+len(enc)))
	b = binary.LittleEndian.AppendUint32(b, CRC32(enc))
	b = binary.LittleEndian.AppendUint32(b, packetHash(payload))
	return append(b, enc...), nil
}

func ReadFrame(r io.Reader) ([]byte, error) {
	var head [7]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	size := binary.LittleEndian.Uint32(head[3:])
	if size < uint32(len(head)) || size > maxFrameSize {
		return nil, fmt.Errorf("invalid packet size %d: this is not a game channel", size)
	}
	frame := make([]byte, size)
	copy(frame, head[:])
	if _, err := io.ReadFull(r, frame[len(head):]); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return frame, nil
}

const loginPayloadSize = 400

// DNF.exe sends these bytes after the token in every login packet (opcode 1), which
// is always cut to 400 bytes.
var loginTail = [64]byte{
	9: 0x08, 13: 0xf2, 0x03, 0x22, 0xcf, 0x10, 0x4e, 0x91, 0xd0, 0x22, 0x67, 0x32,
	0x01, 0xc9, 0x3f, 0xab, 0x01, 0x03, 0x00, 0x01,
}

func LoginPayload(token string) ([]byte, error) {
	if token == "" || 8+len(token)+32 > loginPayloadSize {
		return nil, fmt.Errorf("a login token of %d bytes does not fit the login packet", len(token))
	}
	b := binary.LittleEndian.AppendUint32(make([]byte, 4, loginPayloadSize+len(loginTail)), uint32(len(token)))
	b = append(append(b, token...), loginTail[:]...)
	return append(b, make([]byte, loginPayloadSize)...)[:loginPayloadSize], nil
}

func SelectPayload(slot uint8) []byte {
	b := make([]byte, 16)
	b[0] = slot
	return b
}

type Position struct {
	Village uint8  `json:"village"`
	Area    uint8  `json:"area"`
	X       uint16 `json:"x"`
	Y       uint16 `json:"y"`
}

const (
	moveWalk  uint8  = 5
	walkSpeed uint16 = 100
)

func AreaPayload(to Position, prevVillage, prevArea uint16) []byte {
	b := make([]byte, 16)
	b[0], b[1] = to.Village, to.Area
	binary.LittleEndian.PutUint16(b[2:], to.X)
	binary.LittleEndian.PutUint16(b[4:], to.Y)
	b[6] = moveWalk
	binary.LittleEndian.PutUint16(b[7:], prevVillage)
	binary.LittleEndian.PutUint16(b[9:], prevArea)
	return b
}

func PositionPayload(x, y uint16, moveType uint8, speed uint16) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint16(b, x)
	binary.LittleEndian.PutUint16(b[2:], y)
	b[4] = moveType
	binary.LittleEndian.PutUint16(b[5:], speed)
	return b
}

const chatPublic uint8 = 3

func ChatPayload(text string) []byte {
	b := []byte{chatPublic, 0x24, 0, 0, 0, 0, 0}
	b = binary.LittleEndian.AppendUint32(b, uint32(len(text)))
	b = append(b, text...)
	return append(b, make([]byte, (16-len(b)%16)%16)...)
}
