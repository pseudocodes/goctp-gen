package flow

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/pseudocodes/goctp-gen/internal/sdk"
)

// Test new factory options end to end, including whether a C++ object can
// still use its input string after the constructor has returned.
func TestFactoryParameterEvolution(t *testing.T) {
	if os.Getenv("GOCTP_GEN_VERIFY_FACTORY") == "" {
		t.Skip("set GOCTP_GEN_VERIFY_FACTORY=1 to compile the native fixture and consumers")
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Unix fixture")
	}
	cxx, e := exec.LookPath("c++")
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	put := func(root, name, body string) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(root, name), []byte(body), 0644); e != nil {
			t.Fatal(e)
		}
	}
	put(dir, sdk.DataHeader, "typedef int TCount;")
	put(dir, sdk.StructHeader, "struct Row { TCount size; };")
	put(dir, "ThostFtdcMdApi.h", `class CThostFtdcMdSpi {public: virtual void OnFrontConnected() {};};
class CThostFtdcMdApi {public:
    static CThostFtdcMdApi* CreateFtdcMdApi(short nShard, const char* pszFlowPath="", bool bIsUsingUdp=false, int nDepth=-7, double dScale=1.25, const char* pszLabel=nullptr);
    static const char* GetApiVersion();
    virtual void RegisterSpi(CThostFtdcMdSpi* s)=0;
    virtual int ReqStatus(int nExpected)=0;
    virtual const char* GetTradingDay()=0;
    virtual void Release()=0;
};`)
	put(dir, "factory.cc", `#include "ThostFtdcMdApi.h"
#include <cstring>
class TestMd final:public CThostFtdcMdApi {
public:
 int depth; const char* label;
 void RegisterSpi(CThostFtdcMdSpi*) override {}
 int ReqStatus(int n) override {return depth+n;}
 const char* GetTradingDay() override {return label?label:"null";}
 void Release() override {delete this;}
};
const char* CThostFtdcMdApi::GetApiVersion(){return "v6.7.13_20260225";}
CThostFtdcMdApi* CThostFtdcMdApi::CreateFtdcMdApi(short shard,const char* path,bool udp,int depth,double scale,const char* label){
 if(shard!=0 || !path || path[0] || (udp?scale!=3.5:scale!=1.25)) return nullptr;
 auto* api=new TestMd;api->depth=depth;api->label=label;return api;
}`)
	lib := "thostmduserapi_se.so"
	args := []string{"-std=c++11", "-fPIC", "-shared"}
	if runtime.GOOS == "darwin" {
		lib = "thostmduserapi_se.dylib"
		arch := map[string]string{"arm64": "arm64", "amd64": "x86_64"}[runtime.GOARCH]
		args = append(args, "-arch", arch, "-Wl,-install_name,@rpath/"+lib)
	}
	cmd := exec.Command(cxx, append(args, "factory.cc", "-o", lib)...)
	cmd.Dir = dir
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("fixture: %v\n%s", e, b)
	}
	c := configFor(t)
	c.Project.Mode = "standalone"
	c.Project.Module = "example.org/factory"
	c.Backends = []string{"ctp", "ctp_dyn", "ctp_purego"}
	c.Interfaces = []string{"md"}
	cs, e := sdk.Detect(dir)
	if e != nil {
		t.Fatal(e)
	}
	lock, e := sdk.Import(cs, c.Output, "auto", "")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Generate(c, false); e != nil {
		t.Fatal(e)
	}
	entry := lock.Entries[0]
	path := filepath.Join(c.Output, "api", entry.Root, entry.Libraries[0].Path)
	for _, backend := range c.Backends {
		dynamic := ""
		if backend != "ctp" {
			dynamic = fmt.Sprintf("MdDynamicLibPath(%q),", path)
		}
		code := `package BACKEND
import ("testing";"runtime")
func TestFactory(t *testing.T){
 a:=CreateMdApi(PATH MdShard(0));if a.ReqStatus(1)!=-6||a.GetTradingDay()!="null"{t.Fatal("default arguments")};a.Release()
 b:=CreateMdApi(PATH MdLabel(""),MdShard(0));if b.GetTradingDay()!=""{t.Fatal("empty string treated as null")};b.Release()
 c:=CreateMdApi(PATH MdScale(3.5),MdUsingUDP(true),MdShard(0),MdDepth(23),MdLabel("abc"))
 runtime.GC();if c.ReqStatus(1)!=24 || c.GetTradingDay()!="abc"{t.Fatal("explicit arguments")};c.Release()
 defer func(){if recover()==nil{t.Fatal("accepted missing required option")}}();CreateMdApi(PATH)
}`
		put(filepath.Join(c.Output, backend), "factory_test.go", strings.NewReplacer("BACKEND", backend, "PATH", dynamic).Replace(code))
	}
	for _, tc := range []struct {
		cgo      string
		packages []string
	}{{"0", []string{"./ctp_purego"}}, {"1", []string{"./ctp", "./ctp_dyn"}}} {
		cmd := exec.Command("go", append([]string{"test", "-mod=readonly", "-count=1"}, tc.packages...)...)
		cmd.Dir = c.Output
		cmd.Env = append(os.Environ(), "CGO_ENABLED="+tc.cgo, "GOWORK=off")
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("consumer: %v\n%s", e, b)
		}
	}
}
