package sdk

import (
	"bytes"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestNormalize(t *testing.T) {
	text := "/// 合约代码\r\ntypedef char Name[4];\r\n"
	gbk, e := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(text))
	if e != nil {
		t.Fatal(e)
	}
	gb4, e := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("𠮷"))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		enc  string
		b    []byte
		want string
	}{{"auto", gbk, text}, {"gbk", gbk, text}, {"auto", append([]byte{0xef, 0xbb, 0xbf}, []byte(text)...), text}, {"gb18030", gb4, "𠮷"}, {"auto", gb4, "𠮷"}} {
		b, _, e := Normalize(tc.b, tc.enc)
		if e != nil || string(b) != strings.ReplaceAll(tc.want, "\r\n", "\n") {
			t.Fatalf("%s: %q %v", tc.enc, b, e)
		}
	}
	for _, b := range [][]byte{{'x', 0x81}, {'x', 0x81, 0x30}, {'x', 0xff}} {
		if _, _, err := Normalize(b, "gbk"); err == nil || !strings.Contains(err.Error(), "byte 1") {
			t.Errorf("%x: %v", b, err)
		}
	}
	if _, _, e := Normalize([]byte{0xff}, "utf-8"); e == nil {
		t.Fatal("invalid UTF-8 accepted")
	}
	if b, _, e := Normalize([]byte("ascii"), "auto"); e != nil || !bytes.Equal(b, []byte("ascii")) {
		t.Fatal(b, e)
	}
}
