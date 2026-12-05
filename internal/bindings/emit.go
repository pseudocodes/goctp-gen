package bindings

import (
	"bytes"
	"embed"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"github.com/pseudocodes/goctp-gen/internal/header"
	"github.com/pseudocodes/goctp-gen/internal/sdk"
	"github.com/pseudocodes/goctp-gen/internal/thost"
)

//go:embed templates/*
var templates embed.FS
var roleTemplate = template.Must(template.ParseFS(templates, "templates/role.gotmpl", "templates/factory.gotmpl"))

type Generator struct {
	Backends        []string
	generated       map[string]bool
	Import          string
	Version         string
	needsStringList bool
	variants        map[string][]fileVariant
	targets         map[string]string // target -> verified symbol constants
	roles           map[string]string
}

func New(importPath string, backends ...string) *Generator {
	if len(backends) == 0 {
		backends = []string{"ctp_purego"}
	}
	return &Generator{Backends: backends, generated: map[string]bool{}, Import: importPath, variants: map[string][]fileVariant{}, targets: map[string]string{}, roles: map[string]string{}}
}

func (g *Generator) Add(root string, en sdk.Entry, target, profile string, kinds []string, data header.Model) error {
	var enabled []string
	for _, b := range g.Backends {
		if Supports(b, target) {
			enabled = append(enabled, b)
		}
	}
	if len(enabled) == 0 {
		return nil
	}
	if g.Version != "" && en.Version != g.Version {
		return fmt.Errorf("one generated backend requires one SDK version: %s vs %s", g.Version, en.Version)
	}
	g.Version = en.Version
	var symbols strings.Builder
	var libs []string
	for _, id := range kinds {
		kind := map[string]string{"md": "Md", "trader": "Trader"}[id]
		filename := "ThostFtdc" + kind + "Api.h"
		b, err := os.ReadFile(filepath.Join(root, "include", filename))
		if err != nil {
			return err
		}
		api, err := header.ParseAPI(b, target, kind)
		if err != nil {
			return fmt.Errorf("%s: %w", filename, err)
		}
		if api.Namespace != data.Namespace {
			return fmt.Errorf("%s: namespace %q disagrees with data headers %q", filename, api.Namespace, data.Namespace)
		}
		r, err := newRole(api, g.Import, data)
		if err != nil {
			return err
		}
		// Preserve the public trailing ...any on previously shipped two-argument
		// 6.7.11/6.7.13 wrappers. It never contributes a native argument.
		r.legacyLoginVariadic = en.Version == "6.7.11" || en.Version == "6.7.13"
		if err := thost.CheckNativeAPI(data, api, profile); err != nil {
			return err
		}
		lib := ""
		libBuild := ""
		for _, l := range en.Libraries {
			if l.Role == id {
				lib = l.Path
				libBuild = l.Build
				break
			}
		}
		roleVersion := sdk.ReleaseVersion(libBuild)
		if roleVersion == "" {
			roleVersion = en.Version
		}
		if !filepath.IsLocal(lib) {
			return fmt.Errorf("missing or invalid %s library for %s", kind, target)
		}
		locked := false
		for _, asset := range en.Assets {
			if asset.Path == lib {
				locked = true
				break
			}
		}
		if !locked {
			return fmt.Errorf("%s: library %s is outside the verified asset list", target, lib)
		}

		exports, err := sdk.Exports(filepath.Join(root, lib), target)
		if err != nil {
			return err
		}
		f, v, err := r.symbols(target, exports)
		if err != nil {
			return fmt.Errorf("%s (%s): %w", lib, target, err)
		}
		fmt.Fprintf(&symbols, "const %sFactoryName = %q\nconst %sVersionName = %q\nconst %sExpectedVersion = %q\n", id, f, id, v, id, roleVersion)
		g.needsStringList = g.needsStringList || r.HasStringList()
		libs = append(libs, lib)
		iface, err := r.interfaceFile()
		if err != nil {
			return fmt.Errorf("%s: %w", filename, err)
		}
		if err = g.addFile("thost/"+id+"api.go", target, iface); err != nil {
			return err
		}
		// Public signatures must agree. Identical method sets may nevertheless
		// have different native slot order on the selected platforms.
		shape := r.publicShape()
		if previous, ok := g.roles[id]; ok && previous != shape {
			return fmt.Errorf("%s: public %s interfaces differ for %s; use separate output roots", filename, kind, target)
		}
		g.roles[id] = shape
		for _, backend := range enabled {
			var generated map[string][]byte
			if backend == "ctp_purego" {
				generated, err = r.renderPurego()
			} else {
				generated, err = r.renderCGO(backend, roleVersion, f, v)
			}
			if err != nil {
				return fmt.Errorf("%s %s: %w", backend, filename, err)
			}
			for name, content := range generated {
				if err := g.addFile(name, target, content); err != nil {
					return err
				}
			}
			g.generated[backend] = true
		}

	}
	for _, backend := range enabled {
		if backend == "ctp_purego" {
			g.targets[target] = symbols.String()
			continue
		}
		body, err := cgoFlags(backend, target, en.Root, libs)
		if err != nil {
			return err
		}
		// Explicit build tags select the SDK used by the C++ compiler and linker.
		if err = g.addFile(backend+"/sdk_flags.go", target, body); err != nil {
			return err
		}
	}
	return nil
}

