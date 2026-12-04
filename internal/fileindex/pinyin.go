package fileindex

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mozillazg/go-pinyin"
)

// pinyinPenalty ranks a match through pinyin just below the same match on
// the characters themselves.
const pinyinPenalty = 20

var plain = pinyin.Args{Style: pinyin.Normal}

// appendSpelled encodes a name containing Chinese characters into dst as a
// pointer-free sequence of (charLen, charUTF8, pinyinLen, pinyinASCII) records.
// Returns the updated slice, record count, and whether the name had Han runes.
func appendSpelled(dst []byte, name string) ([]byte, uint16, bool) {
	if !strings.ContainsFunc(name, isHan) {
		return dst, 0, false
	}
	var count uint16
	var buf [utf8.UTFMax]byte
	for _, r := range name {
		n := utf8.EncodeRune(buf[:], unicode.ToLower(r))
		dst = append(dst, byte(n))
		dst = append(dst, buf[:n]...)
		py := ""
		if isHan(r) {
			if p := pinyin.SinglePinyin(r, plain); len(p) > 0 {
				py = p[0]
			}
		}
		if len(py) > 255 {
			py = py[:255]
		}
		dst = append(dst, byte(len(py)))
		dst = append(dst, py...)
		count++
		if count == 0xffff {
			break
		}
	}
	return dst, count, true
}

func isHan(r rune) bool { return unicode.Is(unicode.Han, r) }

// spellsEncoded reports where q, read from syllable k at byte offset pos on,
// ends in an encoded syllable stream.
func spellsEncoded(q, data []byte, pos, k int) (int, bool) {
	if len(q) == 0 {
		return k, true
	}
	if pos >= len(data) {
		return 0, false
	}
	charLen := int(data[pos])
	charStart := pos + 1
	charEnd := charStart + charLen
	pyLen := int(data[charEnd])
	pyStart := charEnd + 1
	nextPos := pyStart + pyLen

	if bytes.HasPrefix(q, data[charStart:charEnd]) {
		if end, ok := spellsEncoded(q[charLen:], data, nextPos, k+1); ok {
			return end, true
		}
	}
	py := data[pyStart:nextPos]
	for l := min(pyLen, len(q)); l >= 1; l-- {
		if bytes.Equal(q[:l], py[:l]) {
			if end, ok := spellsEncoded(q[l:], data, nextPos, k+1); ok {
				return end, true
			}
		}
	}
	return 0, false
}

// scorePinyinEncoded ranks q spelling the name from its first character (exact
// or prefix) or from a later Chinese character (word start).
func scorePinyinEncoded(q, data []byte, count int) int {
	if len(q) > 64 || count == 0 {
		return 0
	}
	length := min(count, 99)
	pos := 0
	for k := 0; k < count && pos < len(data); k++ {
		charLen := int(data[pos])
		pyLenPos := pos + 1 + charLen
		pyLen := int(data[pyLenPos])
		nextPos := pyLenPos + 1 + pyLen
		if k > 0 && pyLen == 0 {
			pos = nextPos
			continue
		}
		end, ok := spellsEncoded(q, data, pos, k)
		pos = nextPos
		switch {
		case !ok:
			continue
		case k == 0 && end == count:
			return 1000 - pinyinPenalty
		case k == 0:
			return 900 - length - pinyinPenalty
		}
		return 700 - length - pinyinPenalty
	}
	return 0
}

// scoreSpelledEncoded is Score on a name, or on its pinyin when that ranks higher.
func scoreSpelledEncoded(q, lower, name, data []byte, count int) int {
	best := Score(q, lower, name)
	if count > 0 {
		best = max(best, scorePinyinEncoded(q, data, count))
	}
	return best
}

// ScoreText scores the lower-case query q against a name, its characters
// or their pinyin, for callers without an index (such as app names).
func ScoreText(q []byte, name string) int {
	var buf [128]byte
	data, count, _ := appendSpelled(buf[:0], name)
	return scoreSpelledEncoded(q, []byte(strings.ToLower(name)), []byte(name), data, int(count))
}
