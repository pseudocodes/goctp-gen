package header

import (
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"math"
	"strconv"
	"strings"
)

type Constant struct {
	Name, Literal, Doc string
	Line               int
}
type Type struct {
	Name, Base, Doc string
	Line            int
	Length          int
	Constants       []Constant
}
type Field struct {
	Name, Type, Doc string
	Line            int
}
type Struct struct {
	Name, Doc string
	Line      int
	Fields    []Field
}
type Model struct {
	Namespace string
	Types     []Type
	Structs   []Struct
}
type stream struct {
	ts  []token
	idx int
}

func (p *stream) peek() string { return p.ts[p.idx].text }
func (p *stream) pop() string {
	v := p.peek()
	if v != "" {
		p.idx++
	}
	return v
}
func (p *stream) fail(s string) error {
	t := p.ts[p.idx]
	return fmt.Errorf("%d:%d: %s (at %q)", t.line, t.col, s, t.text)
}
func (p *stream) expect(s string) error {
	if p.peek() != s {
		return p.fail("expected " + s)
	}
	p.pop()
	return nil
}
func (p *stream) name() (string, error) {
	if !ident(p.peek()) {
		return "", p.fail("expected identifier")
	}
	return p.pop(), nil
}
func (p *stream) comments() string {
	var docs []string
	preamble := false
	for strings.HasPrefix(p.peek(), "///") {
		s := strings.TrimSpace(strings.TrimLeft(p.pop(), "/"))
		switch {
		case s == "":
			preamble = false
		case strings.HasPrefix(s, "@system"):
			preamble = true
		case !preamble:
			docs = append(docs, s)
		}
	}
	return strings.Join(docs, "\n")
}
func tokens(data []byte, target string) (*stream, error) {
	ts, err := lex(string(data))
	if err != nil {
		return nil, err
	}
	ts, err = preprocess(ts, target)
	if err != nil {
		return nil, err
	}
	return &stream{ts: ts}, nil
}
func Parse(data, structures []byte, target string) (Model, error) {
	var m Model
	types, dataNS, err := parseTypes(data, target)
	if err != nil {
		return m, fmt.Errorf("ThostFtdcUserApiDataType.h:%w", err)
	}
	m.Types = types
	records, structNS, err := parseStructs(structures, target, types)
	if err != nil {
		return m, fmt.Errorf("ThostFtdcUserApiStruct.h:%w", err)
	}
	if dataNS != structNS {
		return m, fmt.Errorf("mismatched header namespaces: %q vs %q", dataNS, structNS)
	}
	m.Namespace = dataNS
	m.Structs = records
	return m, nil
}

func (p *stream) enterNamespace() (string, error) {
	i := p.idx
	for i < len(p.ts) && strings.HasPrefix(p.ts[i].text, "///") {
		i++
	}
	if i >= len(p.ts) || p.ts[i].text != "namespace" {
		return "", nil
	}
	p.idx = i + 1
	ns, err := p.name()
	if err != nil {
		return "", err
	}
	if err := p.expect("{"); err != nil {
		return "", err
	}
	return ns, nil
}

func (p *stream) exitNamespace(ns string) error {
	if ns == "" {
		return nil
	}
	if err := p.expect("}"); err != nil {
		return err
	}
	p.comments()
	if p.peek() == "using" {
		p.pop()
		if err := p.expect("namespace"); err != nil {
			return err
		}
		if err := p.expect(ns); err != nil {
			return err
		}
		if err := p.expect(";"); err != nil {
			return err
		}
		p.comments()
	}
	if p.peek() != "" {
		return p.fail("unexpected declaration after namespace")
	}
	return nil
}

