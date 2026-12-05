package flow

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/pseudocodes/goctp-gen/internal/config"
	"github.com/pseudocodes/goctp-gen/internal/header"
	"github.com/pseudocodes/goctp-gen/internal/sdk"
)

// Import all SDK targets into one output, then test the Go interface and native
// call on the host. GOCTP_GEN_SDK_677 points to the unpacked cross-platform release.
func TestLogin677(t *testing.T) {
	source := os.Getenv("GOCTP_GEN_SDK_677")
	if source == "" {
		t.Skip("set GOCTP_GEN_SDK_677 to the Linux, macOS and Windows SDK collection")
	}
	cs, e := sdk.Detect(source)
	if e != nil {
		t.Fatal(e)
	}
	c := configFor(t)
	c.Project.Mode = "standalone"
	c.Project.Module = "example.org/login677"
	c.Profile = "sdk"
	c.Backends = []string{"ctp", "ctp_dyn", "ctp_purego"}
	c.Interfaces = []string{"trader"}
	lock, e := sdk.Import(cs, c.Output, "auto", "")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Generate(c, false); e != nil {
		t.Fatal(e)
	}
	if _, e = Generate(c, true); e != nil {
		t.Fatal(e)
	}
	var include, lib string
	for _, en := range lock.Entries {
		if en.Version != "6.7.7" {
			t.Fatal(en.Version)
		}
		if strings.HasPrefix(en.Target, runtime.GOOS+"-") {
			dir := filepath.Join(c.Output, "api", en.Root)
			include = filepath.Join(dir, "include")
			for _, l := range en.Libraries {
				if l.Role == "trader" {
					lib = filepath.Join(dir, l.Path)
				}
			}
		}
	}
	if lib == "" {
		t.Fatal("missing host trader SDK")
	}
	checkLoginConsumer(t, c, lib, false)
	if runtime.GOOS == "windows" {
		return
	}
	// A disconnected official SDK can return before inspecting the payload.
	// This second provider compiles against the real header and checks every byte.
	fixture := loginFixture(t, include)
	c.Output = filepath.Join(t.TempDir(), "verified")
	fs, e := sdk.Detect(fixture)
	if e != nil {
		t.Fatal(e)
	}
	l, e := sdk.Import(fs, c.Output, "auto", "")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Generate(c, false); e != nil {
		t.Fatal(e)
	}
	entry := l.Entries[0]
	checkLoginConsumer(t, c, filepath.Join(c.Output, "api", entry.Root, entry.Libraries[0].Path), true)
}

func checkLoginConsumer(t *testing.T, c config.Config, lib string, fixture bool) {
	t.Helper()
	for _, backend := range c.Backends {
		if runtime.GOOS == "windows" && backend != "ctp_purego" {
			continue
		}
		path := filepath.Join(c.Output, backend)
		dyn := ""
		if backend != "ctp" {
			dyn = fmt.Sprintf("TraderDynamicLibPath(%q),", lib)
		}
		prefix := "package " + backend + "\nimport(\"testing\";\"os\";\"" + c.ImportPath() + "/thost\")\n"
		// Method expressions enforce exact arity, including the absence of a variadic escape hatch.
		for _, p := range []struct{ tag, sig, call string }{
			{"darwin", "int, int, []byte", "req, id, length, info"},
			{"linux || windows", "int", "req, id"},
		} {
			src := "//go:build " + p.tag + "\n\n" + prefix + "var _ func(thost.TraderApi,*thost.CThostFtdcReqUserLoginField," + p.sig + ") int = thost.TraderApi.ReqUserLogin\n" +
				"func TestLogin(t *testing.T){ a:=CreateTraderApi(" + dyn + "TraderFlowPath(t.TempDir()+string(os.PathSeparator)));defer a.Release();a.RegisterFront(\"tcp://127.0.0.1:1\");a.Init();req:=new(thost.CThostFtdcReqUserLoginField);req.BrokerID[0]='B'; call:=func(id,length int,info []byte)int{return a.ReqUserLogin(" + p.call + ")};\n"
			if fixture {
				src += `for i,data:=range [][]byte{{'A',0,'B','X'},nil,make([]byte,273)}{n:=[]int{3,0,273}[i];if i==2{data[272]=0xcd};if rc:=call(i+31,n,data);rc!=-(i+31){t.Fatalf("case %d: rc=%d",i,rc)}}`
				if p.tag == "darwin" {
					src += `
for _,n:=range []int{-1,2,274}{func(){defer func(){if recover()==nil{t.Fatal("bad length accepted",n)}}();data:=[]byte{1};if n==274{data=make([]byte,274)};call(99,n,data)}()}`
				}
			} else {
				src += `rc:=call(37,3,[]byte{'A',0,'B'});if rc>=0{t.Fatalf("expected a disconnected local front, got %d",rc)};t.Logf("official SDK %s, disconnected ReqUserLogin returned %d",a.GetApiVersion(),rc)`
			}
			src += "\n}\n"
			suffix := "short"
			if p.tag == "darwin" {
				suffix = "extended"
			}
			if e := os.WriteFile(filepath.Join(path, "login_"+suffix+"_test.go"), []byte(src), 0644); e != nil {
				t.Fatal(e)
			}
		}
		cgo := "1"
		if backend == "ctp_purego" {
			cgo = "0"
		}
		cmd := exec.Command("go", "test", "-mod=readonly", "-v", "-count=1", "-timeout=60s", "./"+backend)
		cmd.Dir = c.Output
		cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED="+cgo)
		b, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("%s fixture=%v: %v\n%s", backend, fixture, e, b)
		}
		t.Logf("%s fixture=%v: %s", backend, fixture, b)
	}
}

