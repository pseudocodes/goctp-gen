package bindings

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/pseudocodes/goctp-gen/internal/header"
)

// publicSignature is shared by all implementations: SDK pointers, C ints and
// the array/count pair have one public Go representation regardless of loader.
func (r role) publicSignature(m header.Method, callback bool) (string, error) {
	var args []string
	for i, p := range m.Params {
		typ, e := r.parameterType(m, i, false)
		if e != nil {
			return "", e
		}
		if callback && p.Type != "int" && p.Type != "bool" && !strings.HasPrefix(typ, "*thost.") {
			return "", fmt.Errorf("%s: unsupported callback parameter %s", m.Name, p.Type)
		}
		if p.Type == "char**" && !isStringListMethod(m) {
			return "", fmt.Errorf("%s: unsupported char** length contract", m.Name)
		}
		args = append(args, p.Name+" "+typ)
	}
	if callback && m.Result != "void" {
		return "", fmt.Errorf("%s: expected void callback", m.Name)
	}
	switch m.Result {
	case "void", "int", "constchar*":
	default:
		return "", fmt.Errorf("%s: unsupported result %s", m.Name, m.Result)
	}
	if len(m.Params) > 0 && m.Params[0].Type == "char**" {
		args = []string{stringListParamName(m) + " ...string"}
	}
	if r.legacyLoginVariadic && r.Kind == "Trader" && m.Name == "ReqUserLogin" && len(m.Params) == 2 {
		args = append(args, "_ ...any")
	}
	if m.Name == "SubscribePrivateTopic" && len(m.Params) == 2 && m.Params[1].Default != "" {
		if _, e := strconv.ParseInt(m.Params[1].Default, 0, 32); e != nil || !matches(m, "void", "THOST_TE_RESUME_TYPE", "int") {
			return "", fmt.Errorf("%s: invalid optional sequence parameter", m.Name)
		}
		args[1] = "seq ...int"
	}
	if _, ok, e := optionalBoolInit(m); e != nil {
		return "", e
	} else if ok {
		args[0] = m.Params[0].Name + " ...bool"
	}
	ret, e := r.goType(m.Result, false)
	if e != nil {
		return "", e
	}
	return fmt.Sprintf("%s(%s) %s", m.Name, strings.Join(args, ","), ret), nil
}

func (r role) interfaceFile() ([]byte, error) {
	var src bytes.Buffer
	fmt.Fprintln(&src, "package thost")
	for _, spi := range []bool{true, false} {
		name, methods := "Api", r.API.Methods
		if spi {
			name, methods = "Spi", r.API.Callbacks
		}
		fmt.Fprintf(&src, "type %s%s interface {\n", r.Kind, name)
		if !spi {
			fmt.Fprintln(&src, "GetApiVersion() string")
		}
		for _, m := range methods {
			sig, e := r.publicSignature(m, spi)
			if e != nil {
				return nil, e
			}
			printDoc(&src, m.Doc)
			fmt.Fprintln(&src, strings.ReplaceAll(sig, "thost.", ""))
		}
		fmt.Fprintln(&src, "}")
	}
	return formatted(src.String())
}
