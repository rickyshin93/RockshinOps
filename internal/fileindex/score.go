package fileindex

import (
	"bytes"
	"unicode/utf8"
)

// Score ranks how well the lower-case query q matches a name, given as its
// lower-case (or ASCII-unfolded) form and as shown: exact, prefix, word start,
// initials, substring, then letters in order. Shorter names win within a tier;
// 0 is no match. It does not allocate, as it runs for every indexed name.
func Score(q, lower, name []byte) int {
	return scoreASCII(q, lower, name, 0, true, bytes.IndexByte(q, ' ') < 0)
}

// scoreLower is the fast path when lower is already guaranteed lower-case.
func scoreLower(q, lower, name []byte, minRaw int, noSpace bool) int {
	if len(q) == 0 {
		return 0
	}
	if minRaw >= 900 {
		if bytes.Equal(lower, q) {
			return 1000
		}
		return 0
	}
	if minRaw >= 700 {
		if !bytes.HasPrefix(lower, q) {
			return 0
		}
		if len(lower) == len(q) {
			return 1000
		}
		return 900 - min(utf8.RuneCount(lower), 99)
	}
	if noSpace {
		if !inOrderLowerNoSpace(q, lower) {
			return 0
		}
	} else if !inOrderLower(q, lower) {
		return 0
	}
	length := min(utf8.RuneCount(lower), 99)
	switch {
	case bytes.Equal(lower, q):
		return 1000
	case bytes.HasPrefix(lower, q):
		return 900 - length
	}
	// Word starts follow a separator or a lower-to-upper case change (ASCII
	// only); their letters in turn are the initials, which q may begin.
	k, initials := 1, q[0] == lower[0]
	for i := 1; i < len(name) && i < len(lower); i++ {
		if !wordStart(name, i) {
			continue
		}
		if bytes.HasPrefix(lower[i:], q) {
			return 700 - length
		}
		if initials && k < len(q) {
			if lower[i] == q[k] {
				k++
			} else {
				initials = false
			}
		}
	}
	if initials && k == len(q) {
		return 600 - length
	}
	if minRaw >= 500 {
		return 0
	}
	if bytes.Contains(lower, q) {
		return 500 - length
	}
	if minRaw >= 300 {
		return 0
	}
	return 300 - length
}

// scoreASCII handles names that contain ASCII upper-case bytes stored without a
// folded copy.
func scoreASCII(q, lower, name []byte, minRaw int, fold, noSpace bool) int {
	if !fold {
		return scoreLower(q, lower, name, minRaw, noSpace)
	}
	if len(q) == 0 {
		return 0
	}
	if minRaw >= 900 {
		if bytesEqualFold(lower, q) {
			return 1000
		}
		return 0
	}
	if minRaw >= 700 {
		if !bytesHasPrefixFold(lower, q) {
			return 0
		}
		if len(lower) == len(q) {
			return 1000
		}
		return 900 - min(utf8.RuneCount(lower), 99)
	}
	if noSpace {
		if !inOrderFoldNoSpace(q, lower) {
			return 0
		}
	} else if !inOrderFold(q, lower) {
		return 0
	}
	length := min(utf8.RuneCount(lower), 99)
	switch {
	case bytesEqualFold(lower, q):
		return 1000
	case bytesHasPrefixFold(lower, q):
		return 900 - length
	}
	// Word starts follow a separator or a lower-to-upper case change (ASCII
	// only); their letters in turn are the initials, which q may begin.
	k, initials := 1, asciiLower(lower[0]) == q[0]
	for i := 1; i < len(name) && i < len(lower); i++ {
		if !wordStart(name, i) {
			continue
		}
		if bytesHasPrefixFold(lower[i:], q) {
			return 700 - length
		}
		if initials && k < len(q) {
			if asciiLower(lower[i]) == q[k] {
				k++
			} else {
				initials = false
			}
		}
	}
	if initials && k == len(q) {
		return 600 - length
	}
	if minRaw >= 500 {
		return 0
	}
	if bytesContainsFold(lower, q) {
		return 500 - length
	}
	if minRaw >= 300 {
		return 0
	}
	return 300 - length
}

func asciiLower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func bytesEqualFold(s, lowerQ []byte) bool {
	if len(s) != len(lowerQ) {
		return false
	}
	for i, c := range lowerQ {
		if asciiLower(s[i]) != c {
			return false
		}
	}
	return true
}

func bytesHasPrefixFold(s, lowerQ []byte) bool {
	if len(s) < len(lowerQ) {
		return false
	}
	for i, c := range lowerQ {
		if asciiLower(s[i]) != c {
			return false
		}
	}
	return true
}

func bytesContainsFold(s, lowerQ []byte) bool {
	if len(lowerQ) == 0 {
		return true
	}
	if len(s) < len(lowerQ) {
		return false
	}
	c0 := lowerQ[0]
	limit := len(s) - len(lowerQ)
	for i := 0; i <= limit; {
		off := indexFoldByte(s[i:limit+1], c0)
		if off < 0 {
			return false
		}
		i += off
		if bytesHasPrefixFold(s[i:], lowerQ) {
			return true
		}
		i++
	}
	return false
}

func indexFoldByte(s []byte, c byte) int {
	if 'a' <= c && c <= 'z' {
		for i, b := range s {
			if b|0x20 == c {
				return i
			}
		}
		return -1
	}
	return bytes.IndexByte(s, c)
}

func wordStart(name []byte, i int) bool {
	c, prev := name[i], name[i-1]
	if !isAlnum(c) {
		return false
	}
	return !isAlnum(prev) && prev < utf8.RuneSelf || isLower(prev) && isUpper(c)
}

func isLower(c byte) bool { return 'a' <= c && c <= 'z' }
func isUpper(c byte) bool { return 'A' <= c && c <= 'Z' }
func isAlnum(c byte) bool { return isLower(c) || isUpper(c) || '0' <= c && c <= '9' }

// inOrderLowerNoSpace scans backwards from the end of s and q with a
// remaining-length bound (si >= qi), rejecting prefix-sharing mismatches in a
// few register comparisons without per-character IndexByte call overhead.
func inOrderLowerNoSpace(q, s []byte) bool {
	si := len(s) - 1
	qi := len(q) - 1
	if si < qi {
		return false
	}
	for ; qi >= 0; qi-- {
		c := q[qi]
		for si >= qi && s[si] != c {
			si--
		}
		if si < qi {
			return false
		}
		si--
	}
	return true
}

func inOrderFoldNoSpace(q, s []byte) bool {
	si := len(s) - 1
	qi := len(q) - 1
	if si < qi {
		return false
	}
	for ; qi >= 0; qi-- {
		c := q[qi]
		if 'a' <= c && c <= 'z' {
			for si >= qi && s[si]|0x20 != c {
				si--
			}
		} else {
			for si >= qi && s[si] != c {
				si--
			}
		}
		if si < qi {
			return false
		}
		si--
	}
	return true
}

// inOrderLower handles queries that contain spaces (skipped during subsequence checks).
func inOrderLower(q, s []byte) bool {
	j := 0
	for _, c := range q {
		if c == ' ' {
			continue
		}
		k := bytes.IndexByte(s[j:], c)
		if k < 0 {
			return false
		}
		j += k + 1
	}
	return true
}

func inOrderFold(q, s []byte) bool {
	j := 0
	for _, c := range q {
		if c == ' ' {
			continue
		}
		k := indexFoldByte(s[j:], c)
		if k < 0 {
			return false
		}
		j += k + 1
	}
	return true
}
