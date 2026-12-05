// Package inspect describes native SDK declarations, independently of generated
// Go profiles. A virtual slot is its zero-based index from the vtable address point.
package inspect

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pseudocodes/goctp-gen/internal/header"
	"github.com/pseudocodes/goctp-gen/internal/sdk"
)

type Source struct {
	File string `json:"file"`
	Line int    `json:"line"`
}
type Layout struct {
	Size  int64 `json:"size"`
	Align int64 `json:"align"`
}
type Constant struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Source Source `json:"source"`
}
type DataType struct {
	Name   string `json:"name"`
	Base   string `json:"base"`
	Length int    `json:"length,omitempty"`
	Layout
	Constants []Constant `json:"constants,omitempty"`
	Source    Source     `json:"source"`
}
type Field struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Index  int    `json:"index"`
	Offset int64  `json:"offset"`
	Layout
	Source Source `json:"source"`
}
type Record struct {
	Name string `json:"name"`
	Layout
	Fields []Field `json:"fields"`
	Source Source  `json:"source"`
}
type Parameter struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Default string `json:"default,omitempty"`
}
type Method struct {
	Canonical  string      `json:"canonicalSignature"`
	Name       string      `json:"name"`
	Kind       string      `json:"kind"`
	Slot       *int        `json:"slot,omitempty"`
	Result     string      `json:"result"`
	Parameters []Parameter `json:"parameters"`
	Source     Source      `json:"source"`
}
type Class struct {
	Name    string   `json:"name"`
	Methods []Method `json:"methods"`
}

type Identity struct {
	Family    string        `json:"family"`
	Variant   string        `json:"variant"`
	Target    string        `json:"target"`
	Version   string        `json:"version"`
	Root      string        `json:"root"`
	Libraries []sdk.Library `json:"libraries"`
}

func (id Identity) key() string { return id.Family + "/" + id.Target + "/" + id.Variant }

type Snapshot struct {
	Identity
	Types       []DataType `json:"types"`
	Records     []Record   `json:"records"`
	Classes     []Class    `json:"classes"`
	Diagnostics []string   `json:"diagnostics,omitempty"`
}
type Report struct {
	Schema  int        `json:"schema"`
	Targets []Snapshot `json:"targets"`
}
type Filter struct{ Target, Variant string }

func Load(lockfile string, filter Filter) (Report, error) {
	r := Report{Schema: 1, Targets: []Snapshot{}}
	filter.Target = strings.Replace(filter.Target, "-", "/", 1)
	lock, err := sdk.ReadLockFile(lockfile)
	if err != nil {
		return r, err
	}
	dir := filepath.Dir(lockfile)
	for _, en := range lock.Entries {
		if filter.Variant != "" && en.Variant != filter.Variant {
			continue
		}
		platform, _, _ := strings.Cut(en.Target, "-")
		if len(en.Architectures) == 0 {
			return r, fmt.Errorf("%s: lock entry lacks architectures", en.Root)
		}
		var targets []string
		for _, arch := range en.Architectures {
			target := platform + "/" + arch
			if filter.Target == "" || filter.Target == target {
				targets = append(targets, target)
			}
		}
		if len(targets) == 0 {
			continue
		}
		if err := sdk.Verify(dir, en); err != nil {
			return r, err
		}
		// Only parse headers whose contents were verified against the lock.
		headers := map[string][]byte{}
		for _, h := range en.Headers {
			b, err := os.ReadFile(filepath.Join(dir, en.Root, h.Path))
			if err != nil {
				return r, err
			}
			headers[h.Path] = b
		}
		for _, target := range targets {
			id := Identity{en.Family, en.Variant, target, en.Version, en.Root, en.Libraries}
			r.Targets = append(r.Targets, snapshot(id, headers))
		}
	}
	sort.Slice(r.Targets, func(i, j int) bool {
		a, b := r.Targets[i], r.Targets[j]
		if a.key() != b.key() {
			return a.key() < b.key()
		}
		return a.Root < b.Root
	})
	return r, nil
}

func snapshot(id Identity, files map[string][]byte) Snapshot {
	s := Snapshot{Identity: id}
	target := strings.Replace(id.Target, "/", "-", 1)
	switch target {
	case "linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64":
	default:
		s.Diagnostics = append(s.Diagnostics, "unsupported target layout: "+id.Target)
		return s
	}
	a, b := files["include/"+sdk.DataHeader], files["include/"+sdk.StructHeader]
	if a == nil || b == nil {
		s.Diagnostics = append(s.Diagnostics, "missing locked CTP data headers")
		return s
	}
	data, err := header.Parse(a, b, target)
	if err == nil {
		s.Types, s.Records, err = layouts(data)
	}
	if err != nil {
		s.Diagnostics = append(s.Diagnostics, err.Error())
	}
	resolve := resolver(data)
	for _, kind := range []string{"Md", "Trader"} {
		name := "ThostFtdc" + kind + "Api.h"
		buf, ok := files["include/"+name]
		if !ok {
			for _, l := range id.Libraries {
				if l.Role == strings.ToLower(kind) {
					s.Diagnostics = append(s.Diagnostics, "missing locked header "+name)
					break
				}
			}
			continue
		}
		api, e := header.ParseAPI(buf, target, kind)
		if e != nil {
			s.Diagnostics = append(s.Diagnostics, name+": "+e.Error())
			continue
		}
		prefix := "CThostFtdc" + kind
		build := func(methods []header.Method, virtual bool) []Method {
			var result []Method
			for i, m := range methods {
				v := Method{Name: m.Name, Kind: "static", Result: m.Result, Source: Source{name, m.Line}, Parameters: []Parameter{}}
				if virtual {
					slot := i
					v.Kind = "virtual"
					v.Slot = &slot
				}
				canonical := func(typ string, param bool) string {
					v, ok := resolve(typ, param)
					if !ok {
						s.Diagnostics = append(s.Diagnostics, fmt.Sprintf("%s:%d: %s: unresolved ABI type %s", name, m.Line, m.Name, typ))
					}
					return v
				}
				ret := canonical(m.Result, false)
				var params []string
				for _, p := range m.Params {
					params = append(params, canonical(p.Type, true))
					v.Parameters = append(v.Parameters, Parameter{p.Name, p.Type, p.Default})
				}
				v.Canonical = ret + " " + m.Name + "(" + strings.Join(params, ", ") + ")"
				result = append(result, v)
			}
			return result
		}
		s.Classes = append(s.Classes, Class{prefix + "Api", append(build(api.Static, false), build(api.Methods, true)...)}, Class{prefix + "Spi", build(api.Callbacks, true)})
	}
	return s
}

