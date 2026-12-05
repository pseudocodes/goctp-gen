package header

import (
	"fmt"
	"regexp"
	"strings"
)

// Type names below use C spelling with whitespace removed; array parameters
// decay to pointers, and virtual methods stay in declaration (vtable) order.
type Parameter struct{ Name, Type, Default string }
type Method struct {
	Name, Result, Doc string
	Line              int
	Params            []Parameter
}
type API struct {
	Namespace                  string
	Kind                       string
	Static, Methods, Callbacks []Method
}

func ParseAPI(b []byte, target, kind string) (API, error) {
	api := API{Kind: kind}
	p, err := tokens(b, target)
	if err != nil {
		return api, err
	}
	ns, err := p.enterNamespace()
	if err != nil {
		return api, err
	}
	api.Namespace = ns
	apiClass := "CThostFtdc" + kind + "Api"
	spiClass := "CThostFtdc" + kind + "Spi"
	seen := map[string]bool{}
	for p.peek() != "" && (ns == "" || p.peek() != "}") {
		p.comments()
		if p.peek() == "" || (ns != "" && p.peek() == "}") {
			break
		}
		if err = p.expect("class"); err != nil {
			return api, err
		}
		upper := strings.ToUpper(kind)
		if p.peek() == upper+"_API_EXPORT" || p.peek() == upper+"_API_DLL_EXPORT" {
			p.pop()
		}
		class, err := p.name()
		if err != nil {
			return api, err
		}
		if seen[class] || (class != apiClass && class != spiClass) {
			return api, p.fail("unexpected class " + class)
		}
		seen[class] = true
		if err = p.expect("{"); err != nil {
			return api, err
		}
		access := "private"
		methods := map[string]bool{}
		for {
			doc := p.comments()
			if p.peek() == "}" {
				p.pop()
				break
			}
			switch p.peek() {
			case "public", "private", "protected":
				access = p.pop()
				if err = p.expect(":"); err != nil {
					return api, err
				}
				continue
			case "~":
				p.pop()
				for _, s := range []string{class, "(", ")", "{", "}"} {
					if err = p.expect(s); err != nil {
						return api, err
					}
				}
				if p.peek() == ";" {
					p.pop()
				}
				continue
			}
			line := p.ts[p.idx].line
			dispatch := p.peek()
			if access != "public" || (dispatch != "virtual" && dispatch != "static") {
				return api, p.fail("unsupported class member (layout or calling convention unknown)")
			}
			p.pop()
			m, err := p.method()
			if err != nil {
				return api, err
			}
			m.Doc = doc
			m.Line = line
			if methods[m.Name] {
				return api, p.fail("overloaded method " + m.Name + " requires ABI support")
			}
			methods[m.Name] = true
			switch {
			case class == spiClass && dispatch == "virtual":
				api.Callbacks = append(api.Callbacks, m)
			case class == apiClass && dispatch == "virtual":
				api.Methods = append(api.Methods, m)
			case class == apiClass && dispatch == "static":
				api.Static = append(api.Static, m)
			default:
				return api, p.fail("unsupported static SPI method")
			}
		}
		if err = p.expect(";"); err != nil {
			return api, err
		}
	}
	if err = p.exitNamespace(ns); err != nil {
		return api, err
	}
	if !seen[apiClass] || !seen[spiClass] {
		return api, fmt.Errorf("missing %s or %s declaration", apiClass, spiClass)
	}
	return api, nil
}

func (p *stream) cType() (string, error) {
	prefix := ""
	if p.peek() == "const" {
		prefix = p.pop()
	}
	base, e := p.name()
	if e != nil {
		return "", e
	}
	r := prefix + base
	for p.peek() == "*" {
		r += p.pop()
	}
	// Top-level const on a by-value parameter does not change the function ABI.
	if !strings.Contains(r, "*") {
		r = base
	}
	return r, nil
}

// The lexer splits punctuation; keep the complete scalar default so codegen can
// preserve values such as -7 or 1.25f. General C++ expressions need explicit support.
var numericDefault = regexp.MustCompile(`^[+-]?(?:0[xX][0-9A-Fa-f]+|(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[Ee][+-]?[0-9]+)?[fF]?)$`)

func (p *stream) methodDefault() (string, error) {
	start := p.idx
	for p.peek() != "" && p.peek() != "," && p.peek() != ")" {
		p.pop()
	}
	parts := p.ts[start:p.idx]
	if len(parts) == 1 {
		return parts[0].text, nil
	}
	var b strings.Builder
	for _, t := range parts {
		b.WriteString(t.text)
	}
	if numericDefault.MatchString(b.String()) {
		return b.String(), nil
	}
	return "", p.fail("unsupported default expression " + b.String())
}

func (p *stream) method() (Method, error) {
	var m Method
	var e error
	if m.Result, e = p.cType(); e != nil {
		return m, e
	}
	if m.Name, e = p.name(); e != nil {
		return m, e
	}
	if e = p.expect("("); e != nil {
		return m, e
	}
	for p.peek() != ")" {
		var a Parameter
		if a.Type, e = p.cType(); e != nil {
			return m, e
		}
		if a.Name, e = p.name(); e != nil {
			return m, e
		}
		if p.peek() == "[" {
			p.pop()
			if e = p.expect("]"); e != nil {
				return m, e
			}
			a.Type += "*"
		}
		if p.peek() == "=" {
			p.pop()
			a.Default, e = p.methodDefault()
			if e != nil {
				return m, e
			}
		}
		m.Params = append(m.Params, a)
		if p.peek() != "," {
			break
		}
		p.pop()
	}
	if e = p.expect(")"); e != nil {
		return m, e
	}
	switch p.peek() {
	case "=":
		p.pop()
		if e = p.expect("0"); e != nil {
			return m, e
		}
	case "{":
		p.pop()
		if e = p.expect("}"); e != nil {
			return m, p.fail("only empty SDK callback implementations supported")
		}
		if p.peek() != ";" {
			return m, nil
		}
	}
	e = p.expect(";")
	return m, e
}
