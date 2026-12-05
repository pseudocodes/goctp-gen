// Package bindings emits native calls and Go callback bridges from CTP headers.
package bindings

import (
	"fmt"
	"sort"
	"strings"

	"github.com/pseudocodes/goctp-gen/internal/header"
)

type role struct {
	Kind, ID, Import    string
	API                 header.API
	Factory             []factoryParam
	factory, version    header.Method
	records             map[string]bool
	legacyLoginVariadic bool
}

func newRole(api header.API, importPath string, data header.Model) (role, error) {
	r := role{Kind: api.Kind, ID: strings.ToLower(api.Kind), Import: importPath, API: api, records: map[string]bool{}}
	if err := validateLoginABI(api, data); err != nil {
		return r, err
	}
	for _, s := range data.Structs {
		r.records[s.Name] = true
	}
	for _, m := range api.Static {
		switch m.Name {
		case "CreateFtdc" + api.Kind + "Api":
			r.factory = m
		case "GetApiVersion":
			r.version = m
		default:
			return r, fmt.Errorf("unsupported static method %s", m.Name)
		}
	}
	if r.factory.Name == "" || r.factory.Result != "CThostFtdc"+api.Kind+"Api*" || !matches(r.version, "constchar*") {
		return r, fmt.Errorf("unsupported factory or version signature in %s", api.Kind)
	}
	var err error
	r.Factory, err = factoryParams(api.Kind, r.factory, data)
	if err != nil {
		return r, err
	}
	required := map[string]bool{"Release": false, "RegisterSpi": false}
	for _, m := range api.Methods {
		switch m.Name {
		case "Release":
			required[m.Name] = matches(m, "void")
		case "RegisterSpi":
			required[m.Name] = matches(m, "void", "CThostFtdc"+api.Kind+"Spi*")
		}
	}
	for _, name := range []string{"Release", "RegisterSpi"} {
		if !required[name] {
			return r, fmt.Errorf("%sApi: missing supported %s signature", api.Kind, name)
		}
	}
	if len(api.Callbacks) == 0 {
		return r, fmt.Errorf("%sSpi is empty", api.Kind)
	}
	return r, nil
}
func matches(m header.Method, result string, params ...string) bool {
	if m.Result != result || len(m.Params) != len(params) {
		return false
	}
	for i, p := range m.Params {
		if p.Type != params[i] {
			return false
		}
	}
	return true
}
func (r role) goType(typ string, native bool) (string, error) {
	switch typ {
	case "void":
		return "", nil
	case "int":
		if native {
			return "int32", nil
		}
		return "int", nil
	case "bool":
		return "bool", nil
	case "char*", "constchar*":
		return "string", nil
	case "char**":
		return "**byte", nil
	case "THOST_TE_RESUME_TYPE":
		return "thost.THOST_TE_RESUME_TYPE", nil
	case "CThostFtdc" + r.Kind + "Spi*":
		if native {
			return "*" + r.ID + "SPI", nil
		}
		return "thost." + r.Kind + "Spi", nil
	}
	if n, ok := strings.CutSuffix(typ, "*"); ok && r.records[n] {
		return "*thost." + n, nil
	}
	return "", fmt.Errorf("unsupported ABI type %q", typ)
}

func isStringListMethod(m header.Method) bool {
	return matches(m, "int", "char**", "int")
}

func stringListParamName(m header.Method) string {
	if len(m.Params) > 0 {
		name := m.Params[0].Name
		if name == "ppInstrumentID" {
			return "instrumentIDs"
		}
		if rest, ok := strings.CutPrefix(name, "pp"); ok && len(rest) > 0 {
			return strings.ToLower(rest[:1]) + rest[1:] + "s"
		}
	}
	return "ids"
}

func optionalBoolInit(m header.Method) (bool, bool, error) {
	if m.Name != "Init" || len(m.Params) != 1 || m.Params[0].Default == "" {
		return false, false, nil
	}
	if !matches(m, "void", "bool") {
		return false, false, fmt.Errorf("%s: invalid optional init parameter", m.Name)
	}
	switch m.Params[0].Default {
	case "false", "0":
		return false, true, nil
	case "true", "1":
		return true, true, nil
	default:
		return false, false, fmt.Errorf("%s: unsupported default %q", m.Name, m.Params[0].Default)
	}
}

func (r role) HasStringList() bool {
	for _, m := range r.API.Methods {
		if isStringListMethod(m) {
			return true
		}
	}
	return false
}

func (r role) publicShape() string {
	var methods []string
	for kind, group := range map[string][]header.Method{"api": r.API.Methods, "spi": r.API.Callbacks} {
		for _, m := range group {
			sig := kind + "." + m.Name + " " + m.Result
			params := m.Params
			// The two known login shapes share a method identity; the exposed
			// signatures and native implementations still get target build tags.
			if kind == "api" && extendedLogin(r.Kind, m) {
				params = params[:2]
			}
			for _, p := range params {
				sig += " " + p.Type
			}
			if (m.Name == "SubscribePrivateTopic" && len(m.Params) == 2 && m.Params[1].Default != "") ||
				(m.Name == "Init" && len(m.Params) == 1 && m.Params[0].Default != "") {
				sig += " variadic"
			}
			methods = append(methods, sig)
		}
	}
	sort.Strings(methods)
	return strings.Join(methods, "\n")
}
