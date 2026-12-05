package bindings

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"path"
	"strconv"
	"strings"
	"text/template"

	"github.com/pseudocodes/goctp-gen/internal/header"
)

var cgoRole = template.Must(template.ParseFS(templates, "templates/cgo_role.gotmpl", "templates/factory.gotmpl"))
var cgoBridge = template.Must(template.ParseFS(templates, "templates/cgo_bridge.tmpl"))

func cgoFlags(backend, target, root string, libraries []string) ([]byte, error) {
	// Paths in cgo directives are parsed by go build as compiler options.
	// Reject control characters and delimiters that could split a linker option.
	valid := func(s string) bool {
		return !strings.Contains(s, "*/") && !strings.ContainsAny(s, "\x00\r\n\t\"'\\$,\x60")
	}
	if !valid(root) {
		return nil, fmt.Errorf("invalid SDK include directory %q", root)
	}
	sdkDir := "${SRCDIR}/../api/" + root
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n/*\n#cgo CPPFLAGS: %s\n#cgo CXXFLAGS: -std=c++11\n", backend, strconv.Quote("-I"+sdkDir+"/include"))
	if backend == "ctp" {
		emitted := map[string]bool{}
		flag := func(value string) {
			if !emitted[value] {
				fmt.Fprintf(&b, "#cgo LDFLAGS: %s\n", strconv.Quote(value))
				emitted[value] = true
			}
		}
		for _, lib := range libraries {
			if !valid(lib) {
				return nil, fmt.Errorf("invalid SDK link path %q", lib)
			}
			if framework, _, ok := strings.Cut(lib, ".framework/"); ok && strings.HasPrefix(target, "darwin-") {
				parent := sdkDir + "/" + path.Dir(framework)
				flag("-F" + parent)
				fmt.Fprintf(&b, "#cgo LDFLAGS: -framework %s\n", strconv.Quote(path.Base(framework)))
				flag("-Wl,-rpath," + parent)
			} else {
				flag(sdkDir + "/" + lib)
				flag("-Wl,-rpath," + sdkDir + "/" + path.Dir(lib))
			}
		}
	}
	if strings.HasPrefix(target, "linux-") {
		b.WriteString("#cgo LDFLAGS: -lstdc++")
		if backend == "ctp_dyn" {
			b.WriteString(" -ldl")
		}
		b.WriteByte('\n')
	}
	b.WriteString("*/\nimport \"C\"\n")
	return []byte(b.String()), nil
}

type bridgeCode struct {
	Factory                                                                                       []factoryParam
	Kind, ID, Namespace, Import, Backend, Prefix, FactoryName, FactorySymbol, VersionSymbol, Version string
	Dynamic                                                                                       bool
	Fens                                                                                          bool
	HasStringList                                                                                 bool
	CallbackDecls, Overrides, Calls, Prototypes, GoCalls, GoCallbacks, Base                       strings.Builder
}

// The bridge's C ABI uses fixed C scalars and opaque pointers to SDK records.
// C++<->Go payloads remain borrowed for the duration of the call.
func cType(t string) string {
	switch t {
	case "void", "int", "char*", "constchar*":
		return strings.Replace(t, "constchar", "const char", 1)
	case "bool":
		return "uint8_t"
	case "THOST_TE_RESUME_TYPE":
		return "int"
	case "char**":
		return "char**"
	default:
		return "void*"
	}
}
func goCType(t string) string {
	switch t {
	case "int", "THOST_TE_RESUME_TYPE":
		return "C.int"
	case "bool":
		return "C.uint8_t"
	case "char*", "constchar*":
		return "*C.char"
	case "char**":
		return "**C.char"
	default:
		return "unsafe.Pointer"
	}
}

