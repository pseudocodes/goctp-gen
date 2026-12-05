// Package compare compares the public Go declarations in the two generated data files.
package compare

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type API map[string]string

func expr(n ast.Node) string {
	var b bytes.Buffer
	_ = format.Node(&b, token.NewFileSet(), n)
	return b.String()
}
func types(list *ast.FieldList) string {
	if list == nil {
		return ""
	}
	var v []string
	for _, f := range list.List {
		count := len(f.Names)
		if count == 0 {
			count = 1
		}
		for i := 0; i < count; i++ {
			v = append(v, expr(f.Type))
		}
	}
	return strings.Join(v, ",")
}
func Parse(b []byte) (API, error) {
	f, e := parser.ParseFile(token.NewFileSet(), "thost.go", b, 0)
	if e != nil {
		return nil, e
	}
	a := API{}
	if f.Name.Name != "thost" {
		return nil, fmt.Errorf("expected package thost")
	}
	for _, d := range f.Decls {
		switch x := d.(type) {
		case *ast.GenDecl:
			for _, v := range x.Specs {
				switch s := v.(type) {
				case *ast.TypeSpec:
					if !s.Name.IsExported() {
						continue
					}
					str, ok := s.Type.(*ast.StructType)
					if !ok {
						a["type "+s.Name.Name] = expr(s.Type)
						continue
					}
					var fields []string
					for _, f := range str.Fields.List {
						for _, n := range f.Names {
							fields = append(fields, n.Name+" "+expr(f.Type))
						}
					}
					a["struct "+s.Name.Name] = strings.Join(fields, "; ")
				case *ast.ValueSpec:
					for i, n := range s.Names {
						if !n.IsExported() {
							continue
						}
						if i >= len(s.Values) {
							return nil, fmt.Errorf("implicit declaration %s unsupported", n.Name)
						}
						typ := ""
						if s.Type != nil {
							typ = expr(s.Type)
						}
						a[x.Tok.String()+" "+n.Name] = typ + "=" + expr(s.Values[i])
					}
				}
			}
		case *ast.FuncDecl:
			if !x.Name.IsExported() {
				continue
			}
			n := x.Name.Name
			if x.Recv != nil {
				n = expr(x.Recv.List[0].Type) + "." + n
			}
			a["func "+n] = "(" + types(x.Type.Params) + ")(" + types(x.Type.Results) + ")"
		}
	}
	return a, nil
}
func Diff(a, b API) []string {
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	var dif []string
	for k := range keys {
		x, ok := a[k]
		y, ok2 := b[k]
		switch {
		case !ok:
			dif = append(dif, "+ "+k)
		case !ok2:
			dif = append(dif, "- "+k)
		case x != y:
			dif = append(dif, fmt.Sprintf("~ %s: %s => %s", k, x, y))
		}
	}
	sort.Strings(dif)
	return dif
}

type Result struct {
	File         string
	Declarations int
	Differences  []string
}

func Directories(baseline, generated string) ([]Result, error) {
	var r []Result
	for _, f := range []string{"ctp_datatype.go", "ctp_struct.go"} {
		var apis []API
		for _, d := range []string{baseline, generated} {
			b, e := os.ReadFile(filepath.Join(d, f))
			if e != nil {
				return nil, e
			}
			a, e := Parse(b)
			if e != nil {
				return nil, e
			}
			apis = append(apis, a)
		}
		r = append(r, Result{f, len(apis[1]), Diff(apis[0], apis[1])})
	}
	return r, nil
}