type fileVariant struct {
	body    []byte
	targets []string
}

func (g *Generator) addFile(name, target string, body []byte) error {
	match := -1
	for i, v := range g.variants[name] {
		same := bytes.Equal(withoutDocs(v.body), withoutDocs(body))
		for _, other := range v.targets {
			if other == target {
				if same {
					return nil
				}
				return fmt.Errorf("%s: conflicting layouts for %s; generate these SDKs separately", name, target)
			}
		}
		if same {
			match = i
		}
	}
	if match >= 0 {
		v := &g.variants[name][match]
		v.targets = append(v.targets, target)
	} else {
		g.variants[name] = append(g.variants[name], fileVariant{body: body, targets: []string{target}})
	}
	return nil
}

// The vendor ships slightly different Chinese comments in its platform packages.
func withoutDocs(b []byte) []byte {
	var out bytes.Buffer
	for _, line := range bytes.Split(b, []byte("\n")) {
		if !bytes.HasPrefix(bytes.TrimSpace(line), []byte("//")) {
			out.Write(line)
			out.WriteByte('\n')
		}
	}
	return out.Bytes()
}
func printDoc(w *bytes.Buffer, doc string) {
	if doc != "" {
		for _, line := range strings.Split(doc, "\n") {
			fmt.Fprintln(w, "//", line)
		}
	}
}
func formatted(source string) ([]byte, error) { return format.Source([]byte(source)) }
func (r role) renderPurego() (map[string][]byte, error) {
	var impl, cb, base, slots, fields, methods bytes.Buffer
	kind, id := r.Kind, r.ID
	fmt.Fprintf(&impl, "package ctp_purego\nimport (\"github.com/ebitengine/purego\"; %q)\n", r.Import+"/thost")
	fmt.Fprintf(&base, "type Base%sSpi struct{}\nvar _ thost.%sSpi = Base%sSpi{}\n", kind, kind, kind)
	fmt.Fprintf(&cb, "func make%sCallbacks() [%d]uintptr {return [...]uintptr{\n", kind, len(r.API.Callbacks))
	for _, m := range r.API.Callbacks {
		if m.Result != "void" {
			return nil, fmt.Errorf("%s: callback must return void", m.Name)
		}
		var native, args []string
		native = append(native, "this *"+id+"SPI")
		for _, p := range m.Params {
			t, e := r.goType(p.Type, true)
			if e != nil {
				return nil, e
			}
			arg := p.Name
			switch p.Type {
			case "int":
				arg = "int(" + arg + ")"
			case "bool":
				t = "uint8"
				arg += " != 0"
			default:
				if !strings.HasPrefix(t, "*thost.") {
					return nil, fmt.Errorf("%s: unsupported callback argument %s", m.Name, p.Type)
				}
			}

			native = append(native, p.Name+" "+t)
			args = append(args, arg)
		}
		sig, e := r.publicSignature(m, true)
		if e != nil {
			return nil, e
		}
		fmt.Fprintf(&base, "func (Base%sSpi) %s {}\n", kind, sig)
		fmt.Fprintf(&cb, "purego.NewCallback(func(%s)uintptr { if s,ok:=receivers.Load(this);ok{s.(thost.%sSpi).%s(%s)};return 0 }),\n", strings.Join(native, ","), kind, m.Name, strings.Join(args, ","))
	}
	fmt.Fprint(&cb, "}}\n")
	for _, m := range r.API.Methods {
		withInfo := extendedLogin(kind, m)
		var native, args []string
		native = append(native, "*"+id+"Object")
		args = append(args, "a.obj")
		for i, p := range m.Params {
			if p.Type == "char**" && !isStringListMethod(m) {
				return nil, fmt.Errorf("%s: unknown char** length contract", m.Name)
			}
			n, e := r.parameterType(m, i, true)
			if e != nil {
				return nil, e
			}
			native = append(native, n)

			arg := p.Name
			if p.Type == "int" || (withInfo && i == 2) {
				arg = "int32(" + arg + ")"
			}
			if withInfo && i == 3 {
				arg = "&ctpLoginBuffer[0]"
			}
			args = append(args, arg)
		}
		switch m.Result {
		case "int", "void", "constchar*":
		default:
			return nil, fmt.Errorf("%s: unsupported native return type %q", m.Name, m.Result)
		}
		result, e := r.goType(m.Result, true)
		if e != nil {
			return nil, e
		}
		fmt.Fprintf(&fields, "%s func(%s) %s\n", m.Name, strings.Join(native, ","), result)
		fmt.Fprintf(&slots, "&m.%s,\n", m.Name)
		call := "a.methods." + m.Name + "(" + strings.Join(args, ",") + ")"
		if m.Result == "int" {
			call = "int(" + call + ")"
		}
		if m.Result != "void" {
			call = "return " + call
		}
		if withInfo {
			call = loginBufferSetup(m) + call
		}
		if len(m.Params) > 0 && m.Params[0].Type == "char**" {
			if !isStringListMethod(m) {
				return nil, fmt.Errorf("%s: unsupported array/count contract", m.Name)
			}

			call = "return callStringList(a.obj,a.methods." + m.Name + "," + stringListParamName(m) + ")"
		}

		if m.Name == "SubscribePrivateTopic" && len(m.Params) == 2 && m.Params[1].Default != "" {
			defaultSeq, err := strconv.ParseInt(m.Params[1].Default, 0, 32)
			if !matches(m, "void", "THOST_TE_RESUME_TYPE", "int") || err != nil {
				return nil, fmt.Errorf("unsupported SubscribePrivateTopic default or signature")
			}

			call = "seqNo:=int32(" + strconv.FormatInt(defaultSeq, 10) + ");if len(seq)>0{seqNo=int32(seq[0])};a.methods.SubscribePrivateTopic(a.obj," + m.Params[0].Name + ",seqNo)"
		}
		if defVal, ok, err := optionalBoolInit(m); err != nil {
			return nil, err
		} else if ok {
			pName := m.Params[0].Name
			call = fmt.Sprintf("initArg:=%t;if len(%s)>0{initArg=%s[0]};a.methods.%s(a.obj,initArg)", defVal, pName, pName, m.Name)
		}
		sig, e := r.publicSignature(m, false)
		if e != nil {
			return nil, e
		}
		if m.Name != "Release" && m.Name != "RegisterSpi" {
			fmt.Fprintf(&methods, "func(a *%sApi) %s { %s }\n", kind, sig, call)
		}
	}
	fmt.Fprintf(&impl, "type %sMethods struct {\n%s}\nfunc(m *%sMethods) bind(v *[%d]uintptr){slots:=[...]any{\n%s};for i,t:=range slots{ purego.RegisterFunc(t,v[i]) }}\n", id, fields.String(), id, len(r.API.Methods), slots.String())
	impl.Write(methods.Bytes())
	impl.Write(cb.Bytes())
	impl.Write(base.Bytes())
	var lifecycle bytes.Buffer
	if e := roleTemplate.Execute(&lifecycle, r); e != nil {
		return nil, e
	}
	result := map[string][]byte{}
	for path, body := range map[string]string{"ctp_purego/" + id + "api.go": lifecycle.String(), "ctp_purego/" + id + "_bindings.go": impl.String()} {
		b, e := formatted(body)
		if e != nil {
			return nil, fmt.Errorf("format %s: %w", path, e)
		}
		result[path] = b
	}
	return result, nil
}