func loginFixture(t *testing.T, include string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{sdk.DataHeader, sdk.StructHeader, "ThostFtdcTraderApi.h"} {
		b, e := os.ReadFile(filepath.Join(include, name))
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(dir, name), b, 0644); e != nil {
			t.Fatal(e)
		}
	}
	h, e := os.ReadFile(filepath.Join(dir, "ThostFtdcTraderApi.h"))
	if e != nil {
		t.Fatal(e)
	}
	api, e := header.ParseAPI(h, runtime.GOOS+"-"+runtime.GOARCH, "Trader")
	if e != nil {
		t.Fatal(e)
	}
	var cpp strings.Builder
	cpp.WriteString("#include \"ThostFtdcTraderApi.h\"\n#include <cstring>\nclass Probe final:public CThostFtdcTraderApi {public:\n")
	for _, m := range api.Methods {
		var args []string
		for _, p := range m.Params {
			args = append(args, strings.ReplaceAll(p.Type, "constchar", "const char")+" "+p.Name)
		}
		result := strings.ReplaceAll(m.Result, "constchar", "const char")
		body := ""
		switch m.Result {
		case "int":
			body = "return 0;"
		case "constchar*":
			body = "return \"\";"
		}
		switch m.Name {
		case "Release":
			body = "delete this;"
		case "ReqUserLogin":
			body = `if(!pReqUserLoginField || pReqUserLoginField->BrokerID[0]!='B')return 100;`
			if runtime.GOOS == "darwin" {
				body += `
if (!systemInfo) return 101;
int expected = nRequestID==31 ? 3 : nRequestID==32 ? 0 : 273;
if (length!=expected) return 102;
for(int i=0;i<273;++i){
 unsigned char want = nRequestID==31 && i==0 ? 'A' : nRequestID==31 && i==2 ? 'B' : nRequestID==33 && i==272 ? 0xcd : 0;
 if(static_cast<unsigned char>(systemInfo[i])!=want) return 103;
}`
			}
			body += "return -nRequestID;"
		}
		fmt.Fprintf(&cpp, "%s %s(%s) override {%s}\n", result, m.Name, strings.Join(args, ","), body)
	}
	cpp.WriteString(`}; CThostFtdcTraderApi* CThostFtdcTraderApi::CreateFtdcTraderApi(const char*){return new Probe;}
const char* CThostFtdcTraderApi::GetApiVersion(){return "v6.7.7_20240716";}
`)
	if e = os.WriteFile(filepath.Join(dir, "probe.cc"), []byte(cpp.String()), 0644); e != nil {
		t.Fatal(e)
	}
	name := "thosttraderapi_se.so"
	args := []string{"-std=c++11", "-fPIC", "-shared"}
	if runtime.GOOS == "darwin" {
		name = "thosttraderapi_se.dylib"
		arch := map[string]string{"amd64": "x86_64", "arm64": "arm64"}[runtime.GOARCH]
		args = append(args, "-arch", arch, "-Wl,-install_name,@rpath/"+name)
	}
	cmd := exec.Command("c++", append(args, "probe.cc", "-o", name)...)
	cmd.Dir = dir
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("compile C++ fixture: %v\n%s", e, b)
	}
	return dir
}
