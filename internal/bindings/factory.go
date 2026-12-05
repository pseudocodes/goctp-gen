package bindings

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/pseudocodes/goctp-gen/internal/header"
)

// A factory parameter has one public option and one native argument at its
// original index. The bridge never substitutes a guessed zero for a required option.
type factoryParam struct {
	Option, Field, GoType, Native, C, Default string
	Itanium, MSVC                             string
	Required, NullDefault, String, Flow       bool
}

type factoryType struct{ goType, native, c, itanium, msvc string }

var factoryTypes = map[string]factoryType{
	"bool":       {"bool", "bool", "bool", "b", "_N"},
	"short":      {"int16", "int16", "short", "s", "F"},
	"int":        {"int32", "int32", "int", "i", "H"},
	"long long":  {"int64", "int64", "long long", "x", "_J"},
	"float":      {"float32", "float32", "float", "f", "M"},
	"double":     {"float64", "float64", "double", "d", "N"},
	"constchar*": {"string", "*byte", "const char*", "PKc", "PEBD"},
}

func optionSuffix(p header.Parameter) string {
	// Published spellings are part of the Go API. Other parameters follow the
	// same role + exported field convention, independent of the SDK version.
	switch p.Name {
	case "pszFlowPath":
		return "FlowPath"
	case "bIsUsingUdp":
		return "UsingUDP"
	case "bIsMulticast":
		return "MultiCast"
	case "bIsProductionMode":
		return "ProductionMode"
	}
	name := p.Name
	for _, prefix := range []string{"psz", "bIs", "b", "n", "d", "f"} {
		if rest, ok := strings.CutPrefix(name, prefix); ok && len(rest) > 0 && rest[0] >= 'A' && rest[0] <= 'Z' {
			name = rest
			break
		}
	}
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '_' })
	for i, v := range parts {
		parts[i] = strings.ToUpper(v[:1]) + v[1:]
	}
	return strings.Join(parts, "")
}

func factoryParams(kind string, method header.Method, data header.Model) ([]factoryParam, error) {
	aliases := map[string]string{}
	for _, t := range data.Types {
		if t.Length == 0 {
			aliases[t.Name] = t.Base
		}
	}
	used := map[string]bool{"Api": true, "Spi": true, "Option": true, "DynamicLibPath": true}
	if kind == "Trader" {
		used["SystemInfo"] = true
	}
	var result []factoryParam
	for _, p := range method.Params {
		base := p.Type
		if v, ok := aliases[base]; ok {
			base = v
		}
		typ, ok := factoryTypes[base]
		if !ok {
			return nil, fmt.Errorf("%s: unsupported factory parameter %s %s", method.Name, p.Type, p.Name)
		}
		suffix := optionSuffix(p)
		if suffix == "" || used[suffix] {
			return nil, fmt.Errorf("%s: ambiguous option name %s%s for %s", method.Name, kind, suffix, p.Name)
		}
		used[suffix] = true
		a := factoryParam{Option: kind + suffix, Field: "arg" + suffix, GoType: typ.goType, Native: typ.native, C: typ.c, Itanium: typ.itanium, MSVC: typ.msvc, Required: p.Default == "", String: base == "constchar*"}
		if suffix == "FlowPath" && a.String {
			a.Flow = true
			a.Field = "flowPath"
		}
		if !a.Required {
			var err error
			a.Default, a.NullDefault, err = factoryDefault(base, p.Default)
			if err != nil {
				return nil, fmt.Errorf("%s parameter %s default %q: %w", method.Name, p.Name, p.Default, err)
			}
		}
		result = append(result, a)
	}
	return result, nil
}
func factoryDefault(typ, lit string) (string, bool, error) {
	invalid := fmt.Errorf("expected a representable C++ literal for %s", typ)
	switch typ {
	case "bool":
		switch lit {
		case "1", "true":
			return "true", false, nil
		case "0", "false":
			return "false", false, nil
		}
	case "int", "short", "long long":
		bits := 32
		if typ == "short" {
			bits = 16
		} else if typ == "long long" {
			bits = 64
		}
		if n, e := strconv.ParseInt(lit, 0, bits); e == nil {
			return strconv.FormatInt(n, 10), false, nil
		}
	case "float", "double":
		bits := 64
		if typ == "float" {
			bits = 32
		}
		s := strings.TrimSuffix(strings.TrimSuffix(lit, "F"), "f")
		if f, e := strconv.ParseFloat(s, bits); e == nil && lit != "" && (lit[0] == '-' || lit[0] == '+' || lit[0] == '.' || lit[0] >= '0' && lit[0] <= '9') {
			return strconv.FormatFloat(f, 'g', -1, bits), false, nil
		}
	case "constchar*":
		switch lit {
		case "nullptr", "NULL", "0":
			return "", true, nil
		}
		if strings.HasPrefix(lit, "\"") {
			if s, e := strconv.Unquote(lit); e == nil && !strings.ContainsRune(s, 0) {
				return strconv.Quote(s), false, nil
			}
		}
	}
	return "", false, invalid
}

