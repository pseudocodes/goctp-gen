package sdk

import (
	"bytes"
	"fmt"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// Normalize handles individual files so mixed UTF-8/GBK SDK packages work.
// x/text may replace malformed bytes without returning an error; validate each
// offending input unit before accepting its replacement character.
func Normalize(raw []byte, encoding string) ([]byte, string, error) {
	if encoding == "" {
		encoding = "auto"
	}
	bom := []byte{0xef, 0xbb, 0xbf}
	if encoding == "auto" {
		if bytes.HasPrefix(raw, bom) || utf8.Valid(raw) {
			encoding = "utf-8"
		} else {
			if data, enc, err := Normalize(raw, "gbk"); err == nil {
				return data, enc, nil
			}
			encoding = "gb18030"
		}
	}
	var data []byte
	switch encoding {
	case "utf-8":
		data = bytes.TrimPrefix(raw, bom)
		for i := 0; i < len(data); {
			r, n := utf8.DecodeRune(data[i:])
			if r == utf8.RuneError && n == 1 {
				return nil, "", fmt.Errorf("invalid UTF-8 at byte %d", i+len(raw)-len(data))
			}
			i += n
		}
	case "gbk", "gb18030":
		codec := simplifiedchinese.GBK
		if encoding == "gb18030" {
			codec = simplifiedchinese.GB18030
		}
		decoded, err := codec.NewDecoder().Bytes(raw)
		if err != nil {
			return nil, "", err
		}
		if bytes.Contains(decoded, []byte(string(utf8.RuneError))) {
			for i := 0; i < len(raw); {
				n := 1
				if raw[i] >= 0x81 {
					n = 2
					if encoding == "gb18030" && i+1 < len(raw) && raw[i+1] >= '0' && raw[i+1] <= '9' {
						n = 4
					}
				}
				if i+n > len(raw) {
					return nil, "", fmt.Errorf("incomplete %s at byte %d", encoding, i)
				}
				part, _ := codec.NewDecoder().Bytes(raw[i : i+n])
				if bytes.Contains(part, []byte(string(utf8.RuneError))) {
					roundtrip, e := codec.NewEncoder().Bytes(part)
					if e != nil || !bytes.Equal(roundtrip, raw[i:i+n]) {
						return nil, "", fmt.Errorf("invalid %s at byte %d", encoding, i)
					}
				}
				i += n
			}
		}
		data = decoded
	default:
		return nil, "", fmt.Errorf("unknown encoding %q", encoding)
	}
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	return bytes.ReplaceAll(data, []byte("\r"), []byte("\n")), encoding, nil
}
