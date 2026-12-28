package epub

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/htmlindex"
)

var (
	errInvalidUTF16       = errors.New("invalid UTF-16 encoding")
	errUnsupportedCharset = errors.New("unsupported XML charset")
)

// newXMLDecoder prepares an XML decoder that accepts UTF-8, UTF-16 with or
// without a BOM, and encodings declared in the XML prolog. Unknown or invalid
// encoding names still fail rather than being guessed.
func newXMLDecoder(data []byte) (*xml.Decoder, error) {
	src, utf16Decoded, err := prepareXMLBytes(data)
	if err != nil {
		return nil, err
	}
	dec := xml.NewDecoder(bytes.NewReader(src))
	dec.CharsetReader = xmlCharsetReader(utf16Decoded)
	return dec, nil
}

func prepareXMLBytes(data []byte) ([]byte, bool, error) {
	switch {
	case bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}):
		return data[3:], false, nil
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		out, err := decodeUTF16(data[2:], false)
		return out, true, err
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		out, err := decodeUTF16(data[2:], true)
		return out, true, err
	}
	if len(data) >= 4 {
		// XML's UTF-16 autodetection patterns start with 00 3C 00 3F for
		// big-endian or 3C 00 3F 00 for little-endian. Alternating zero
		// bytes detect declaration-free UTF-16 documents too.
		if data[0] == 0 && data[2] == 0 && data[1] != 0 && data[3] != 0 {
			out, err := decodeUTF16(data, false)
			return out, true, err
		}
		if data[1] == 0 && data[3] == 0 && data[0] != 0 && data[2] != 0 {
			out, err := decodeUTF16(data, true)
			return out, true, err
		}
	}
	return data, false, nil
}

func decodeUTF16(data []byte, littleEndian bool) ([]byte, error) {
	if len(data)%2 != 0 {
		return nil, fmt.Errorf("%w: odd byte length", errInvalidUTF16)
	}
	if len(data) == 0 {
		return []byte{}, nil
	}
	units := make([]uint16, len(data)/2)
	var order binary.ByteOrder = binary.BigEndian
	if littleEndian {
		order = binary.LittleEndian
	}
	for i := range units {
		units[i] = order.Uint16(data[i*2 : i*2+2])
	}
	for i := 0; i < len(units); i++ {
		switch u := units[i]; {
		case 0xd800 <= u && u <= 0xdbff:
			if i+1 >= len(units) || units[i+1] < 0xdc00 || units[i+1] > 0xdfff {
				return nil, fmt.Errorf("%w: unpaired high surrogate", errInvalidUTF16)
			}
			i++
		case 0xdc00 <= u && u <= 0xdfff:
			return nil, fmt.Errorf("%w: unpaired low surrogate", errInvalidUTF16)
		}
	}
	runes := utf16.Decode(units)
	out := make([]byte, 0, len(data))
	for _, r := range runes {
		out = utf8.AppendRune(out, r)
	}
	return out, nil
}

func xmlCharsetReader(utf16Decoded bool) func(string, io.Reader) (io.Reader, error) {
	return func(charset string, input io.Reader) (io.Reader, error) {
		enc, err := htmlindex.Get(charset)
		if err != nil {
			return nil, fmt.Errorf("%w %q", errUnsupportedCharset, charset)
		}
		if utf16Decoded {
			// The BOM or UTF-16 byte pattern already determined the byte
			// order; the payload is UTF-8 now even if the prolog still names
			// UTF-16.
			return input, nil
		}
		return enc.NewDecoder().Reader(input), nil
	}
}
