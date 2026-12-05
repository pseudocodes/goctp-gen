package flow

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pseudocodes/goctp-gen/internal/config"
	"github.com/pseudocodes/goctp-gen/internal/sdk"
)

// This checks both generated thost interfaces against the independent go2ctp
// baseline, including method order, default-argument adapters and argument types.
func interfaceShape(t *testing.T, path string) []string {
	t.Helper()
	fs := token.NewFileSet()
	f, e := parser.ParseFile(fs, path, nil, 0)
	if e != nil {
		t.Fatal(e)
	}
	var result []string
	ast.Inspect(f, func(n ast.Node) bool {
		it, ok := n.(*ast.InterfaceType)
		if !ok {
			return true
		}
		for _, m := range it.Methods.List {
			fn := m.Type.(*ast.FuncType)
			for _, p := range fn.Params.List {
				p.Names = nil
			}
			var b bytes.Buffer
			if e := format.Node(&b, fs, fn); e != nil {
				t.Fatal(e)
			}
			result = append(result, m.Names[0].Name+" "+b.String())
		}
		return false
	})
	return result
}
func TestGeneratedPurego(t *testing.T) {
	repo := os.Getenv("GOCTP_GEN_GO2CTP")
	if repo == "" {
		t.Skip("set GOCTP_GEN_GO2CTP for the real generated-consumer test")
	}
	repo, e := filepath.Abs(repo)
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "goctp-gen.yaml")
	if e = os.WriteFile(cfgPath, []byte("schema: 1\nproject: {mode: standalone, module: example.org/consumer/goctp}\noutput: generated\nbackends: [ctp_purego]\n"), 0644); e != nil {
		t.Fatal(e)
	}
	c, e := config.Load(cfgPath)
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
	for _, n := range []string{"mdapi.go", "traderapi.go"} {
		got := interfaceShape(t, filepath.Join(c.Output, "thost", n))
		want := interfaceShape(t, filepath.Join(repo, "thost", n))
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: public API signatures/order differ", n)
		}
	}
	// Reuse the native fixture from the reference implementation against the
	// emitted package. No reference Go binding is linked into the consumer.
	var include string
	for _, en := range lock.Entries {
		if en.Target == "linux-amd64" {
			include = filepath.Join(c.Output, "api", en.Root, "include")
		}
	}
	copyReferenceTests(t, repo, c, "ctp_purego", include, []string{"fixture_test.go", "traderapi_test.go", "loopback_test.go", "mdapi_test.go", "testdata/md_fixture.cpp", "testdata/trader_fixture.cpp"})
	cmd := exec.Command("go", "test", "-mod=readonly", "-count=1", "-v", "./...")
	cmd.Dir = c.Output
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off")
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("generated consumer: %v\n%s", e, b)
	} else {
		t.Logf("generated consumer:\n%s", b)
	}
	c.Interfaces = []string{"md"}
	if _, e = Generate(c, true); e == nil {
		t.Fatal("check missed obsolete Trader bindings")
	}
	if _, e = Generate(c, false); e != nil {
		t.Fatal(e)
	}
	for _, n := range []string{"thost/traderapi.go", "ctp_purego/traderapi.go", "ctp_purego/trader_bindings.go"} {
		if _, e = os.Stat(filepath.Join(c.Output, n)); !os.IsNotExist(e) {
			t.Fatal("obsolete binding", n, e)
		}
	}
	c.Backends = nil
	if _, e = Generate(c, false); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(c.Output, "ctp_purego", "fixture_test.go")); e != nil {
		t.Fatal("user file was removed", e)
	}
}

// The optional second SDK regression checks a real ABI change without requiring
// either native library to run on the host which performs code generation.
func TestPurego6711(t *testing.T) {
	source := os.Getenv("GOCTP_GEN_SDK_6711")
	if source == "" {
		t.Skip("set GOCTP_GEN_SDK_6711 to the Linux 6.7.11 SDK")
	}
	c := configFor(t)
	c.Project.Mode = "standalone"
	c.Project.Module = "test.example/goctp"
	c.Backends = []string{"ctp_purego"}
	c.Profile = "sdk"
	cs, e := sdk.Detect(source)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = sdk.Import(cs, c.Output, "auto", ""); e != nil {
		t.Fatal(e)
	}
	if _, e = Generate(c, false); e != nil {
		t.Fatal(e)
	}
	for _, sig := range interfaceShape(t, filepath.Join(c.Output, "thost/traderapi.go")) {
		if strings.HasPrefix(sig, "SubscribePrivateTopic ") {
			if sig != "SubscribePrivateTopic func(THOST_TE_RESUME_TYPE)" {
				t.Fatal(sig)
			}
			cmd := exec.Command("go", "build", "-mod=readonly", "./...")
			cmd.Dir = c.Output
			cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64")
			if b, e := cmd.CombinedOutput(); e != nil {
				t.Fatalf("%v: %s", e, b)
			}
			return
		}
	}
	t.Fatal("missing SubscribePrivateTopic")
}

func copyReferenceTests(t *testing.T, repo string, c config.Config, backend, include string, names []string) {
	t.Helper()
	for _, name := range names {
		b, e := os.ReadFile(filepath.Join(repo, "ctp_purego", name))
		if e != nil {
			t.Fatal(e)
		}
		body := strings.ReplaceAll(string(b), "github.com/pseudocodes/go2ctp/thost", c.ImportPath()+"/thost")
		body = strings.ReplaceAll(body, `"../ctp/lib/v6.7.13_20260225_api_traderapi_se_linux64"`, fmt.Sprintf("%q", include))
		body = strings.ReplaceAll(body, "package ctp_purego", "package "+backend)
		path := filepath.Join(c.Output, backend, name)
		if e = os.MkdirAll(filepath.Dir(path), 0755); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(path, []byte(body), 0644); e != nil {
			t.Fatal(e)
		}
	}
}
