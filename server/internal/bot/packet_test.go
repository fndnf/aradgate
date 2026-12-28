package bot

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"io"
	"strings"
	"testing"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDecryptLogin(t *testing.T) {
	want := unhex(t, "f43d7aa2eb105981ce377ca4ed2a539bc00976bee72c559dda0348b0f9266f97")
	if got := DecryptLogin(testPlaintext()); !bytes.Equal(got, want) {
		t.Fatalf("got %x", got)
	}
	if got := EncryptLogin(want); !bytes.Equal(got, testPlaintext()) {
		t.Fatalf("EncryptLogin does not reverse it: %x", got)
	}
}

func TestChecksum(t *testing.T) {
	if got := CRC32(testPlaintext()); got != 0xf177ccc1 {
		t.Errorf("CRC32 = %08x", got)
	}
	if got := CRC32([]byte("123456789")); got != 0xdeefc3e9 {
		t.Errorf("CRC32 of the check string = %08x", got)
	}
	if got := packetHash(testPlaintext()); got != 0xf177cc93 {
		t.Errorf("hash = %08x", got)
	}
	b := [4]byte{0xc1, 0xcc, 0x77, 0xf1}
	if MakeChecksumTo1Byte(&b); b != [4]byte{0xc1 ^ 0xcc ^ 0x77 ^ 0xf1 ^ 0x18, 0xcc, 0x77, 0xf1} {
		t.Errorf("checksum = %x", b)
	}
}

func TestPacketSend(t *testing.T) {
	c, _ := NewCipher(testKey())
	payload := testPlaintext()
	frame, err := PacketSend{OpSetArea, 0x0201, payload}.Wrap(c)
	if err != nil {
		t.Fatal(err)
	}
	enc, _ := c.Encrypt(OpSetArea, payload)
	if len(frame) != 13+32 || !bytes.Equal(frame[13:], enc) {
		t.Fatalf("frame %x", frame)
	}
	if want := unhex(t, "01 2600 2d000000"); !bytes.Equal(frame[:7], want) {
		t.Errorf("header %x, want %x", frame[:7], want)
	}
	if hash := binary.LittleEndian.Uint32(frame[7:]); hash != packetHash(append([]byte{1, 2}, payload...)) {
		t.Errorf("hash %08x", hash)
	}
	if !bytes.Equal(frame[11:13], []byte{1, 2}) {
		t.Errorf("index %x", frame[11:13])
	}
	p, err := ParseSend(c, frame)
	if err != nil || p.Type != OpSetArea || p.Index != 0x0201 || !bytes.Equal(p.Payload, payload) {
		t.Errorf("parsed %+v, %v", p, err)
	}
	frame[20] ^= 1
	if _, err := ParseSend(c, frame); err == nil {
		t.Error("a corrupted packet was accepted")
	}
	if _, err := (PacketSend{OpSetArea, 0, make([]byte, 5)}).Wrap(c); err == nil {
		t.Error("an unaligned payload was accepted")
	}
}

func TestPacketRecv(t *testing.T) {
	c, _ := NewCipher(testKey())
	frame, err := WrapRecv(c, NotiLoggedIn, testPlaintext())
	if err != nil {
		t.Fatal(err)
	}
	if want := unhex(t, "00 3500 2f000000"); len(frame) != 15+32 || !bytes.Equal(frame[:7], want) {
		t.Fatalf("frame %x", frame)
	}
	p, err := ParseRecv(frame)
	if err != nil {
		t.Fatal(err)
	}
	if p.Flag != 0 || p.Type != NotiLoggedIn || p.Size != 47 || p.CRC32 != CRC32(frame[15:]) || p.Hash != 0xf177cc93 {
		t.Errorf("header %+v", p)
	}
	if got, err := p.Decrypt(c); err != nil || !bytes.Equal(got, testPlaintext()) {
		t.Errorf("payload %x, %v", got, err)
	}
	if _, err := p.Decrypt(nil); err == nil {
		t.Error("decrypted without keys")
	}
	key, _ := WrapRecv(nil, NotiCipherKeys, testKey())
	if p, err := ParseRecv(key); err != nil {
		t.Error(err)
	} else if got, err := p.Decrypt(nil); err != nil || !bytes.Equal(got, testKey()) {
		t.Errorf("keys %x, %v", got, err)
	}
	for _, bad := range [][]byte{nil, frame[:14], frame[:20], append(bytes.Clone(frame), 0)} {
		if _, err := ParseRecv(bad); err == nil {
			t.Errorf("accepted %d bytes", len(bad))
		}
	}
}