func (r role) renderCGO(backend, version, factorySymbol, versionSymbol string) (map[string][]byte, error) {
	hash := sha256.Sum256([]byte(r.Import + "/" + backend))

	code := &bridgeCode{Kind: r.Kind, ID: r.ID, Namespace: r.API.Namespace, Import: r.Import, Backend: backend, Dynamic: backend == "ctp_dyn", HasStringList: r.HasStringList(),
		Prefix: fmt.Sprintf("goctp_gen_%x_%s_", hash[:8], r.ID), FactoryName: r.factory.Name, FactorySymbol: factorySymbol, VersionSymbol: versionSymbol, Version: version, Factory: r.Factory}
	for _, m := range r.API.Methods {
		if m.Name == "RegisterFensUserInfo" {
			code.Fens = true
		}
	}
	fmt.Fprintf(&code.Base, "type Base%sSpi struct {\n", r.Kind)
	var baseMethods strings.Builder
	for _, m := range r.API.Callbacks {
		if err := r.cgoCallback(code, m, &baseMethods); err != nil {
			return nil, err
		}
	}
	code.Base.WriteString("}\n" + baseMethods.String())
	for _, m := range r.API.Methods {
		if m.Name == "RegisterSpi" || m.Name == "Release" {
			continue
		}
		if err := r.cgoMethod(code, m); err != nil {
			return nil, err
		}
	}
	var cpp, goSrc bytes.Buffer
	if err := cgoBridge.Execute(&cpp, code); err != nil {
		return nil, err
	}
	if err := cgoRole.Execute(&goSrc, code); err != nil {
		return nil, err
	}
	formattedGo, err := formatted(goSrc.String())
	if err != nil {
		return nil, fmt.Errorf("format %s/%s: %w", backend, r.ID, err)
	}
	return map[string][]byte{backend + "/" + r.ID + "api.go": formattedGo, backend + "/" + r.ID + "_bridge.cc": cpp.Bytes()}, nil
}

func (r role) cgoCallback(code *bridgeCode, m header.Method, base *strings.Builder) error {
	var cArgs, cppArgs, goArgs, public, businessArgs, names []string
	cArgs = append(cArgs, "uintptr_t")
	goArgs = append(goArgs, "handle C.uintptr_t")
	var forwarded []string
	forwarded = append(forwarded, "handle")
	for _, p := range m.Params {
		n, t := p.Name, p.Type
		typ, err := r.goType(t, false)
		if err != nil {
			return err
		}
		cArgs = append(cArgs, cType(t))
		cppArgs = append(cppArgs, t+" "+n)
		goArgs = append(goArgs, n+" "+goCType(t))
		public = append(public, n+" "+typ)
		names = append(names, n)
		forwarded = append(forwarded, n)
		switch t {
		case "int":
			businessArgs = append(businessArgs, "int("+n+")")
		case "bool":
			businessArgs = append(businessArgs, n+"!=0")
		default:
			businessArgs = append(businessArgs, "("+typ+")("+n+")")
		}
	}
	sym := code.Prefix + m.Name
	fmt.Fprintf(&code.CallbackDecls, "extern \"C\" void %s(%s);\n", sym, strings.Join(cArgs, ", "))
	fmt.Fprintf(&code.Overrides, "void %s(%s) override { %s(%s); }\n    ", m.Name, strings.Join(cppArgs, ", "), sym, strings.Join(forwarded, ", "))
	fmt.Fprintf(&code.GoCallbacks, "\n//export %s\nfunc %s(%s) {if spi:=cgo.Handle(handle).Value().(*%sApi).receiver();spi!=nil{spi.%s(%s)}}\n", sym, sym, strings.Join(goArgs, ","), r.Kind, m.Name, strings.Join(businessArgs, ","))
	sig := strings.Join(public, ",")
	fmt.Fprintf(&code.Base, "%sCallback func(%s)\n", m.Name, sig)
	fmt.Fprintf(base, "func(s *Base%sSpi)%s(%s){if s.%sCallback!=nil{s.%sCallback(%s)}}\n", r.Kind, m.Name, sig, m.Name, m.Name, strings.Join(names, ","))
	return nil
}

