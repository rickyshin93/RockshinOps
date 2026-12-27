package clipboard

import (
	"encoding/binary"
	"errors"
	"unicode/utf8"
)

func clipboardTextFormat(format string) bool {
	return format == "txt" || format == "html" || format == "rtf"
}

// A rich entry contains a big-endian length, the original UTF-8 text, then
// the native representation. Both share one hash, quota and retention policy.
func (c clipboardContent) textParts() (plain, rich []byte, err error) {
	switch c.format {
	case "txt":
		plain = c.data
	case "html", "rtf", "png+txt", "tiff+txt", "jpeg+txt":
		if len(c.data) > 4 {
			n := int(binary.BigEndian.Uint32(c.data))
			if n > 0 && n < len(c.data)-4 {
				plain, rich = c.data[4:4+n], c.data[4+n:]
			}
		}
	}
	if len(plain) == 0 || !utf8.Valid(plain) {
		return nil, nil, errors.New("clipboard item has no valid plain text")
	}
	return plain, rich, nil
}

func (c clipboardContent) plainText() (clipboardContent, error) {
	plain, _, err := c.textParts()
	return clipboardContent{format: "txt", data: plain}, err
}
