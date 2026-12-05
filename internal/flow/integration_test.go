package flow

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pseudocodes/goctp-gen/internal/compare"
	"github.com/pseudocodes/goctp-gen/internal/config"
	"github.com/pseudocodes/goctp-gen/internal/header"
	"github.com/pseudocodes/goctp-gen/internal/sdk"
	"github.com/pseudocodes/goctp-gen/internal/thost"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func configFor(t *testing.T) config.Config {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "goctp-gen.yaml")
	if e := os.WriteFile(p, []byte("schema: 1\nproject:\n  parentModule: example.com/demo\n"), 0644); e != nil {
		t.Fatal(e)
	}
	c, e := config.Load(p)
	if e != nil {
		t.Fatal(e)
	}
	return c
}

func TestRealSDK(t *testing.T) {
	repo := os.Getenv("GOCTP_GEN_GO2CTP")
	if repo == "" {
		t.Skip("set GOCTP_GEN_GO2CTP to a local go2ctp 6.7.13 checkout")
	}
	cs, e := sdk.Detect(filepath.Join(repo, "ctp/lib"))
	if e != nil {
		t.Fatal(e)
	}
	var linux sdk.Candidate
	targets := map[string]bool{}
	for _, c := range cs {
		if c.Version != "6.7.13" || len(c.Libraries) != 2 {
			t.Fatal(c)
		}
		targets[c.Target] = true
		if c.Target == "linux-amd64" {
			linux = c
		}
	}
	if !targets["linux-amd64"] || !targets["darwin-amd64+arm64"] {
		t.Fatal(targets)
	}
	conf := configFor(t)
	lock, e := sdk.Import(cs, conf.Output, "auto", "")
	if e != nil {
		t.Fatal(e)
	}
	out, e := Generate(conf, false)
	if e != nil {
		t.Fatal(e)
	}
	if out.Structs != 516 || out.Types != 845 || out.Constants != 1350 || len(out.Excluded) != 9 {
		t.Fatalf("unexpected baseline: %d/%d/%d/%v", out.Structs, out.Types, out.Constants, out.Excluded)
	}
	base := filepath.Join(repo, "thost")
	gen := filepath.Join(conf.Output, "thost")
	reports, e := compare.Directories(base, gen)
	if e != nil {
		t.Fatal(e)
	}
	for _, r := range reports {
		if len(r.Differences) > 0 {
			t.Fatalf("%s: %v", r.File, r.Differences)
		}
		t.Logf("%s: %d declarations match", r.File, r.Declarations)
	}
	if _, e = sdk.Import(cs, conf.Output, "auto", ""); e != nil {
		t.Fatal(e)
	}
	if _, e = Generate(conf, true); e != nil {
		t.Fatal(e)
	}
	compareRuntime(t, base, gen)

	// Feed the full real Linux headers through the GBK branch rather than testing
	// only the already-normalized headers that go2ctp checks into Git.
	rawSDK := t.TempDir()
	hs, e := filepath.Glob(filepath.Join(linux.Directory, "*.h"))
	if e != nil {
		t.Fatal(e)
	}
	for _, p := range hs {
		b, e := os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
		gb, e := simplifiedchinese.GBK.NewEncoder().Bytes(b)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(rawSDK, filepath.Base(p)), gb, 0644); e != nil {
			t.Fatal(e)
		}
	}
	for _, lib := range linux.Libraries {
		b, e := os.ReadFile(filepath.Join(linux.Directory, lib.Path))
		if e != nil {
			t.Fatal(e)
		}
		n := strings.Replace(filepath.Base(lib.Path), "_se.so", "_sm.so", 1)
		if e = os.WriteFile(filepath.Join(rawSDK, n), b, 0644); e != nil {
			t.Fatal(e)
		}
	}
	gs, e := sdk.Detect(rawSDK)
	if e != nil || len(gs) != 1 || gs[0].Variant != "sm" {
		t.Fatal(gs, e)
	}
	cfg2 := configFor(t)
	l2, e := sdk.Import(gs, cfg2.Output, "gbk", "")
	if e != nil {
		t.Fatal(e)
	}
	for _, entry := range lock.Entries {
		if entry.Target == linux.Target {
			for i, h := range entry.Headers {
				g := l2.Entries[0].Headers[i]
				if h.SHA256 != g.SHA256 || g.Encoding != "gbk" {
					t.Fatal(g)
				}
			}
		}
	}
	// Regeneration uses only imported assets after removing the temporary source directory.
	if e = os.RemoveAll(rawSDK); e != nil {
		t.Fatal(e)
	}
	out2, e := Generate(cfg2, false)
	if e != nil {
		t.Fatal(e)
	}
	if out2.Types != 845 || out2.Structs != 516 {
		t.Fatal("GBK generation incomplete")
	}
	origData, e := os.ReadFile(filepath.Join(linux.Directory, sdk.DataHeader))
	if e != nil {
		t.Fatal(e)
	}
	origStruct, e := os.ReadFile(filepath.Join(linux.Directory, sdk.StructHeader))
	if e != nil {
		t.Fatal(e)
	}
	input, e := header.Parse(origData, origStruct, linux.Target)
	if e != nil {
		t.Fatal(e)
	}
	orig, e := thost.Render(input, linux.Version, "go2ctp")
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(orig.Data, out2.Data) || !bytes.Equal(orig.Struct, out2.Struct) {
		t.Fatal("GBK and UTF-8 headers produced different files")
	}
	cfg2.Profile = "sdk"
	full, e := Generate(cfg2, false)
	if e != nil || full.Structs != 519 || full.Constants != 1353 || full.Fields != 5666 {
		t.Fatalf("SDK view: %d/%d/%d: %v", full.Structs, full.Constants, full.Fields, e)
	}
	p := filepath.Join(cfg2.Output, "api", l2.Entries[0].Root, "include", sdk.DataHeader)
	if e = os.WriteFile(p, []byte("changed"), 0644); e != nil {
		t.Fatal(e)
	}
	if _, e = Generate(cfg2, false); e == nil || !strings.Contains(e.Error(), "SHA-256") {
		t.Fatal("tampering was not detected", e)
	}
}

