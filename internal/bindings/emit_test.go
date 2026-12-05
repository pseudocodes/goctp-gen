package bindings

import (
	"strings"
	"testing"

	"github.com/pseudocodes/goctp-gen/internal/header"
)

func TestLayoutVariantsAndDuplicateTarget(t *testing.T) {
	g := New("example.org/p/internal/goctp")
	path := "ctp_purego/md_bindings.go"
	original := []byte("package ctp_purego\nconst firstSlot = 0\n")
	reordered := []byte("package ctp_purego\nconst firstSlot = 1\n")
	for _, target := range []string{"linux-amd64", "darwin-arm64", "linux-amd64"} {
		if err := g.addFile(path, target, original); err != nil {
			t.Fatal(err)
		}
		g.targets[target] = ""
	}
	g.targets["windows-amd64"] = ""
	if err := g.addFile(path, "windows-amd64", reordered); err != nil {
		t.Fatal(err)
	}
	if err := g.addFile(path, "linux-amd64", reordered); err == nil {
		t.Fatal("mixed two SDK layouts on the same target")
	}
	out, e := g.Files()
	if e != nil {
		t.Fatal(e)
	}
	for name, want := range map[string]string{"ctp_purego/md_bindings_layout1.go": "linux && amd64", "ctp_purego/md_bindings_layout2.go": "windows && amd64"} {
		if !strings.Contains(string(out[name]), want) {
			t.Fatal(name, want)
		}
	}
}

func TestTraderDefaultAndCallbackAreHeaderDriven(t *testing.T) {
	source := `
class CThostFtdcTraderSpi {
public:
    virtual void OnSample(int code, bool last) {};
};
class CThostFtdcTraderApi {
public:
    static CThostFtdcTraderApi* CreateFtdcTraderApi(const char* pszFlowPath, bool bIsProductionMode);
    static const char* GetApiVersion();
    virtual void RegisterSpi(CThostFtdcTraderSpi* spi) = 0;
    virtual void SubscribePrivateTopic(THOST_TE_RESUME_TYPE mode, int position = 7) = 0;
    virtual void Release() = 0;
};
`
	api, e := header.ParseAPI([]byte(source), "linux-amd64", "Trader")
	if e != nil {
		t.Fatal(e)
	}
	r, e := newRole(api, "example.org/p/internal/goctp", header.Model{})
	if e != nil {
		t.Fatal(e)
	}
	out, e := r.renderPurego()
	if e != nil {
		t.Fatal(e)
	}
	bindings := string(out["ctp_purego/trader_bindings.go"])
	for _, want := range []string{"seqNo := int32(7)", "OnSample(int(code), last != 0)", "example.org/p/internal/goctp/thost"} {
		if !strings.Contains(bindings, want) {
			t.Fatal("missing", want)
		}
	}
	// Changing a default or declaration in the SDK changes the next output,
	// without an entry in a handwritten list of callbacks or virtual slots.
	api.Callbacks[0].Name = "OnUpdated"
	api.Methods[1].Params = api.Methods[1].Params[:1]
	r, e = newRole(api, r.Import, header.Model{})
	if e != nil {
		t.Fatal(e)
	}
	out, e = r.renderPurego()
	if e != nil {
		t.Fatal(e)
	}
	public, e := r.interfaceFile()
	if e != nil {
		t.Fatal(e)
	}
	iface := string(public)
	if strings.Contains(iface, "...int") || !strings.Contains(iface, "OnUpdated(code int, last bool)") {
		t.Fatal(iface)
	}
}
