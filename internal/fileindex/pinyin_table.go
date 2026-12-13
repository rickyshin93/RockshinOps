package fileindex

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"io"
	"slices"
	"sync"
)

const (
	pinyinBMPStart = 0x4E00
	pinyinBMPEnd   = 0xA000
	pinyinBMPLen   = pinyinBMPEnd - pinyinBMPStart
)

//go:embed pinyin.bin.gz
var pinyinTableGZ []byte

var (
	pinyinOnce      sync.Once
	pinyinSyllables []string
	pinyinBMP       [pinyinBMPLen]uint16
	pinyinExtRunes  []uint32
	pinyinExtIdx    []uint16
)

func loadPinyinTable() {
	gr, err := gzip.NewReader(bytes.NewReader(pinyinTableGZ))
	if err != nil {
		panic("fileindex: open pinyin table: " + err.Error())
	}
	raw, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil {
		panic("fileindex: read pinyin table: " + err.Error())
	}
	if len(raw) < 6 || string(raw[:4]) != "PY01" {
		panic("fileindex: invalid pinyin table header")
	}
	pos := 4
	sylCount := int(binary.LittleEndian.Uint16(raw[pos : pos+2]))
	pos += 2
	pinyinSyllables = make([]string, sylCount+1)
	for i := 1; i <= sylCount; i++ {
		n := int(raw[pos])
		pos++
		pinyinSyllables[i] = string(raw[pos : pos+n])
		pos += n
	}
	for i := range pinyinBMPLen {
		pinyinBMP[i] = binary.LittleEndian.Uint16(raw[pos : pos+2])
		pos += 2
	}
	extCount := int(binary.LittleEndian.Uint32(raw[pos : pos+4]))
	pos += 4
	pinyinExtRunes = make([]uint32, extCount)
	var prev uint32
	for i := range extCount {
		delta, n := binary.Uvarint(raw[pos:])
		if n <= 0 {
			panic("fileindex: invalid pinyin table varint")
		}
		pos += n
		prev += uint32(delta)
		pinyinExtRunes[i] = prev
	}
	pinyinExtIdx = make([]uint16, extCount)
	for i := range extCount {
		pinyinExtIdx[i] = binary.LittleEndian.Uint16(raw[pos : pos+2])
		pos += 2
	}
}

func lookupPinyin(r rune) string {
	pinyinOnce.Do(loadPinyinTable)
	if r >= pinyinBMPStart && r < pinyinBMPEnd {
		return pinyinSyllables[pinyinBMP[r-pinyinBMPStart]]
	}
	if r < 0 {
		return ""
	}
	if i, ok := slices.BinarySearch(pinyinExtRunes, uint32(r)); ok {
		return pinyinSyllables[pinyinExtIdx[i]]
	}
	return ""
}