func (g *Generator) Files() (map[string][]byte, error) {
	result := map[string][]byte{}
	if len(g.generated) == 0 && len(g.targets) == 0 {
		return nil, fmt.Errorf("no SDK target supported by %v; ctp and ctp_dyn require Linux or macOS", g.Backends)
	}
	var all []string
	groups := map[string][]string{}
	add := func(path, tag string, body []byte) error {
		prefix := thost.Banner + "\n"
		if tag != "" {
			prefix += "//go:build " + tag + "\n\n"
		} // Keep the ownership marker first.
		if !strings.HasSuffix(path, ".go") {
			result[path] = append([]byte(prefix), body...)
			return nil
		}
		b, e := formatted(prefix + string(body))
		if e != nil {
			return e
		}
		result[path] = b
		return nil
	}
	sorted := make([]string, 0, len(g.targets))
	for t := range g.targets {
		sorted = append(sorted, t)
	}
	sort.Strings(sorted)
	for _, t := range sorted {
		o, a, _ := strings.Cut(t, "-")
		tag := "(" + o + " && " + a + ")"
		all = append(all, tag)
		loader := "unix"
		if o == "windows" {
			loader = "windows"
		}
		groups[loader] = append(groups[loader], tag)
		if e := add("ctp_purego/symbols_"+o+"_"+a+".go", tag, []byte("package ctp_purego\n"+g.targets[t])); e != nil {
			return nil, e
		}
	}
	if len(all) > 0 {
		groups["sdk"] = all
	}
	if g.needsStringList && len(all) > 0 {
		groups["instruments"] = all
	}
	for tmpl, tags := range groups {
		body, e := templates.ReadFile("templates/" + tmpl + ".gotmpl")
		if e != nil {
			return nil, e
		}
		if tmpl == "sdk" {
			body = append(body, []byte(fmt.Sprintf("\nconst sdkVersion=%q\n", g.Version))...)
		}
		if e = add("ctp_purego/"+tmpl+".go", strings.Join(tags, " || "), body); e != nil {
			return nil, e
		}
	}
	for name, variants := range g.variants {
		for i, v := range variants {
			sort.Strings(v.targets)
			var tags []string
			for _, t := range v.targets {
				osname, arch, _ := strings.Cut(t, "-")
				tags = append(tags, "("+osname+" && "+arch+")")
			}
			path := name
			tag := strings.Join(tags, " || ")
			if len(variants) > 1 {
				ext := filepath.Ext(name)
				path = fmt.Sprintf("%s_layout%d%s", strings.TrimSuffix(name, ext), i+1, ext)
			} else if strings.HasPrefix(name, "thost/") {
				tag = ""
			}
			if strings.HasPrefix(name, "ctp/") || strings.HasPrefix(name, "ctp_dyn/") {
				tag = "cgo && (" + tag + ")"
			}
			if e := add(path, tag, v.body); e != nil {
				return nil, e
			}
		}
	}
	return result, nil
}

func (g *Generator) GeneratedBackends() []string {
	var result []string
	for _, b := range g.Backends {
		if g.generated[b] {
			result = append(result, b)
		}
	}
	return result
}

// Supports reports which native SDK slices a backend can emit.
func Supports(backend, target string) bool {
	switch target {
	case "linux-amd64", "darwin-amd64", "darwin-arm64":
		return backend == "ctp" || backend == "ctp_dyn" || backend == "ctp_purego"
	case "windows-amd64":
		return backend == "ctp_purego"
	default:
		return false
	}
}
