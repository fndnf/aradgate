package bot

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const writeTimeout = 5 * time.Second

const (
	clientSelectIndex    = 12
	clientEnterTownIndex = 26
	clientInTownIndex    = 29
)

var clientLoginArea = Position{Village: 1, Area: 1}

type loginInfo struct {
	token string
	slot  uint8
	spawn Position
}

type client struct {
	conn    net.Conn
	cipher  *Cipher
	wrapped bool

	mu    sync.Mutex
	index uint16
	pos   atomic.Pointer[Position]
}

type disconnectError struct{ reason uint32 }

func (e disconnectError) Error() string {
	switch e.reason {
	case 10:
		return "the channel rejected the login token or character slot (reason 10): check the server's RSA key and the slot"
	case 11:
		return "the channel rejected the account UID (reason 11)"
	case 12:
		return "the account was logged in from elsewhere (reason 12)"
	case 26:
		return "the account is banned (reason 26)"
	}
	return fmt.Sprintf("the channel closed the connection (reason %d)", e.reason)
}

func (e disconnectError) permanent() bool { return e.reason == 10 || e.reason == 11 || e.reason == 26 }

func login(conn net.Conn, info loginInfo) (*client, error) {
	c := &client{conn: conn}
	loggedIn := false
	for {
		p, err := c.next()
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			switch {
			case c.wrapped:
				return nil, errors.New("login timed out: the channel wraps packets in an anti-cheat envelope, which bots do not support")
			case c.cipher == nil:
				return nil, errors.New("login timed out: the channel sent no cipher keys")
			case !loggedIn:
				return nil, errors.New("login timed out: the channel did not accept the token")
			}
			return nil, errors.New("login timed out: the character did not enter the town")
		}
		if err != nil {
			return nil, fmt.Errorf("login failed: %w", err)
		}
		switch {
		case p.Type == NotiCipherKeys && c.cipher == nil:
			key, err := p.Decrypt(nil)
			if err != nil {
				return nil, err
			}
			if c.cipher, err = NewCipher(key); err != nil {
				return nil, err
			}
			payload, err := LoginPayload(info.token)
			if err != nil {
				return nil, err
			}
			if err := c.write(OpLogin, payload); err != nil {
				return nil, err
			}
		case p.Type == NotiLoggedIn && c.cipher != nil && !loggedIn:
			loggedIn = true
			c.index = clientSelectIndex
			if err := c.write(OpSelect, SelectPayload(info.slot)); err != nil {
				return nil, err
			}
		case p.Type == NotiEntered && loggedIn:
			c.index = clientEnterTownIndex
			if err := c.enterArea(info.spawn); err != nil {
				return nil, err
			}
			c.index = clientInTownIndex
			return c, nil
		}
	}
}

func (c *client) next() (PacketRecv, error) {
	for {
		frame, err := ReadFrame(c.conn)
		if err != nil {
			return PacketRecv{}, err
		}
		if len(frame) < recvHeaderSize || frame[0] != 0 {
			continue
		}
		p, err := ParseRecv(frame)
		if err != nil {
			return p, err
		}
		switch p.Type {
		case NotiHeartbeat:
			if c.cipher != nil {
				if err := c.write(OpHeartbeat, make([]byte, 8)); err != nil {
					return p, err
				}
			}
		case NotiDisconnect:
			e := disconnectError{}
			if b, err := p.Decrypt(c.cipher); err == nil && len(b) >= 4 {
				e.reason = binary.LittleEndian.Uint32(b)
			}
			return p, e
		case NotiAntiCheatEnvelope:
			c.wrapped = true
		default:
			return p, nil
		}
	}
}

func (c *client) serve() error {
	for {
		if _, err := c.next(); err != nil {
			return err
		}
	}
}

func (c *client) write(typ uint16, payload []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writeLocked(typ, payload)
}

func (c *client) writeLocked(typ uint16, payload []byte) error {
	frame, err := PacketSend{typ, c.index, payload}.Wrap(c.cipher)
	if err != nil {
		return err
	}
	c.index++
	_ = c.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	_, err = c.conn.Write(frame)
	return err
}

func (c *client) enterArea(to Position) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	prev := c.pos.Load()
	if prev == nil {
		prev = &clientLoginArea
	}
	if err := c.writeLocked(OpSetArea, AreaPayload(to, uint16(prev.Village), uint16(prev.Area))); err != nil {
		return err
	}
	c.pos.Store(&to)
	return c.writeLocked(OpSetPosition, PositionPayload(to.X, to.Y, moveWalk, walkSpeed))
}

func (c *client) walk(x, y uint16) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	pos := *c.pos.Load()
	pos.X, pos.Y = x, y
	c.pos.Store(&pos)
	return c.writeLocked(OpSetPosition, PositionPayload(x, y, moveWalk, walkSpeed))
}

func (c *client) say(text string) error { return c.write(OpChat, ChatPayload(text)) }

func connect(ctx context.Context, addr string, timeout time.Duration) (net.Conn, error) {
	d := net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	return d.DialContext(ctx, "tcp", addr)
}

// Docker's published ports accept connections before the server inside is listening.
func probe(ctx context.Context, addr string, timeout time.Duration) error {
	conn, err := connect(ctx, addr, timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	frame, err := ReadFrame(conn)
	if err != nil {
		return fmt.Errorf("the port is open, but no game channel answers: %w", err)
	}
	if p, err := ParseRecv(frame); err != nil || p.Type != NotiCipherKeys {
		return errors.New("the port is open, but the peer is not a game channel")
	}
	return nil
}
