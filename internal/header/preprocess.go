package header

import (
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"regexp"
	"strconv"
	"strings"
)

var defined = regexp.MustCompile(`\bdefined\s*(?:\(\s*([A-Za-z_]\w*)\s*\)|\s+([A-Za-z_]\w*))`)

func condition(s string, defs map[string]string) (bool, error) {
	s = defined.ReplaceAllStringFunc(s, func(m string) string {
		v := defined.FindStringSubmatch(m)
		if _, ok := defs[v[1]+v[2]]; ok {
			return "1"
		}
		return "0"
	})
	expr, err := parser.ParseExpr(s)
	if err != nil {
		return false, err
	}
	var eval func(ast.Expr) (int64, error)
	eval = func(e ast.Expr) (int64, error) {
		truth := func(v bool) int64 {
			if v {
				return 1
			}
			return 0
		}
		switch x := e.(type) {
		case *ast.ParenExpr:
			return eval(x.X)
		case *ast.BasicLit:
			return strconv.ParseInt(x.Value, 0, 64)
		case *ast.Ident:
			v, ok := defs[x.Name]
			if !ok {
				return 0, nil
			}
			return strconv.ParseInt(v, 0, 64)
		case *ast.UnaryExpr:
			v, err := eval(x.X)
			if err != nil {
				return 0, err
			}
			if x.Op == gotoken.NOT {
				return truth(v == 0), nil
			}
		case *ast.BinaryExpr:
			a, err := eval(x.X)
			if err != nil {
				return 0, err
			}
			b, err := eval(x.Y)
			if err != nil {
				return 0, err
			}
			switch x.Op.String() {
			case "&&":
				return truth(a != 0 && b != 0), nil
			case "||":
				return truth(a != 0 || b != 0), nil
			case "==":
				return truth(a == b), nil
			case "!=":
				return truth(a != b), nil
			case ">":
				return truth(a > b), nil
			case "<":
				return truth(a < b), nil
			case ">=":
				return truth(a >= b), nil
			case "<=":
				return truth(a <= b), nil
			}
		}
		return 0, fmt.Errorf("unsupported conditional expression %q", s)
	}
	v, err := eval(expr)
	return v != 0, err
}

type branch struct{ parent, taken, seenElse bool }

func preprocess(tokens []token, target string) ([]token, error) {
	defs := map[string]string{}
	switch {
	case strings.HasPrefix(target, "windows-"):
		defs["WIN32"] = "1"
		defs["_WIN64"] = "1"
		defs["_MSC_VER"] = "1930"
	case strings.HasPrefix(target, "darwin-"):
		defs["__APPLE__"] = "1"
	case strings.HasPrefix(target, "linux-"):
		defs["__linux__"] = "1"
	}
	switch {
	case strings.HasSuffix(target, "-amd64"):
		defs["__x86_64__"] = "1"
		if strings.HasPrefix(target, "windows-") {
			defs["_M_X64"] = "100"
		}
	case strings.HasSuffix(target, "-arm64"):
		defs["__aarch64__"] = "1"
		if strings.HasPrefix(target, "darwin-") {
			defs["__arm64__"] = "1"
		}
	}
	defs["__cplusplus"] = "201103"
	var out []token
	var stack []branch
	active := true
	for _, t := range tokens {
		if !strings.HasPrefix(t.text, "#") {
			if active {
				out = append(out, t)
			}
			continue
		}
		text := strings.TrimSpace(strings.SplitN(t.text[1:], "//", 2)[0])
		parts := strings.Fields(text)
		if len(parts) == 0 {
			continue
		}
		op := parts[0]
		arg := strings.TrimSpace(text[len(op):])
		errAt := func(e string) error { return fmt.Errorf("%d:%d: %s (%s)", t.line, t.col, e, t.text) }
		switch op {
		case "if", "ifdef", "ifndef":
			take := false
			if active {
				switch op {
				case "if":
					var err error
					take, err = condition(arg, defs)
					if err != nil {
						return nil, errAt(err.Error())
					}
				default:
					if !ident(arg) {
						return nil, errAt("invalid guard")
					}
					_, take = defs[arg]
					if op == "ifndef" {
						take = !take
					}
				}
			}
			stack = append(stack, branch{parent: active, taken: take})
			active = active && take
		case "elif", "else":
			if len(stack) == 0 {
				return nil, errAt("unmatched branch")
			}
			b := &stack[len(stack)-1]
			if b.seenElse {
				return nil, errAt("branch after else")
			}
			active = b.parent && !b.taken
			if op == "else" {
				b.seenElse = true
			} else if active {
				var err error
				active, err = condition(arg, defs)
				if err != nil {
					return nil, errAt(err.Error())
				}
			}
			b.taken = b.taken || active
		case "endif":
			if len(stack) == 0 {
				return nil, errAt("unmatched endif")
			}
			active = stack[len(stack)-1].parent
			stack = stack[:len(stack)-1]
		default:
			if !active {
				continue
			}
			switch op {
			case "define":
				if len(parts) < 2 || !ident(parts[1]) {
					return nil, errAt("unsupported macro")
				}
				defs[parts[1]] = strings.TrimSpace(strings.TrimPrefix(arg, parts[1]))
				if strings.HasPrefix(parts[1], "THOST_FTDC_") {
					t.text = "#define " + arg
					out = append(out, t)
				} else if isExportMacro(parts[1], defs[parts[1]]) {
					// Handled as a class visibility attribute.
				} else if strings.HasPrefix(parts[1], "QRY_ERROR_") && isInt32Literal(defs[parts[1]]) {
					// API header integer query error constant.
				} else if len(parts) > 2 {
					return nil, errAt("unsupported object macro")
				}
			case "include":
				if arg != "\"ThostFtdcUserApiDataType.h\"" && arg != "\"ThostFtdcUserApiStruct.h\"" {
					return nil, errAt("unsupported include")
				}
			case "pragma":
				if arg != "once" {
					return nil, errAt("unsupported pragma")
				}
			default:
				return nil, errAt("unsupported preprocessor directive")
			}
		}
	}
	if len(stack) != 0 {
		return nil, fmt.Errorf("unterminated conditional")
	}
	return out, nil
}

func isExportMacro(name, val string) bool {
	switch name {
	case "MD_API_EXPORT", "TRADER_API_EXPORT", "MD_API_DLL_EXPORT", "TRADER_API_DLL_EXPORT":
	default:
		return false
	}
	compact := strings.Join(strings.Fields(val), "")
	return compact == "__declspec(dllimport)" || compact == "__declspec(dllexport)" || compact == `__attribute__((visibility("default")))`
}

func isInt32Literal(val string) bool {
	_, err := strconv.ParseInt(strings.TrimSpace(val), 0, 32)
	return err == nil
}
