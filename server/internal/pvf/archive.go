package pvf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"os"
	"path"
	"strings"
)

const blockKey = 0x81A79011

const (
	maxGUIDLen          = 1024
	maxArchivedFileSize = 512 << 20
	entryLenWithoutName = 20
)

var ErrFormat = errors.New("not a readable classic Script.pvf")

func formatError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrFormat, fmt.Sprintf(format, args...))
}

type entry struct {
	size     uint32
	checksum uint32
	offset   uint32
}

type Archive struct {
	GUID    string
	Version uint32

	r         io.ReaderAt
	closer    io.Closer
	dataStart int64
	dataSize  int64
	files     map[string]entry
}

func Open(path string) (*Archive, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a regular file", path)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	a, err := NewArchive(f, info.Size())
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	a.closer = f
	return a, nil
}

func NewArchive(r io.ReaderAt, size int64) (*Archive, error) {
	var word [4]byte
	if _, err := r.ReadAt(word[:], 0); err != nil {
		return nil, formatError("the file header is truncated")
	}
	guidLen := int64(binary.LittleEndian.Uint32(word[:]))
	if guidLen > maxGUIDLen || 4+guidLen+16 > size {
		return nil, formatError("invalid GUID length %d", guidLen)
	}
	head := make([]byte, guidLen+16)
	if err := readFull(r, head, 4); err != nil {
		return nil, err
	}
	u32 := func(i int64) uint32 { return binary.LittleEndian.Uint32(head[guidLen+4*i:]) }
	a := &Archive{GUID: string(head[:guidLen]), Version: u32(0), r: r}
	treeLen, checksum, count := int64(u32(1)), u32(2), int64(u32(3))
	treeStart := 4 + guidLen + 16
	if treeLen > size-treeStart || treeLen%4 != 0 {
		return nil, formatError("invalid directory length %d", treeLen)
	}
	if count > treeLen/entryLenWithoutName {
		return nil, formatError("invalid file count %d", count)
	}
	a.dataStart = treeStart + treeLen
	a.dataSize = size - a.dataStart
	tree := make([]byte, treeLen)
	if err := readFull(r, tree, treeStart); err != nil {
		return nil, err
	}
	decrypt(tree, checksum)

	a.files = make(map[string]entry, count)
	for i := int64(0); i < count; i++ {
		if len(tree) < entryLenWithoutName {
			return nil, formatError("the directory ends at entry %d of %d", i, count)
		}
		nameLen := int64(binary.LittleEndian.Uint32(tree[4:]))
		if nameLen > int64(len(tree)-entryLenWithoutName) {
			return nil, formatError("invalid name length in directory entry %d", i)
		}
		name := tree[8 : 8+nameLen]
		rest := tree[8+nameLen:]
		e := entry{size: binary.LittleEndian.Uint32(rest), checksum: binary.LittleEndian.Uint32(rest[4:]), offset: binary.LittleEndian.Uint32(rest[8:])}
		a.files[cleanPath(string(name))] = e
		tree = rest[12:]
	}
	return a, nil
}

func (a *Archive) Close() error {
	if a.closer == nil {
		return nil
	}
	return a.closer.Close()
}

func (a *Archive) Len() int { return len(a.files) }

func (a *Archive) Has(name string) bool {
	_, ok := a.files[cleanPath(name)]
	return ok
}

func (a *Archive) ReadFile(name string) ([]byte, error) {
	e, ok := a.files[cleanPath(name)]
	if !ok {
		return nil, fmt.Errorf("%s: %w", name, os.ErrNotExist)
	}
	padded := (int64(e.size) + 3) &^ 3
	if padded > maxArchivedFileSize || int64(e.offset)+padded > a.dataSize {
		return nil, formatError("%s lies outside of the archive", name)
	}
	buf := make([]byte, padded)
	if err := readFull(a.r, buf, a.dataStart+int64(e.offset)); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	decrypt(buf, e.checksum)
	return buf[:e.size], nil
}

func readFull(r io.ReaderAt, buf []byte, off int64) error {
	n, err := r.ReadAt(buf, off)
	if n == len(buf) {
		return nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		return formatError("unexpected end of file")
	}
	return err
}

func decrypt(buf []byte, checksum uint32) {
	key := uint32(blockKey) ^ checksum
	for i := 0; i+4 <= len(buf); i += 4 {
		v := binary.LittleEndian.Uint32(buf[i:])
		binary.LittleEndian.PutUint32(buf[i:], bits.RotateLeft32(v^key, -6))
	}
}

func cleanPath(p string) string {
	p = strings.ToLower(strings.ReplaceAll(strings.TrimRight(p, "\x00"), `\`, "/"))
	return strings.TrimPrefix(path.Clean("/"+p), "/")
}
