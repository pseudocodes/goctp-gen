package inspect

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

func (s Source) String() string { return fmt.Sprintf("%s:%d", s.File, s.Line) }
func (l Layout) String() string { return fmt.Sprintf("size=%d align=%d", l.Size, l.Align) }
func (m Method) String() string {
	var params []string
	for _, p := range m.Parameters {
		v := strings.ReplaceAll(p.Type, "constchar", "const char") + " " + p.Name
		if p.Default != "" {
			v += " = " + p.Default
		}
		params = append(params, v)
	}
	dispatch := m.Kind
	if m.Slot != nil {
		dispatch = fmt.Sprintf("slot[%d]", *m.Slot)
	}
	display := fmt.Sprintf("%s %s %s(%s)  %s", dispatch, strings.ReplaceAll(m.Result, "constchar", "const char"), m.Name, strings.Join(params, ", "), m.Source)
	if m.Canonical != "" && m.Canonical != strings.ReplaceAll(m.signature(), "constchar", "const char") {
		display += "  [" + m.Canonical + "]"
	}
	return display
}
func detail(v any) string {
	switch x := v.(type) {
	case nil:
		return "—"
	case Method:
		return x.String()
	case Field:
		return fmt.Sprintf("%s %s index=%d offset=%d %s  %s", x.Type, x.Name, x.Index, x.Offset, x.Layout, x.Source)
	case Record:
		return fmt.Sprintf("%s %s  %s", x.Name, x.Layout, x.Source)
	case DataType:
		base := x.Base
		if x.Length > 0 {
			base += fmt.Sprintf("[%d]", x.Length)
		}
		return fmt.Sprintf("%s %s  %s", base, x.Layout, x.Source)
	case Constant:
		return x.Value + "  " + x.Source.String()
	case Identity:
		return x.Version + " " + x.Root
	default:
		return fmt.Sprint(v)
	}
}
func match(symbol, query string) bool {
	return query == "" || symbol == query || strings.HasSuffix(symbol, "::"+query) || strings.HasSuffix(symbol, "."+query) || strings.HasPrefix(symbol, query+".") || strings.HasPrefix(symbol, query+"::")
}

func (r Report) Print(w io.Writer, summary bool) {
	for _, s := range r.Targets {
		count := s.count()
		fmt.Fprintf(w, "%s SDK %s (%s): %d types, %d structs, %d fields, %d classes\n", s.key(), s.Version, s.Root, count.Types, count.Records, count.Fields, len(count.Classes))
		for _, err := range s.Diagnostics {
			fmt.Fprintln(w, "  diagnostic:", err)
		}
		if !summary {
			for _, t := range s.Types {
				fmt.Fprintln(w, "  type", t.Name, detail(t))
				for _, c := range t.Constants {
					fmt.Fprintln(w, "    const", c.Name, detail(c))
				}
			}
			for _, v := range s.Records {
				fmt.Fprintln(w, "  struct", detail(v))
				for _, f := range v.Fields {
					fmt.Fprintln(w, "    field", detail(f))
				}
			}
		}
		for i, c := range s.Classes {
			n := count.Classes[i]
			fmt.Fprintf(w, "  %s: %d virtual, %d static\n", n.Name, n.Virtual, n.Static)
			if !summary {
				for _, m := range c.Methods {
					fmt.Fprintln(w, "   ", m.String())
				}
			}
		}
	}
}

