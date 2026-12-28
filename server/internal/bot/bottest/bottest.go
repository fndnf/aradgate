package bottest

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/aradgate/aradgate/internal/bot"
)

type Packet struct {
	bot.PacketSend
	Token string
}

type Channel struct {
	Reject    func(token string) uint32
	Silent    bool
	Enveloped bool

	t        testing.TB
	listener net.Listener
	wg       sync.WaitGroup

	mu      sync.Mutex
	conns   map[*conn]bool
	packets []Packet
	online  int
	peak    int
	entered []time.Time
	closed  bool
}

type conn struct {
	net.Conn
	cipher *bot.Cipher
	mu     sync.Mutex
	town   bool
}

func (c *conn) send(typ uint16, payload []byte) error {
	frame, err := bot.WrapRecv(c.cipher, typ, payload)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.Write(frame)
	return err
}

func Listen(t testing.TB, addr string) *Channel {
	t.Helper()
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	ch := &Channel{t: t, listener: l, conns: map[*conn]bool{}}
	ch.wg.Add(1)
	go ch.accept()
	t.Cleanup(ch.Close)
	return ch
}

func (ch *Channel) Host() string { return ch.listener.Addr().(*net.TCPAddr).IP.String() }
func (ch *Channel) Port() int    { return ch.listener.Addr().(*net.TCPAddr).Port }
func (ch *Channel) Addr() string { return ch.listener.Addr().String() }

func (ch *Channel) Close() {
	ch.mu.Lock()
	ch.closed = true
	ch.mu.Unlock()
	_ = ch.listener.Close()
	ch.Drop()
	ch.wg.Wait()
}

func (ch *Channel) accept() {
	defer ch.wg.Done()
	for {
		nc, err := ch.listener.Accept()
		if err != nil {
			return
		}
		c := &conn{Conn: nc}
		ch.mu.Lock()
		if ch.closed {
			_ = nc.Close()
		}
		ch.conns[c] = true
		ch.wg.Add(1)
		ch.mu.Unlock()
		go func() {
			defer ch.wg.Done()
			var netErr *net.OpError
			if err := ch.serve(c); err != nil && !errors.As(err, &netErr) && !errors.Is(err, net.ErrClosed) {
				ch.t.Errorf("channel: %v", err)
			}
			_ = c.Close()
			ch.mu.Lock()
			defer ch.mu.Unlock()
			delete(ch.conns, c)
			if c.town {
				ch.online--
			}
		}()
	}
}

func (ch *Channel) serve(c *conn) error {
	key := make([]byte, bot.KeySize+66)
	for i := range key {
		key[i] = byte(i*31 + 7)
	}
	var err error
	if c.cipher, err = bot.NewCipher(key); err != nil {
		return err
	}
	if err := c.send(bot.NotiCipherKeys, key); err != nil {
		return err
	}
	token, step := "", 0
	order := []uint16{bot.OpLogin, bot.OpSelect, bot.OpSetArea, bot.OpSetPosition}
	for {
		frame, err := bot.ReadFrame(c)
		if err != nil {
			return ignoreEOF(err)
		}
		p, err := bot.ParseSend(c.cipher, frame)
		if err != nil {
			return err
		}
		if p.Type == bot.OpLogin && len(p.Payload) == 400 {
			n := binary.LittleEndian.Uint32(p.Payload[4:])
			token = string(p.Payload[8 : 8+n])
		}
		ch.mu.Lock()
		ch.packets = append(ch.packets, Packet{p, token})
		ch.mu.Unlock()
		if step == len(order) || p.Type == bot.OpHeartbeat {
			continue
		}
		if p.Type != order[step] {
			return fmt.Errorf("got packet type %d during login, want %d", p.Type, order[step])
		}
		step++
		switch p.Type {
		case bot.OpLogin:
			if ch.Reject != nil {
				if reason := ch.Reject(token); reason != 0 {
					return c.disconnect(reason)
				}
			}
			switch {
			case ch.Silent:
			case ch.Enveloped:
				err = c.send(bot.NotiAntiCheatEnvelope, make([]byte, 16))
			default:
				if _, err = c.Write([]byte{0, 9, 0, 7, 0, 0, 0}); err == nil {
					err = c.send(bot.NotiHeartbeat, make([]byte, 8))
				}
				if err == nil {
					err = c.send(bot.NotiLoggedIn, make([]byte, 16))
				}
			}
		case bot.OpSelect:
			err = c.send(bot.NotiEntered, make([]byte, 32))
		case bot.OpSetPosition:
			ch.mu.Lock()
			c.town = true
			ch.online++
			ch.peak = max(ch.peak, ch.online)
			ch.entered = append(ch.entered, time.Now())
			ch.mu.Unlock()
		}
		if err != nil {
			return err
		}
	}
}

func ignoreEOF(err error) error {
	if err.Error() == "EOF" || err.Error() == "unexpected EOF" {
		return nil
	}
	return err
}

func (c *conn) disconnect(reason uint32) error {
	payload := binary.LittleEndian.AppendUint32(nil, reason)
	return c.send(bot.NotiDisconnect, append(payload, make([]byte, 12)...))
}

func (ch *Channel) each(fn func(*conn)) {
	ch.mu.Lock()
	conns := make([]*conn, 0, len(ch.conns))
	for c := range ch.conns {
		conns = append(conns, c)
	}
	ch.mu.Unlock()
	for _, c := range conns {
		fn(c)
	}
}

func (ch *Channel) Drop() { ch.each(func(c *conn) { _ = c.Close() }) }

func (ch *Channel) Kick(reason uint32) {
	ch.each(func(c *conn) { _ = c.disconnect(reason); _ = c.Close() })
}

func (ch *Channel) Heartbeat() {
	ch.each(func(c *conn) { _ = c.send(bot.NotiHeartbeat, make([]byte, 8)) })
}

func (ch *Channel) Online() int { ch.mu.Lock(); defer ch.mu.Unlock(); return ch.online }
func (ch *Channel) Peak() int   { ch.mu.Lock(); defer ch.mu.Unlock(); return ch.peak }

func (ch *Channel) Entered() []time.Time {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	return append([]time.Time(nil), ch.entered...)
}

func (ch *Channel) Packets(types ...uint16) (out []Packet) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	for _, p := range ch.packets {
		if len(types) == 0 || p.Type == types[0] {
			out = append(out, p)
		}
	}
	return out
}