func (r role) cgoMethod(code *bridgeCode, m header.Method) error {
	sym := code.Prefix + m.Name
	native := []string{"void* self"}
	goArgs := []string{"a.native"}
	var cppArgs, setup, cppSetup []string
	withInfo := extendedLogin(r.Kind, m)
	optInitDef, isOptInit, err := optionalBoolInit(m)
	if err != nil {
		return err
	}
	for i, p := range m.Params {
		n, t := p.Name, p.Type
		if withInfo && i == 2 {
			t = "int"
		}
		bridgeType := cType(t)
		goArg, cppArg := n, n
		switch t {
		case loginInfo:
			if !withInfo {
				return fmt.Errorf("%s: unknown binary buffer length contract", m.Name)
			}
			bridgeType = "char*"
			setup = append(setup, loginBufferSetup(m))
			goArg = "(*C.char)(unsafe.Pointer(&ctpLoginBuffer[0]))"
		case "int":
			goArg = "C.int(" + n + ")"
		case "THOST_TE_RESUME_TYPE":
			goArg = "C.int(" + n + ")"
			cppArg = "static_cast<THOST_TE_RESUME_TYPE>(" + n + ")"
		case "bool":
			if isOptInit && i == 0 {
				setup = append(setup, fmt.Sprintf("initArg:=%t;if len(%s)>0{initArg=%s[0]};var native_%s C.uint8_t; if initArg{native_%s=1}", optInitDef, n, n, n, n))
			} else {
				setup = append(setup, "var native_"+n+" C.uint8_t; if "+n+"{native_"+n+"=1}")
			}
			goArg = "native_" + n
		case "char*", "constchar*":
			setup = append(setup, "native_"+n+":=C.CString("+n+");defer C.free(unsafe.Pointer(native_"+n+"))")
			goArg = "native_" + n
			if m.Name == "RegisterFront" || m.Name == "RegisterNameServer" {
				cppSetup = append(cppSetup, "s->addresses.emplace_back("+n+");")
				cppArg = "&s->addresses.back()[0]"
			}
		case "char**":
			if i != 0 || !isStringListMethod(m) {
				return fmt.Errorf("unsupported char array in %s", m.Name)
			}
			listParam := stringListParamName(m)
			setup = append(setup, fmt.Sprintf("ids,free:=%sStringList(%s);defer free()", r.ID, listParam))
			goArg = "ids"
		default:
			goArg = "unsafe.Pointer(" + n + ")"
			cppArg = "static_cast<" + t + ">(" + n + ")"
			if m.Name == "RegisterFensUserInfo" {
				cppSetup = append(cppSetup, "if ("+n+") s->fens = *"+cppArg+";")
				cppArg = n + " ? &s->fens : nullptr"
			}
		}
		native = append(native, bridgeType+" "+n)
		if p.Type == "int" && i == 1 && m.Params[0].Type == "char**" {
			goArg = "C.int(len(" + stringListParamName(m) + "))"
		}

		goArgs = append(goArgs, goArg)
		cppArgs = append(cppArgs, cppArg)
	}
	if m.Name == "SubscribePrivateTopic" && len(m.Params) == 2 && m.Params[1].Default != "" {
		seq, err := strconv.ParseInt(m.Params[1].Default, 0, 32)
		if err != nil {
			return err
		}

		setup = append(setup, fmt.Sprintf("first:=C.int(%d);if len(seq)>0{first=C.int(seq[0])}", seq))
		goArgs[2] = "first"
	}
	sig, err := r.publicSignature(m, false)
	if err != nil {
		return err
	}
	csig := fmt.Sprintf("%s %s(%s)", cType(m.Result), sym, strings.Join(native, ", "))
	fmt.Fprintln(&code.Prototypes, csig+";")
	call := "s->api->" + m.Name + "(" + strings.Join(cppArgs, ", ") + ");"
	if m.Result != "void" {
		call = "return " + call
	}
	fmt.Fprintf(&code.Calls, "extern \"C\" %s {\n    auto* s = static_cast<Bridge*>(self);\n", csig)
	for _, line := range cppSetup {
		fmt.Fprintln(&code.Calls, "    "+line)
	}
	fmt.Fprintf(&code.Calls, "    %s\n}\n", call)
	goCall := "C." + sym + "(" + strings.Join(goArgs, ",") + ")"
	switch m.Result {
	case "void":
	case "int":
		goCall = "return int(" + goCall + ")"
	case "constchar*":
		goCall = "return C.GoString(" + goCall + ")"
	default:
		return fmt.Errorf("unsupported result %s", m.Result)
	}
	fmt.Fprintf(&code.GoCalls, "func(a *%sApi)%s {\n%s\n%s\n}\n", r.Kind, sig, strings.Join(setup, "\n"), goCall)
	return nil
}