// Select restricts detail to an exact declaration or one class/record family.
func (r Report) Select(symbol string) Report {
	if symbol == "" {
		return r
	}
	out := Report{Schema: r.Schema}
	for _, s := range r.Targets {
		t := s
		t.Types = nil
		t.Records = nil
		t.Classes = nil
		for _, v := range s.Types {
			if match(v.Name, symbol) {
				t.Types = append(t.Types, v)
				continue
			}
			orig := v.Constants
			v.Constants = nil
			for _, c := range orig {
				if match(v.Name+"."+c.Name, symbol) {
					v.Constants = append(v.Constants, c)
				}
			}
			if len(v.Constants) > 0 {
				t.Types = append(t.Types, v)
			}
		}
		for _, v := range s.Records {
			if match(v.Name, symbol) {
				t.Records = append(t.Records, v)
				continue
			}
			orig := v.Fields
			v.Fields = nil
			for _, f := range orig {
				if match(v.Name+"."+f.Name, symbol) {
					v.Fields = append(v.Fields, f)
				}
			}
			if len(v.Fields) > 0 {
				t.Records = append(t.Records, v)
			}
		}
		for _, v := range s.Classes {
			if match(v.Name, symbol) {
				t.Classes = append(t.Classes, v)
				continue
			}
			orig := v.Methods
			v.Methods = nil
			for _, m := range orig {
				if match(v.Name+"::"+m.Name, symbol) {
					v.Methods = append(v.Methods, m)
				}
			}
			if len(v.Methods) > 0 {
				t.Classes = append(t.Classes, v)
			}
		}
		out.Targets = append(out.Targets, t)
	}
	return out
}

func (r DiffReport) Select(symbol string) DiffReport {
	if symbol == "" {
		return r
	}
	out := DiffReport{Schema: r.Schema}
	for _, d := range r.Targets {
		t := d
		t.Counts = map[string]int{}
		t.Changes = []Change{}
		for _, v := range d.Changes {
			if match(v.Symbol, symbol) {
				t.Changes = append(t.Changes, v)
				t.Counts[v.Kind]++
			}
		}
		out.Targets = append(out.Targets, t)
	}
	return out
}
func (r DiffReport) Print(w io.Writer, summary bool) {
	for _, d := range r.Targets {
		old, new := "—", "—"
		if d.Old != nil {
			old = d.Old.Version
		}
		if d.New != nil {
			new = d.New.Version
		}
		fmt.Fprintf(w, "%s  %s -> %s: %d changes\n", d.Key, old, new, len(d.Changes))
		var kinds []string
		for k := range d.Counts {
			kinds = append(kinds, k)
		}
		sort.Strings(kinds)
		for _, k := range kinds {
			fmt.Fprintf(w, "  %s: %d\n", k, d.Counts[k])
		}
		if !summary {
			for _, v := range d.Changes {
				why := ""
				if len(v.Reasons) > 0 {
					why = " [" + strings.Join(v.Reasons, ", ") + "]"
				}
				fmt.Fprintf(w, "%s %s%s\n  - %s\n  + %s\n", v.Kind, v.Symbol, why, detail(v.Before), detail(v.After))
			}
		}
	}
}

type ClassCount struct {
	Name    string `json:"name"`
	Static  int    `json:"static"`
	Virtual int    `json:"virtual"`
}
type SnapshotCount struct {
	Identity
	Types       int          `json:"types"`
	Records     int          `json:"records"`
	Fields      int          `json:"fields"`
	Classes     []ClassCount `json:"classes"`
	Diagnostics []string     `json:"diagnostics,omitempty"`
}

func (s Snapshot) count() SnapshotCount {
	t := SnapshotCount{Identity: s.Identity, Types: len(s.Types), Records: len(s.Records), Diagnostics: s.Diagnostics}
	for _, v := range s.Records {
		t.Fields += len(v.Fields)
	}
	for _, c := range s.Classes {
		v := ClassCount{Name: c.Name}
		for _, m := range c.Methods {
			if m.Slot == nil {
				v.Static++
			} else {
				v.Virtual++
			}
		}
		t.Classes = append(t.Classes, v)
	}
	return t
}
func (r Report) Summary() any {
	var targets []SnapshotCount
	for _, s := range r.Targets {
		targets = append(targets, s.count())
	}
	return struct {
		Schema  int             `json:"schema"`
		Targets []SnapshotCount `json:"targets"`
	}{r.Schema, targets}
}
func (r DiffReport) Summary() any {
	type count struct {
		Key    string         `json:"key"`
		Old    *Identity      `json:"old,omitempty"`
		New    *Identity      `json:"new,omitempty"`
		Total  int            `json:"total"`
		Counts map[string]int `json:"counts"`
	}
	var targets []count
	for _, d := range r.Targets {
		targets = append(targets, count{d.Key, d.Old, d.New, len(d.Changes), d.Counts})
	}
	return struct {
		Schema  int     `json:"schema"`
		Targets []count `json:"targets"`
	}{r.Schema, targets}
}
