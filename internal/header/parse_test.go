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

func TestParseNamespaceAndDerivatives(t *testing.T) {
	data := []byte(`#ifndef SOPT_TYPES_H
#define SOPT_TYPES_H
namespace ctp_sopt {
typedef char TName[80 + 1];
typedef char TName[81];
typedef long long TBigVol;
///TThostFtdcOrderFlagType是一个报单标志类型
#define THOST_FTDC_SELFTRADE_Avoid '1'
typedef char TThostFtdcOrderFlagType[21];
///TThostFtdcOperateType是一个业务操作类型
typedef char TThostFtdcOperateType;
#define THOST_FTDC_OP_ADD '1'
#define THOST_FTDC_OP_DEL '2'
///TFtdcOffsetTypeType是一个对冲类型类型
#define THOST_FTDC_OT_OPT '1'
typedef char TThostFtdcOffsetTypeType;
}
using namespace ctp_sopt;
#endif
`)
	rec := []byte(`namespace ctp_sopt {
struct CRow {
	TName Name;
	TBigVol Vol;
	unsigned int Tgid;
};
}
using namespace ctp_sopt;
`)
	m, err := Parse(data, rec, "linux-amd64")
	if err != nil {
		t.Fatal(err)
	}
	if m.Namespace != "ctp_sopt" {
		t.Fatalf("namespace = %q, want ctp_sopt", m.Namespace)
	}
	if len(m.Types) != 5 {
		t.Fatalf("got %d types, want 5: %+v", len(m.Types), m.Types)
	}
	if m.Types[0].Length != 81 || m.Types[1].Base != "long long" {
		t.Fatalf("unexpected types: %+v", m.Types[:2])
	}
	if len(m.Types[3].Constants) != 2 || m.Types[3].Name != "TThostFtdcOperateType" {
		t.Fatalf("post-typedef constants not attached to TThostFtdcOperateType: %+v", m.Types[3])
	}
	if len(m.Types[4].Constants) != 1 || m.Types[4].Name != "TThostFtdcOffsetTypeType" {
		t.Fatalf("unexpected constants on TThostFtdcOffsetTypeType: %+v", m.Types[4])
	}
	if len(m.Structs) != 1 || m.Structs[0].Fields[2].Type != "unsigned int" {
		t.Fatalf("unexpected struct: %+v", m.Structs)
	}
	if _, err := Parse(data, []byte("struct CRow { TName Name; };"), "linux-amd64"); err == nil {
		t.Fatal("accepted mismatched namespaces")
	}
	if _, err := Parse([]byte("typedef char T[4]; typedef char T[8];"), nil, "linux-amd64"); err == nil {
		t.Fatal("accepted conflicting duplicate typedef")
	}
}
