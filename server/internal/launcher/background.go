package launcher

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/aradgate/aradgate/internal/apperr"
)

const (
	// MaxBackgroundBytes stays below the 4 MiB response limit of the launcher.
	MaxBackgroundBytes = 3 << 20
	maxBackgroundSide  = 4096
	minBackgroundSide  = 200

	backgroundFile = "launcher-background"
)

// Background is the picture shown on the left side of the launcher. The zero value stands for
// the artwork built into the launcher.
type Background struct {
	Data        []byte
	SHA256      string
	ContentType string
	Width       int
	Height      int
}

// BackgroundStore keeps the custom picture in the data directory and in memory, as every
// launcher asks for its hash on start-up.
type BackgroundStore struct {
	path    string
	mu      sync.RWMutex
	current Background
}

func OpenBackgroundStore(dataDir string) (*BackgroundStore, error) {
	s := &BackgroundStore{path: filepath.Join(dataDir, backgroundFile)}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	// A damaged picture is no reason to keep the whole gateway from starting.
	if s.current, err = parseBackground(data); err != nil {
		log.Printf("launcher: ignoring %s: %v", s.path, err)
	}
	return s, nil
}

func (s *BackgroundStore) Get() Background {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

func (s *BackgroundStore) Set(data []byte) (Background, error) {
	b, err := parseBackground(data)
	if err != nil {
		return Background{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return Background{}, err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return Background{}, err
	}
	s.current = b
	return b, nil
}

func (s *BackgroundStore) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s.current = Background{}
	return nil
}

func parseBackground(data []byte) (Background, error) {
	if len(data) == 0 {
		return Background{}, apperr.BadRequest("a JPEG or PNG image is required")
	}
	if len(data) > MaxBackgroundBytes {
		return Background{}, apperr.BadRequest("the background must not exceed 3 MiB")
	}
	// The size is checked first, so that a small file cannot expand to a huge bitmap.
	c, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Background{}, apperr.BadRequest("the background must be a JPEG or PNG image")
	}
	if min(c.Width, c.Height) < minBackgroundSide || max(c.Width, c.Height) > maxBackgroundSide {
		return Background{}, apperr.BadRequest(fmt.Sprintf("the background must be %d to %d pixels wide and high", minBackgroundSide, maxBackgroundSide))
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return Background{}, apperr.BadRequest("the background image is damaged: " + err.Error())
	}
	sum := sha256.Sum256(data)
	return Background{
		Data: data, SHA256: hex.EncodeToString(sum[:]), ContentType: "image/" + format,
		Width: c.Width, Height: c.Height,
	}, nil
}
