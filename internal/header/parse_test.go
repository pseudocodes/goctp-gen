package header

import (
	"strings"
	"testing"
)

func TestParseGroupsAndConditionalLayout(t *testing.T) {
	data := []byte(`#ifndef TYPES
#define TYPES
enum Example { Zero = 0, One };
/// TFtdcExchangePropertyType是一个交易所属性类型
////////////////////
/// 正常 交易
#define THOST_FTDC_EXP_Normal '0'
typedef char TStatus;
#if defined(_WIN64)
typedef short TCount;
#else
typedef int TCount;
#endif
typedef char TName[4];
#endif
`)
	rec := []byte("/// 成交报单\nstruct Row { TStatus status; TName Name; TCount Count; };")
	for target, want := range map[string]string{"windows-amd64": "short", "linux-amd64": "int"} {
		m, e := Parse(data, rec, target)
		if e != nil {
			t.Fatal(e)
		}
		if m.Types[1].Doc != "交易所属性类型" || m.Types[1].Constants[0].Doc != "正常 交易" || m.Types[2].Base != want || m.Types[3].Length != 4 || len(m.Structs[0].Fields) != 3 {
			t.Fatalf("%+v", m)
		}
	}
}
func TestUnsupportedDoesNotDisappear(t *testing.T) {
	for _, bad := range []string{"typedef long TY;", "struct Other {int bit:1;};", "#pragma pack(1)\n", "typedef int T[x];", "#if X\n", "/* missing"} {
		if _, e := Parse([]byte(bad), nil, "linux-amd64"); e == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if _, e := Parse([]byte("typedef int T;"), []byte("struct A { U x; };"), "linux-amd64"); e == nil || !strings.Contains(e.Error(), "unknown field type") {
		t.Fatal(e)
	}
}
