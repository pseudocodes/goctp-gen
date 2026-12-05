package bindings

import (
	"fmt"

	"github.com/pseudocodes/goctp-gen/internal/header"
)

const loginLength = "TThostFtdcSystemInfoLenType"
const loginInfo = "TThostFtdcClientSystemInfoType"

func extendedLogin(kind string, m header.Method) bool {
	return kind == "Trader" && m.Name == "ReqUserLogin" &&
		matches(m, "int", "CThostFtdcReqUserLoginField*", "int", loginLength, loginInfo)
}

// Validate the typedefs in this target's header. The final array parameter is
// adjusted by C++ to a char pointer, not passed by value or as a C string.
func validateLoginABI(api header.API, data header.Model) error {
	for _, m := range api.Methods {
		if !extendedLogin(api.Kind, m) {
			continue
		}
		var lengthOK, bufferOK bool
		for _, t := range data.Types {
			switch t.Name {
			case loginLength:
				lengthOK = t.Base == "int" && t.Length == 0
			case loginInfo:
				bufferOK = t.Base == "char" && t.Length > 0 && int64(t.Length) <= 1<<31-1
			}
		}
		if !lengthOK || !bufferOK {
			return fmt.Errorf("%s: expected %s=int and %s=char[N]", m.Name, loginLength, loginInfo)
		}
	}
	return nil
}

func (r role) parameterType(m header.Method, i int, native bool) (string, error) {
	if extendedLogin(r.Kind, m) {
		switch i {
		case 2:
			if native {
				return "int32", nil
			}
			return "int", nil
		case 3:
			if native {
				return "*byte", nil
			}
			return "[]byte", nil
		}
	}
	return r.goType(m.Params[i].Type, native)
}

// Preserve binary data, including embedded NULs. The full SDK-sized temporary
// remains addressable even for a zero-length payload.
func loginBufferSetup(m header.Method) string {
	length, info := m.Params[2].Name, m.Params[3].Name
	return fmt.Sprintf("var ctpLoginBuffer thost.%s\nif %s < 0 || %s > len(ctpLoginBuffer) || %s > len(%s) { panic(\"ReqUserLogin: invalid systemInfo length\") }\ncopy(ctpLoginBuffer[:],%s[:%s])\n", loginInfo, length, length, length, info, info, length)
}