// Compile the original and generated files as separate packages in one consumer.
// Exercise every exported String/GBString method and each struct's real Go layout.
func compareRuntime(t *testing.T, base, gen string) {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, b []byte) {
		t.Helper()
		p := filepath.Join(dir, name)
		if e := os.MkdirAll(filepath.Dir(p), 0755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p, b, 0644); e != nil {
			t.Fatal(e)
		}
	}
	write("go.mod", []byte("module example.com/proof\n\ngo 1.20\nrequire golang.org/x/text v0.12.0\n"))
	sums, e := os.ReadFile("../../go.sum")
	if e != nil {
		t.Fatal(e)
	}
	write("go.sum", sums)
	var names []string
	for _, name := range []string{"ctp_datatype.go", "ctp_struct.go"} {
		for pkg, src := range map[string]string{"golden": base, "generated": gen} {
			b, e := os.ReadFile(filepath.Join(src, name))
			if e != nil {
				t.Fatal(e)
			}
			write(pkg+"/"+name, b)
			if pkg == "golden" {
				f, e := parser.ParseFile(token.NewFileSet(), "baseline.go", b, 0)
				if e != nil {
					t.Fatal(e)
				}
				for _, d := range f.Decls {
					if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.TYPE {
						for _, s := range gd.Specs {
							n := s.(*ast.TypeSpec).Name.Name
							names = append(names, n)
						}
					}
				}
			}
		}
	}
	var code bytes.Buffer
	fmt.Fprint(&code, `package proof
import ("reflect";"testing"; g "example.com/proof/generated"; b "example.com/proof/golden")
func TestParity(t *testing.T){ for _,pair:=range [][2]reflect.Type{
`)
	for _, n := range names {
		fmt.Fprintf(&code, "{reflect.TypeOf((*g.%s)(nil)).Elem(),reflect.TypeOf((*b.%s)(nil)).Elem()},\n", n, n)
	}
	fmt.Fprint(&code, `}{ x,y:=pair[0],pair[1];if x.Size()!=y.Size()||x.Align()!=y.Align(){t.Fatal(x.Name(),"size/align")}
 if x.Kind()==reflect.Struct {for i:=0;i<x.NumField();i++{if x.Field(i).Offset!=y.Field(i).Offset{t.Fatal(x.Name(),x.Field(i).Name)}};continue}
 v,w:=reflect.New(x).Elem(),reflect.New(y).Elem()
 for i:=0;i<256;i++{
 switch x.Kind(){case reflect.Uint8:v.SetUint(uint64(i));w.SetUint(uint64(i));case reflect.Float64:v.SetFloat(float64(i-60)/7);w.SetFloat(v.Float());case reflect.Array: for j,c:=range []byte{0xd6,0xd0,0,byte(i)}{if j<x.Len(){v.Index(j).SetUint(uint64(c));w.Index(j).SetUint(uint64(c))}};case reflect.String:codes:=[]string{"102001","102002","202001","202002","?"}; v.SetString(codes[i%len(codes)]);w.SetString(v.String())}
 for j:=0;j<v.NumMethod();j++{m:=x.Method(j).Name;if v.MethodByName(m).Call(nil)[0].String()!=w.MethodByName(m).Call(nil)[0].String(){t.Fatal(x.Name(),m,i)}}
 if x.Kind()==reflect.Array||v.NumMethod()==0{break}
 }
}}`)
	write("parity_test.go", code.Bytes())
	cmd := exec.Command("go", "test", "-mod=readonly", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off", "GOPROXY=off")
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("consumer build / parity: %v\n%s", e, b)
	}
}
