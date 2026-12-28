package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"
	"unicode"
)

const maxCell = 72

var ansiSequence = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)?)`)

func stripTerminalControls(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\t' && r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansiSequence.ReplaceAllString(s, ""))
}

func (c *call) print(raw []byte) error {
	if c.g.JSON {
		_, err := fmt.Fprintf(c.app.Stdout, "%s\n", bytes.TrimSpace(raw))
		return err
	}
	v, err := decodeOrdered(raw)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	render(&b, v, "")
	_, err = c.app.Stdout.Write(b.Bytes())
	return err
}

func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return bytes.TrimSpace(b.Bytes()), err
}

func (c *call) printValue(v any) error {
	raw, err := marshal(v)
	if err != nil {
		return err
	}
	return c.print(raw)
}

type object []field

type field struct {
	key string
	val any
}

func (o object) get(key string) (any, bool) {
	for _, f := range o {
		if f.key == key {
			return f.val, true
		}
	}
	return nil, false
}

func (o object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, err := marshal(f.key)
		if err != nil {
			return nil, err
		}
		v, err := marshal(f.val)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func decodeOrdered(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return decodeValue(dec)
}

func decodeValue(dec *json.Decoder) (any, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t {
	case json.Delim('{'):
		o := object{}
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			o = append(o, field{k.(string), v})
		}
		_, err = dec.Token()
		return o, err
	case json.Delim('['):
		list := []any{}
		for dec.More() {
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err = dec.Token()
		return list, err
	}
	return t, nil
}

func findObject(v any, key, value string) object {
	switch v := v.(type) {
	case object:
		if got, ok := v.get(key); ok && fmt.Sprint(got) == value {
			return v
		}
		for _, f := range v {
			if o := findObject(f.val, key, value); o != nil {
				return o
			}
		}
	case []any:
		for _, e := range v {
			if o := findObject(e, key, value); o != nil {
				return o
			}
		}
	}
	return nil
}

func isScalar(v any) bool {
	switch v.(type) {
	case object, []any:
		return false
	}
	return true
}

func inline(v any) string {
	switch v := v.(type) {
	case nil:
		return "-"
	case string:
		return strings.Map(func(r rune) rune {
			if r == '\n' || r == '\t' {
				return ' '
			}
			return r
		}, stripTerminalControls(v))
	case []any:
		if !slices.ContainsFunc(v, func(e any) bool { return !isScalar(e) }) {
			parts := make([]string, len(v))
			for i, e := range v {
				parts[i] = inline(e)
			}
			return strings.Join(parts, ", ")
		}
	case object:
	default:
		return fmt.Sprint(v)
	}
	raw, _ := marshal(v)
	return stripTerminalControls(string(raw))
}

func render(w io.Writer, v any, indent string) {
	switch v := v.(type) {
	case object:
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		var nested []field
		for _, f := range v {
			list, isList := f.val.([]any)
			if isScalar(f.val) || (isList && !hasObjects(list)) {
				fmt.Fprintf(tw, "%s%s:\t%s\n", indent, stripTerminalControls(f.key), inline(f.val))
			} else {
				nested = append(nested, f)
			}
		}
		_ = tw.Flush()
		for _, f := range nested {
			fmt.Fprintf(w, "%s%s:\n", indent, stripTerminalControls(f.key))
			render(w, f.val, indent+"  ")
		}
	case []any:
		if !hasObjects(v) {
			fmt.Fprintf(w, "%s%s\n", indent, inline(v))
			return
		}
		renderTable(w, v, indent)
	default:
		fmt.Fprintf(w, "%s%s\n", indent, inline(v))
	}
}

func hasObjects(list []any) bool {
	return slices.ContainsFunc(list, func(e any) bool { _, ok := e.(object); return ok })
}

func renderTable(w io.Writer, rows []any, indent string) {
	var columns []string
	for _, r := range rows {
		o, _ := r.(object)
		for _, f := range o {
			if f.val != nil && f.val != "" && !slices.Contains(columns, f.key) {
				columns = append(columns, f.key)
			}
		}
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "%s%s\n", indent, strings.ToUpper(stripTerminalControls(strings.Join(columns, "\t"))))
	for _, r := range rows {
		o, _ := r.(object)
		cells := make([]string, len(columns))
		for i, col := range columns {
			v, _ := o.get(col)
			cell := []rune(inline(v))
			if len(cell) > maxCell {
				cell = append(cell[:maxCell-1], '…')
			}
			cells[i] = string(cell)
		}
		fmt.Fprintf(tw, "%s%s\n", indent, strings.Join(cells, "\t"))
	}
	_ = tw.Flush()
}

func saveFile(path string, mode os.FileMode, fill func(io.Writer) error, check func(tmp string) error) (int64, error) {
	if info, err := os.Stat(path); err == nil && !info.Mode().IsRegular() {
		if info.IsDir() {
			return 0, usagef("%s is a directory", path)
		}
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return 0, err
		}
		cw := &countingWriter{w: f}
		err = errors.Join(fill(cw), f.Close())
		return cw.n, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return 0, fmt.Errorf("cannot write the output file: %w", err)
	}
	defer os.Remove(f.Name())
	cw := &countingWriter{w: f}
	err = fill(cw)
	if err == nil {
		err = f.Chmod(mode)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && check != nil {
		err = check(f.Name())
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	return cw.n, err
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}
