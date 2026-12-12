// Package displays controls physical external monitors over DDC/CI.
package displays

import (
	"encoding/binary"
	"errors"
)

const (
	brightness     byte = 0x10
	volume         byte = 0x62
	vcpReplyHeader      = "\x6e\x88\x02"
)

type level struct{ current, max int }

func (l level) percent() *int {
	if l.max == 0 {
		return nil
	}
	n := (l.current*100 + l.max/2) / l.max
	return &n
}

func checksum(seed byte, data []byte) byte {
	for _, b := range data {
		seed ^= b
	}
	return seed
}

func getVCP(code byte) []byte {
	packet := []byte{0x51, 0x82, 1, code, 0}
	packet[4] = checksum(0x6e, packet[:4])
	return packet
}

func setVCP(code byte, value int) []byte {
	packet := []byte{0x51, 0x84, 3, code, byte(value >> 8), byte(value), 0}
	packet[6] = checksum(0x6e, packet[:6])
	return packet
}

var (
	errUnavailable = errors.New("unavailable")
	errUnsupported = errors.New("unsupported")
	errChanged     = errors.New("changed")
	errWrite       = errors.New("write")
)

func parseVCP(code byte, reply []byte) (level, error) {
	if len(reply) != 11 || string(reply[:3]) != vcpReplyHeader ||
		reply[4] != code || checksum(0x50, reply) != 0 {
		return level{}, errUnavailable
	}
	if reply[3] == 1 {
		return level{}, errUnsupported
	}
	l := level{int(binary.BigEndian.Uint16(reply[8:])), int(binary.BigEndian.Uint16(reply[6:]))}
	if reply[3] != 0 || l.max == 0 || l.current > l.max {
		return level{}, errUnavailable
	}
	return l, nil
}