func (p *stream) arrayLength() (int, error) {
	start := p.idx
	for p.peek() != "" && p.peek() != "]" {
		p.pop()
	}
	if p.peek() != "]" || p.idx == start {
		return 0, p.fail("invalid array length")
	}
	parts := make([]string, 0, p.idx-start)
	for _, t := range p.ts[start:p.idx] {
		parts = append(parts, t.text)
	}
	src := strings.Join(parts, " ")
	expr, err := parser.ParseExpr(src)
	if err != nil {
		return 0, p.fail("invalid array length")
	}
	var eval func(ast.Expr) (int64, error)
	eval = func(e ast.Expr) (int64, error) {
		switch x := e.(type) {
		case *ast.ParenExpr:
			return eval(x.X)
		case *ast.BasicLit:
			if x.Kind != gotoken.INT {
				return 0, fmt.Errorf("non-integer array length")
			}
			return strconv.ParseInt(x.Value, 0, 64)
		case *ast.UnaryExpr:
			v, err := eval(x.X)
			if err != nil {
				return 0, err
			}
			switch x.Op {
			case gotoken.ADD:
				return v, nil
			case gotoken.SUB:
				return -v, nil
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
			switch x.Op {
			case gotoken.ADD:
				return a + b, nil
			case gotoken.SUB:
				return a - b, nil
			case gotoken.MUL:
				return a * b, nil
			}
		}
		return 0, fmt.Errorf("unsupported array length expression %q", src)
	}
	n, err := eval(expr)
	if err != nil || n <= 0 || n > math.MaxInt32 {
		return 0, p.fail("invalid array length")
	}
	if err := p.expect("]"); err != nil {
		return 0, err
	}
	return int(n), nil
}

func parseTypes(b []byte, target string) ([]Type, string, error) {
	p, err := tokens(b, target)
	if err != nil {
		return nil, "", err
	}
	ns, err := p.enterNamespace()
	if err != nil {
		return nil, "", err
	}
	var types []Type
	var pending []Constant
	var group string
	seen := map[string]bool{}
	seenTypes := map[string]Type{}
	for p.peek() != "" && (ns == "" || p.peek() != "}") {
		doc := p.comments()
		// Vendor groups begin with "TFtdc...是一个..." (or "TThostFtdc...是一个..."); individual macro docs follow.
		for _, line := range strings.Split(doc, "\n") {
			if before, after, ok := strings.Cut(line, "是一个"); ok && (strings.HasPrefix(before, "TFtdc") || strings.HasPrefix(before, "TThostFtdc")) {
				// Some vendor releases place a char type's #define values right after its typedef,
				// before the next group header comment.
				if len(pending) > 0 && len(types) > 0 {
					prev := &types[len(types)-1]
					if prev.Base == "char" && prev.Length == 0 && len(prev.Constants) == 0 {
						prev.Constants = pending
						pending = nil
					}
				}
				group = after
				_, doc, _ = strings.Cut(doc, line)
				doc = strings.TrimSpace(doc)
				break
			}
		}
		doc = strings.ReplaceAll(doc, "\n", " ")
		line := p.ts[p.idx].line
		switch s := p.peek(); {
		case s == "", ns != "" && s == "}":
			continue
		case strings.HasPrefix(s, "#"):
			parts := strings.Fields(strings.SplitN(s, "//", 2)[0])
			if len(parts) != 3 {
				return nil, "", p.fail("expected one literal per macro")
			}
			v := parts[2]
			if len(v) < 3 || v[0] != '\'' || v[len(v)-1] != '\'' {
				return nil, "", p.fail("unsupported character macro")
			}
			if seen[parts[1]] {
				return nil, "", p.fail("duplicate " + parts[1])
			}
			seen[parts[1]] = true
			pending = append(pending, Constant{parts[1], v, doc, line})
			p.pop()
		case s == "typedef":
			p.pop()
			base, e := p.name()
			if e != nil {
				return nil, "", e
			}
			if base == "long" && p.peek() == "long" {
				p.pop()
				base = "long long"
			}
			switch base {
			case "char", "double", "short", "int", "long long":
			default:
				return nil, "", p.fail("unsupported typedef base " + base)
			}
			name, e := p.name()
			if e != nil {
				return nil, "", e
			}
			t := Type{Line: line, Name: name, Base: base, Doc: group, Constants: pending}
			if p.peek() == "[" {
				p.pop()
				n, e := p.arrayLength()
				if e != nil {
					return nil, "", e
				}
				t.Length = n
			}
			if e = p.expect(";"); e != nil {
				return nil, "", e
			}
			if seen[name] {
				if prev, ok := seenTypes[name]; ok && prev.Base == t.Base && prev.Length == t.Length && len(pending) == 0 {
					group = ""
					continue
				}
				return nil, "", p.fail("duplicate " + name)
			}
			seen[name] = true
			seenTypes[name] = t
			types = append(types, t)
			pending = nil
			group = ""
		case s == "enum":
			if len(pending) > 0 {
				return nil, "", p.fail("unassociated character macros")
			}
			p.pop()
			name, e := p.name()
			if e != nil {
				return nil, "", e
			}
			if seen[name] {
				return nil, "", p.fail("duplicate " + name)
			}
			t := Type{Line: line, Name: name, Base: "enum"}
			if e = p.expect("{"); e != nil {
				return nil, "", e
			}
			value := int64(0)
			for p.peek() != "}" {
				cd := p.comments()
				constLine := p.ts[p.idx].line
				k, e := p.name()
				if e != nil {
					return nil, "", e
				}
				if p.peek() == "=" {
					p.pop()
					value, e = strconv.ParseInt(p.pop(), 0, 32)
					if e != nil {
						return nil, "", p.fail("unsupported enum initializer")
					}
				}
				if seen[k] {
					return nil, "", p.fail("duplicate " + k)
				}
				seen[k] = true
				t.Constants = append(t.Constants, Constant{k, strconv.FormatInt(value, 10), cd, constLine})
				value++
				if p.peek() != "," {
					break
				}
				p.pop()
			}
			if e = p.expect("}"); e != nil {
				return nil, "", e
			}
			if e = p.expect(";"); e != nil {
				return nil, "", e
			}
			types = append(types, t)
			seen[name] = true
		default:
			return nil, "", p.fail("unsupported data declaration")
		}
	}
	if len(pending) > 0 && len(types) > 0 {
		prev := &types[len(types)-1]
		if prev.Base == "char" && prev.Length == 0 && len(prev.Constants) == 0 {
			prev.Constants = pending
			pending = nil
		}
	}
	if len(pending) > 0 {
		return nil, "", p.fail("unassociated constants")
	}
	if err := p.exitNamespace(ns); err != nil {
		return nil, "", err
	}
	return types, ns, nil
}
func parseStructs(b []byte, target string, types []Type) ([]Struct, string, error) {
	p, err := tokens(b, target)
	if err != nil {
		return nil, "", err
	}
	ns, err := p.enterNamespace()
	if err != nil {
		return nil, "", err
	}
	known := map[string]bool{}
	for _, t := range types {
		known[t.Name] = true
	}
	var records []Struct
	for p.peek() != "" && (ns == "" || p.peek() != "}") {
		doc := p.comments()
		if p.peek() == "" || (ns != "" && p.peek() == "}") {
			break
		}
		line := p.ts[p.idx].line
		if err = p.expect("struct"); err != nil {
			return nil, "", err
		}
		name, e := p.name()
		if e != nil {
			return nil, "", e
		}
		if known[name] {
			return nil, "", p.fail("duplicate " + name)
		}
		s := Struct{Line: line, Name: name, Doc: strings.ReplaceAll(doc, "\n", " ")}
		if e = p.expect("{"); e != nil {
			return nil, "", e
		}
		fields := map[string]bool{}
		for p.peek() != "}" {
			doc := p.comments()
			if p.peek() == "}" {
				break
			}
			fieldLine := p.ts[p.idx].line
			typ, e := p.name()
			if e != nil {
				return nil, "", e
			}
			if typ == "unsigned" && p.peek() == "int" {
				p.pop()
				typ = "unsigned int"
			}
			if !known[typ] && typ != "unsigned int" {
				return nil, "", p.fail("unknown field type " + typ)
			}
			n, e := p.name()
			if e != nil {
				return nil, "", e
			}
			if e = p.expect(";"); e != nil {
				return nil, "", e
			}
			if fields[n] {
				return nil, "", p.fail("duplicate field " + n)
			}
			fields[n] = true
			s.Fields = append(s.Fields, Field{n, typ, strings.ReplaceAll(doc, "\n", " "), fieldLine})
		}
		p.pop()
		if e = p.expect(";"); e != nil {
			return nil, "", e
		}
		records = append(records, s)
		known[name] = true
	}
	if err := p.exitNamespace(ns); err != nil {
		return nil, "", err
	}
	return records, ns, nil
}
