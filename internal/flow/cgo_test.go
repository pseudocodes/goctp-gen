package flow

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/pseudocodes/goctp-gen/internal/config"
	"github.com/pseudocodes/goctp-gen/internal/sdk"
)

// TestGeneratedCGO builds real executables, checks their loader metadata, and
// removes the temporary SDK directory to distinguish launch-time dependencies
// from dlopen. Set GOCTP_GEN_CGO_LOOPBACK=1 to exercise the vendor worker threads.
func TestGeneratedCGO(t *testing.T) {
	repo := os.Getenv("GOCTP_GEN_GO2CTP")
	if repo == "" {
		t.Skip("set GOCTP_GEN_GO2CTP to the 6.7.13 go2ctp checkout")
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("Unix cgo backends")
	}
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	if e := os.WriteFile(cfg, []byte("schema: 1\nproject: {mode: standalone, module: example.org/consumer/goctp}\noutput: generated\nbackends: [ctp, ctp_dyn]\n"), 0644); e != nil {
		t.Fatal(e)
	}
	c, e := config.Load(cfg)
	if e != nil {
		t.Fatal(e)
	}
	cs, e := sdk.Detect(filepath.Join(repo, "ctp/lib"))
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
	if _, e = Generate(c, true); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(c.Output, "ctp_purego")); !os.IsNotExist(e) {
		t.Fatal("unexpected purego output", e)
	}
	mod, e := os.ReadFile(filepath.Join(c.Output, "go.mod"))
	if e != nil || bytes.Contains(mod, []byte("ebitengine")) {
		t.Fatal("cgo-only dependencies", e)
	}
	for _, name := range []string{"mdapi.go", "traderapi.go"} {
		a := interfaceShape(t, filepath.Join(repo, "thost", name))
		b := interfaceShape(t, filepath.Join(c.Output, "thost", name))
		if strings.Join(a, "\n") != strings.Join(b, "\n") {
			t.Fatal(name, "interface mismatch")
		}
	}
	var include string
	libs := map[string]string{}
	for _, en := range lock.Entries {
		if strings.HasPrefix(en.Target, runtime.GOOS+"-") {
			include = filepath.Join(c.Output, "api", en.Root, "include")
			for _, l := range en.Libraries {
				libs[l.Role] = filepath.Join(c.Output, "api", en.Root, l.Path)
			}
		}
	}
	if len(libs) != 2 {
		t.Fatal("missing native test SDK libraries")
	}
	env := append(os.Environ(), "CGO_ENABLED=1", "GOWORK=off", "CTP_MD_LIBRARY="+libs["md"], "CTP_TRADER_LIBRARY="+libs["trader"])
	nativeLoop, e := os.ReadFile(filepath.Join(repo, "ctp_purego/loopback_test.go"))
	if e != nil {
		t.Fatal(e)
	}
	exes := map[string]string{}
	for _, backend := range c.Backends {
		body := strings.Replace(string(nativeLoop), "package ctp_purego", "package "+backend, 1)
		if backend == "ctp" {
			body = strings.ReplaceAll(body, "MdDynamicLibPath(lib), ", "")
			body = strings.ReplaceAll(body, "TraderDynamicLibPath(lib), ", "")
		} else {
			copyReferenceTests(t, repo, c, backend, include, []string{"fixture_test.go", "traderapi_test.go", "testdata/md_fixture.cpp", "testdata/trader_fixture.cpp"})
			body += `
func TestInvalidDynamicPath(t *testing.T) {
 defer func(){ if recover()==nil{t.Fatal("missing shared library accepted")} }()
 CreateMdApi(MdDynamicLibPath(t.TempDir()+"/missing.so"))
}
`
		}
		if e = os.WriteFile(filepath.Join(c.Output, backend, "loopback_test.go"), []byte(body), 0644); e != nil {
			t.Fatal(e)
		}
		exe := filepath.Join(dir, backend)
		exes[backend] = exe
		cmd := exec.Command("go", "test", "-mod=readonly", "-c", "-o", exe, "./"+backend)
		cmd.Dir = c.Output
		cmd.Env = env
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("build %s: %v\n%s", backend, e, b)
		}
		imports, e := importedLibraries(exe)
		if e != nil {
			t.Fatal(e)
		}
		t.Logf("%s imports: %v", backend, imports)
		for _, lib := range libs {
			found := false
			for _, dep := range imports {
				if filepath.Base(dep) == filepath.Base(lib) {
					found = true
				}
			}
			if found != (backend == "ctp") {
				t.Fatalf("%s: unexpected binding for %s", backend, lib)
			}
		}
		run := exec.Command(exe, "-test.v", "-test.timeout=60s")
		if os.Getenv("GOCTP_GEN_CGO_LOOPBACK") != "1" {
			run.Args = append(run.Args, "-test.run=InvalidDynamicPath|NativeThread|TraderBindings")
		}
		run.Env = env
		run.Dir = filepath.Join(c.Output, backend)
		if b, e := run.CombinedOutput(); e != nil {
			t.Fatalf("%s: %v\n%s", backend, e, b)
		} else {
			t.Logf("%s: %s", backend, b)
		}
	}
	from := filepath.Join(c.Output, "api")
	if e = os.Rename(from, from+".away"); e != nil {
		t.Fatal(e)
	}
	for _, backend := range c.Backends {
		cmd := exec.Command(exes[backend], "-test.run=^$")
		cmd.Dir = dir
		if b, e := cmd.CombinedOutput(); (e == nil) != (backend == "ctp_dyn") {
			t.Fatalf("%s launch without SDK libs: %v\n%s", backend, e, b)
		}
	}
	if os.Getenv("GOCTP_GEN_CGO_LOOPBACK") == "1" {
		probe := exec.Command(exes["ctp_dyn"], "-test.v", "-test.run=Loopback", "-test.timeout=60s")
		newMD := strings.Replace(libs["md"], from+string(os.PathSeparator), from+".away"+string(os.PathSeparator), 1)
		newTD := strings.Replace(libs["trader"], from+string(os.PathSeparator), from+".away"+string(os.PathSeparator), 1)
		probe.Env = append(os.Environ(), "CTP_MD_LIBRARY="+newMD, "CTP_TRADER_LIBRARY="+newTD)
		if b, e := probe.CombinedOutput(); e != nil {
			t.Fatalf("runtime loading relocated SDK: %v\n%s", e, b)
		}
	}
}

func importedLibraries(exe string) ([]string, error) {
	switch runtime.GOOS {
	case "darwin":
		f, e := macho.Open(exe)
		if e != nil {
			return nil, e
		}
		defer f.Close()
		return f.ImportedLibraries()
	case "linux":
		f, e := elf.Open(exe)
		if e != nil {
			return nil, e
		}
		defer f.Close()
		return f.ImportedLibraries()
	default:
		return nil, fmt.Errorf("unsupported platform %s", runtime.GOOS)
	}
}
