package pvf

import (
	"bytes"
	"iter"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

type legacyDecoder struct{ enc encoding.Encoding }

func (d legacyDecoder) decode(raw []byte) string {
	raw = bytes.TrimRight(raw, "\x00")
	if utf8.Valid(raw) {
		return string(raw)
	}
	enc := d.enc
	if enc == nil {
		enc = simplifiedchinese.GBK
	}
	out, err := enc.NewDecoder().Bytes(raw)
	if err != nil {
		return strings.ToValidUTF8(string(raw), "\uFFFD")
	}
	return string(out)
}

func DecodeText(raw []byte) string {
	return detectLegacy(func(yield func([]byte) bool) { yield(raw) }).decode(raw)
}

const minDetectPairs = 64

func detectLegacy(samples iter.Seq[[]byte]) legacyDecoder {
	var pairs, hangul, gb2312Level1, big5Frequent int
	for raw := range samples {
		if utf8.Valid(raw) {
			continue
		}
		for i := 0; i+1 < len(raw); i++ {
			lead, trail := raw[i], raw[i+1]
			if lead < 0x80 {
				continue
			}
			i++
			pairs++
			high := trail >= 0xA1 && trail <= 0xFE
			if high && lead >= 0xB0 && lead <= 0xC8 {
				hangul++
			}
			if high && lead >= 0xB0 && lead <= 0xD7 {
				gb2312Level1++
			}
			if lead >= 0xA4 && lead <= 0xC6 && (high || trail >= 0x40 && trail <= 0x7E) {
				big5Frequent++
			}
		}
		if pairs > 1<<20 {
			break
		}
	}
	switch {
	case pairs < minDetectPairs:
		return legacyDecoder{simplifiedchinese.GBK}
	case hangul*10 > pairs*9:
		return legacyDecoder{korean.EUCKR}
	case big5Frequent > gb2312Level1:
		return legacyDecoder{traditionalchinese.Big5}
	default:
		return legacyDecoder{simplifiedchinese.GBK}
	}
}