// The Windows x64 compiler may encode equivalent top-level const parameters
// using different argument backreferences. Decode those references in the
// actual PE export rather than guessing one decoration from parameter counts.
func matchMSVC(encoded string, params []factoryParam) bool {
	if len(params) == 0 {
		return encoded == "X"
	}
	var refs []string
	for _, p := range params {
		if encoded == "" {
			return false
		}
		if idx := int(encoded[0]) - '0'; idx >= 0 && idx <= 9 {
			if idx >= len(refs) || refs[idx] != p.MSVC {
				return false
			}
			encoded = encoded[1:]
			continue
		}
		if !strings.HasPrefix(encoded, p.MSVC) {
			return false
		}
		encoded = encoded[len(p.MSVC):]
		if len(p.MSVC) > 1 && len(refs) < 10 {
			refs = append(refs, p.MSVC)
		}
	}
	return encoded == ""
}

func (r role) symbols(target string, exports []string) (string, string, error) {
	class := "CThostFtdc" + r.Kind + "Api"
	ns := r.API.Namespace
	nsPrefix := ""
	if ns != "" {
		nsPrefix = fmt.Sprintf("%d%s", len(ns), ns)
	}
	prefix := fmt.Sprintf("_ZN%s%d%s", nsPrefix, len(class), class)
	version := prefix + "13GetApiVersionEv"
	factoryPrefix := fmt.Sprintf("%s%d%sE", prefix, len(r.factory.Name), r.factory.Name)
	var args strings.Builder
	windows := strings.HasPrefix(target, "windows-")
	if windows {
		if ns != "" {
			version = "?GetApiVersion@" + class + "@" + ns + "@@SAPEBDXZ"
			factoryPrefix = "?" + r.factory.Name + "@" + class + "@" + ns + "@@SAPEAV12@"
		} else {
			version = "?GetApiVersion@" + class + "@@SAPEBDXZ"
			factoryPrefix = "?" + r.factory.Name + "@" + class + "@@SAPEAV1@"
		}
	} else {
		usedString := false
		strSub := "S1_"
		if ns != "" {
			strSub = "S2_"
		}
		for _, a := range r.Factory {
			if a.String && usedString {
				args.WriteString(strSub)
			} else {
				args.WriteString(a.Itanium)
			}
			usedString = usedString || a.String
		}
		if len(r.Factory) == 0 {
			args.WriteString("v")
		}
	}
	hasVersion := false
	found := ""
	for _, sym := range exports {
		if sym == version {
			hasVersion = true
		}
		arg, ok := strings.CutPrefix(sym, factoryPrefix)
		if !ok {
			continue
		}
		if windows {
			ending := "@Z"
			if len(r.Factory) == 0 {
				ending = "Z"
			}
			arg, ok = strings.CutSuffix(arg, ending)
			if !ok || !matchMSVC(arg, r.Factory) {
				continue
			}
		} else if arg != args.String() {
			continue
		}
		if found != "" && found != sym {
			return "", "", fmt.Errorf("ambiguous factory exports for %s", r.factory.Name)
		}
		found = sym
	}
	if !hasVersion {
		return "", "", fmt.Errorf("missing version export %q", version)
	}
	if found == "" {
		return "", "", fmt.Errorf("no export matching %s factory signature %v", r.factory.Name, r.factory.Params)
	}
	return found, version, nil
}

func (r role) HasFactoryString() bool {
	for _, p := range r.Factory {
		if p.String {
			return true
		}
	}
	return false
}