// Resolve typedefs for method identity. Named enums and records keep their
// identity. Array typedefs decay in parameter position; pointers to arrays do not.
func resolver(m header.Model) func(string, bool) (string, bool) {
	names := map[string]string{}
	for _, n := range []string{"int", "unsigned int", "bool", "void", "char", "double", "short", "long long", "CThostFtdcMdApi", "CThostFtdcMdSpi", "CThostFtdcTraderApi", "CThostFtdcTraderSpi"} {
		names[n] = n
	}
	lengths := map[string]int{}
	for _, t := range m.Types {
		names[t.Name] = t.Base
		if t.Base == "enum" {
			names[t.Name] = t.Name
		}
		lengths[t.Name] = t.Length
	}
	for _, s := range m.Structs {
		names[s.Name] = s.Name
	}
	return func(typ string, param bool) (string, bool) {
		base := strings.TrimRight(typ, "*")
		stars := typ[len(base):]
		qual := ""
		if _, known := names[base]; !known && strings.HasPrefix(base, "const") {
			qual = "const "
			base = strings.TrimPrefix(base, "const")
		}
		native, ok := names[base]
		if !ok {
			return typ, false
		}
		if length := lengths[base]; length > 0 {
			if stars == "" && param {
				return qual + native + "*", true
			}
			return fmt.Sprintf("%s%s(%s)[%d]", qual, native, stars, length), true
		}
		return qual + native + stars, true
	}
}

func align(n, a int64) (int64, error) {
	if n > math.MaxInt64-(a-1) {
		return 0, fmt.Errorf("native layout overflow")
	}
	return (n + a - 1) / a * a, nil
}

// All supported 64-bit targets have these widths for the scalar subset that
// header.Parse accepts. Unmodelled pack pragmas and types fail in the parser.
func layouts(m header.Model) ([]DataType, []Record, error) {
	builtin := map[string]int64{"char": 1, "short": 2, "int": 4, "enum": 4, "long long": 8, "double": 8}
	sizes := map[string]Layout{"unsigned int": {Size: 4, Align: 4}}
	var types []DataType
	var records []Record
	for _, t := range m.Types {
		unit := builtin[t.Base]
		if unit == 0 {
			return nil, nil, fmt.Errorf("unknown native type %s", t.Base)
		}
		size := unit
		if t.Length > 0 {
			if int64(t.Length) > math.MaxInt64/unit {
				return nil, nil, fmt.Errorf("%s: array size overflow", t.Name)
			}
			size *= int64(t.Length)
		}
		v := DataType{Name: t.Name, Base: t.Base, Length: t.Length, Layout: Layout{size, unit}, Source: Source{sdk.DataHeader, t.Line}}
		for _, c := range t.Constants {
			v.Constants = append(v.Constants, Constant{c.Name, c.Literal, Source{sdk.DataHeader, c.Line}})
		}
		types = append(types, v)
		sizes[t.Name] = v.Layout
	}
	for _, r := range m.Structs {
		v := Record{Name: r.Name, Layout: Layout{Align: 1}, Fields: []Field{}, Source: Source{sdk.StructHeader, r.Line}}
		for i, f := range r.Fields {
			l, ok := sizes[f.Type]
			if !ok {
				return nil, nil, fmt.Errorf("%s.%s: missing layout for %s", r.Name, f.Name, f.Type)
			}
			off, e := align(v.Size, l.Align)
			if e != nil || off > math.MaxInt64-l.Size {
				return nil, nil, fmt.Errorf("%s.%s: layout overflow", r.Name, f.Name)
			}
			v.Fields = append(v.Fields, Field{f.Name, f.Type, i, off, l, Source{sdk.StructHeader, f.Line}})
			v.Size = off + l.Size
			if l.Align > v.Align {
				v.Align = l.Align
			}
		}
		if v.Size == 0 {
			v.Size = 1
		}
		n, e := align(v.Size, v.Align)
		if e != nil {
			return nil, nil, e
		}
		v.Size = n
		sizes[v.Name] = v.Layout
		records = append(records, v)
	}
	return types, records, nil
}

func (r Report) Complete() error {
	for _, s := range r.Targets {
		if len(s.Diagnostics) > 0 {
			return fmt.Errorf("%s: %s", s.key(), strings.Join(s.Diagnostics, "; "))
		}
	}
	return nil
}
