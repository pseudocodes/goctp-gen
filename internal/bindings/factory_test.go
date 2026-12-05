package bindings

import (
	"strings"
	"testing"

	"github.com/pseudocodes/goctp-gen/internal/header"
)

func factoryRole(t *testing.T, args string) role {
	t.Helper()
	h := `class CThostFtdcMdSpi {public: virtual void OnPing(int note) {};};
class CThostFtdcMdApi {public:
static CThostFtdcMdApi* CreateFtdcMdApi(` + args + `);
static const char* GetApiVersion(); virtual void Release()=0; virtual void RegisterSpi(CThostFtdcMdSpi* spi)=0; virtual int ReqStatus(int nCode)=0;};`
	a, e := header.ParseAPI([]byte(h), "linux-amd64", "Md")
	if e != nil {
		t.Fatal(e)
	}
	r, e := newRole(a, "example.org/app/goctp", header.Model{})
	if e != nil {
		t.Fatal(e)
	}
	return r
}

func TestFactoryOptionsFollowDeclaration(t *testing.T) {
	r := factoryRole(t, `short nShard, const char* pszFlowPath="", bool bIsMulticast=false, int nTimeout=-7, float fRatio=1.25f, const char* pszLabel=nullptr`)
	file, e := r.renderPurego()
	if e != nil {
		t.Fatal(e)
	}
	src := string(file["ctp_purego/mdapi.go"])
	for _, want := range []string{"func MdShard(value int16)", "func MdMultiCast(value bool)", "func MdTimeout(value int32)", "func MdRatio(value float32)", "func MdLabel(value string)", "a.argTimeout = -7", "a.argRatio = 1.25", "missing required option MdShard", "var create func(int16, *byte, bool, int32, float32, *byte)", "a.factoryString(a.argLabel, a.setMdLabel)"} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(src, "MdProductionMode") || strings.Contains(src, "MdCode(") {
		t.Fatal("option for absent factory or request parameter")
	}
	for _, pkg := range []string{"ctp", "ctp_dyn"} {
		files, e := r.renderCGO(pkg, "6.7.13", "factory", "version")
		if e != nil {
			t.Fatal(e)
		}
		if !strings.Contains(string(files[pkg+"/md_bridge.cc"]), "create(argShard, bridge->keepString(flowPath), argMultiCast, argTimeout, argRatio, bridge->keepString(argLabel))") {
			t.Fatal(pkg, "factory order")
		}
	}
}

func TestFactorySymbolsVerifyActualParameterTypes(t *testing.T) {
	for _, tc := range []struct{ args, itanium, msvc string }{
		{"", "v", "XZ"},
		{"const char* pszFlowPath, const bool bIsUsingUdp, const bool bIsMulticast", "PKcbb", "PEBD_N1@Z"},
		{"const char* pszFlowPath, const bool bIsUsingUdp, const bool bIsMulticast, bool bIsProductionMode", "PKcbbb", "PEBD_N1_N@Z"},
		{"const char* pszFlowPath, const char* pszLabel, int nTimeout, bool bOne, bool bTwo", "PKcS1_ibb", "PEBD0H_N1@Z"},
	} {
		r := factoryRole(t, tc.args)
		for _, o := range []string{"linux-amd64", "windows-amd64"} {
			f := "_ZN15CThostFtdcMdApi15CreateFtdcMdApiE" + tc.itanium
			v := "_ZN15CThostFtdcMdApi13GetApiVersionEv"
			if o == "windows-amd64" {
				f = "?CreateFtdcMdApi@CThostFtdcMdApi@@SAPEAV1@" + tc.msvc
				v = "?GetApiVersion@CThostFtdcMdApi@@SAPEBDXZ"
			}
			got, _, err := r.symbols(o, []string{v, f})
			if err != nil || got != f {
				t.Fatal(o, tc.args, f, err)
			}
			if _, _, err = r.symbols(o, []string{v, f + "x"}); err == nil {
				t.Fatal("mismatched ABI accepted")
			}
		}
	}
}

func TestFactoryInvalidOptions(t *testing.T) {
	for _, ps := range [][]header.Parameter{
		{{Name: "bIsReady", Type: "bool"}, {Name: "bReady", Type: "bool"}},
		{{Name: "pRecord", Type: "Custom*"}},
		{{Name: "nBad", Type: "short", Default: "65536"}},
	} {
		if _, e := factoryParams("Md", header.Method{Name: "CreateFtdcMdApi", Params: ps}, header.Model{}); e == nil {
			t.Fatalf("accepted %+v", ps)
		}
	}
}