func TestReadFrame(t *testing.T) {
	frame, _ := WrapRecv(nil, NotiCipherKeys, testKey())
	r := bytes.NewReader(append(bytes.Clone(frame), frame...))
	for range 2 {
		if got, err := ReadFrame(iotestOneByte{r}); err != nil || !bytes.Equal(got, frame) {
			t.Fatalf("%x, %v", got, err)
		}
	}
	if _, err := ReadFrame(r); err != io.EOF {
		t.Errorf("at the end: %v", err)
	}
	if _, err := ReadFrame(bytes.NewReader(frame[:40])); err != io.ErrUnexpectedEOF {
		t.Errorf("cut off: %v", err)
	}
	for _, head := range []string{"00 0100 06000000", "48 5454 502f312e", "00 0100 ffffffff"} {
		if _, err := ReadFrame(bytes.NewReader(unhex(t, head))); err == nil || !strings.Contains(err.Error(), "size") {
			t.Errorf("%s: %v", head, err)
		}
	}
}

type iotestOneByte struct{ r io.Reader }

func (o iotestOneByte) Read(p []byte) (int, error) { return o.r.Read(p[:min(1, len(p))]) }

func TestPayloads(t *testing.T) {
	token := strings.Repeat("T", 344)
	login, err := LoginPayload(token)
	if err != nil || len(login) != 400 {
		t.Fatalf("%d bytes, %v", len(login), err)
	}
	if want := unhex(t, "00000000 58010000"); !bytes.Equal(login[:8], want) || string(login[8:352]) != token {
		t.Errorf("login %x", login[:16])
	}
	if want := unhex(t, "000000000000000000 08000000f20322 cf104e91d0226732 01c93fab01030001 00000000000000000000000000000000"); !bytes.Equal(login[352:], want) {
		t.Errorf("tail %x", login[352:])
	}
	short, err := LoginPayload("abc")
	if err != nil || len(short) != 400 || !bytes.Equal(short[11:75], loginTail[:]) || !bytes.Equal(short[75:], make([]byte, 325)) {
		t.Errorf("short login %x, %v", short, err)
	}
	for _, bad := range []string{"", strings.Repeat("T", 361)} {
		if _, err := LoginPayload(bad); err == nil {
			t.Errorf("accepted a token of %d bytes", len(bad))
		}
	}
	for name, c := range map[string]struct {
		got  []byte
		want string
	}{
		"select":   {SelectPayload(3), "03000000000000000000000000000000"},
		"area":     {AreaPayload(Position{1, 0, 0x0311, 0x9e}, 1, 1), "01 00 1103 9e00 05 0100 0100 0000000000"},
		"position": {PositionPayload(0x0311, 0x9e, 5, 100), "1103 9e00 05 6400 00"},
		"chat":     {ChatPayload("你好"), "03 24 0000000000 06000000 e4bda0e5a5bd 000000000000000000000000000000"},
		"chat16":   {ChatPayload("hello"), "03 24 0000000000 05000000 68656c6c6f"},
	} {
		if !bytes.Equal(c.got, unhex(t, c.want)) {
			t.Errorf("%s: got %x, want %s", name, c.got, c.want)
		}
	}
}

func TestZoneSteps(t *testing.T) {
	z := Zone{Village: 2, Area: 1, XMin: 100, XMax: 900, YMin: 5, YMax: 5}
	p := z.spawn()
	for range 2000 {
		if !z.contains(p) {
			t.Fatalf("%+v left the zone", p)
		}
		x, y := z.step(p)
		if d := int(x) - int(p.X); d > maxStep || d < -maxStep {
			t.Fatalf("a step of %d", d)
		}
		p.X, p.Y = x, y
	}
}

func TestConfigValidation(t *testing.T) {
	ptr := func(v int) *int { return &v }
	str := func(v string) *string { return &v }
	for name, p := range map[string]ConfigPatch{
		"host":       {ChannelHost: str("bad host")},
		"host url":   {ChannelHost: str("http://x")},
		"port":       {ChannelPort: ptr(0)},
		"ramp":       {RampPerSec: ptr(0)},
		"walk order": {WalkIntervalMinSec: ptr(30), WalkIntervalMaxSec: ptr(10)},
		"chat flood": {ChatIntervalMinSec: ptr(1)},
		"no zone":    {Zones: &[]Zone{}},
		"zone order": {Zones: &[]Zone{{XMin: 5, XMax: 4}}},
		"phrase":     {Phrases: &[]string{strings.Repeat("长", MaxChatRunes+1)}},
	} {
		if c := p.apply(DefaultConfig()); c.normalize() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	c := ConfigPatch{ChannelHost: str(" game.example.com "), Phrases: &[]string{" a\nb ", "", "你好"}}.apply(DefaultConfig())
	if err := c.normalize(); err != nil || c.addr() != "game.example.com:10011" || strings.Join(c.Phrases, "|") != "a b|你好" {
		t.Errorf("%+v, %v", c, err)
	}
}
