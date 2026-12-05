package inspect

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
)

type Change struct {
	Kind    string   `json:"kind"`
	Symbol  string   `json:"symbol"`
	Reasons []string `json:"reasons,omitempty"`
	Before  any      `json:"before,omitempty"`
	After   any      `json:"after,omitempty"`
}
type TargetDiff struct {
	Key     string         `json:"key"`
	Old     *Identity      `json:"old,omitempty"`
	New     *Identity      `json:"new,omitempty"`
	Counts  map[string]int `json:"counts"`
	Changes []Change       `json:"changes"`
}
type DiffReport struct {
	Schema  int          `json:"schema"`
	Targets []TargetDiff `json:"targets"`
}

func indexed[T any](items []T, name func(T) string) map[string]T {
	m := make(map[string]T, len(items))
	for _, v := range items {
		m[name(v)] = v
	}
	return m
}
func keys[T any](a, b map[string]T) []string {
	result := make([]string, 0, len(a)+len(b))
	for k := range a {
		result = append(result, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			result = append(result, k)
		}
	}
	sort.Strings(result)
	return result
}

func Diff(old, new Report) (DiffReport, error) {
	result := DiffReport{Schema: 1, Targets: []TargetDiff{}}
	for _, r := range []Report{old, new} {
		if err := r.Complete(); err != nil {
			return result, err
		}
	}
	index := func(r Report) (map[string]*Snapshot, error) {
		m := map[string]*Snapshot{}
		for i := range r.Targets {
			s := &r.Targets[i]
			if m[s.key()] != nil {
				return nil, fmt.Errorf("ambiguous lock: multiple snapshots for %s; compare locks with a single release per slice", s.key())
			}
			m[s.key()] = s
		}
		return m, nil
	}
	a, e := index(old)
	if e != nil {
		return result, e
	}
	b, e := index(new)
	if e != nil {
		return result, e
	}
	for _, key := range keys(a, b) {
		before, after := a[key], b[key]
		d := TargetDiff{Key: key, Counts: map[string]int{}, Changes: []Change{}}
		if before != nil {
			d.Old = &before.Identity
		}
		if after != nil {
			d.New = &after.Identity
		}
		switch {
		case before == nil:
			d.add("target.added", key, nil, *d.New)
		case after == nil:
			d.add("target.removed", key, *d.Old, nil)
		default:
			d.types(before.Types, after.Types)
			d.records(before.Records, after.Records)
			d.classes(before.Classes, after.Classes)
		}
		result.Targets = append(result.Targets, d)
	}
	return result, nil
}

func (d *TargetDiff) add(kind, symbol string, old, new any, reasons ...string) {
	d.Counts[kind]++
	d.Changes = append(d.Changes, Change{kind, symbol, reasons, old, new})
}
func (d *TargetDiff) types(old, new []DataType) {
	name := func(t DataType) string { return t.Name }
	a, b := indexed(old, name), indexed(new, name)
	for _, n := range keys(a, b) {
		x, was := a[n]
		y, now := b[n]
		oldConsts, newConsts := x.Constants, y.Constants
		x.Constants = nil
		y.Constants = nil
		switch {
		case !was:
			d.add("type.added", n, nil, y)
		case !now:
			d.add("type.removed", n, x, nil)
		case x.Base != y.Base || x.Length != y.Length || x.Layout != y.Layout:
			d.add("type.changed", n, x, y)
		}
		cn := func(c Constant) string { return c.Name }
		ac, bc := indexed(oldConsts, cn), indexed(newConsts, cn)
		for _, k := range keys(ac, bc) {
			v, was := ac[k]
			w, now := bc[k]
			switch {
			case !was:
				d.add("constant.added", n+"."+k, nil, w)
			case !now:
				d.add("constant.removed", n+"."+k, v, nil)
			case v.Value != w.Value:
				d.add("constant.changed", n+"."+k, v, w)
			}
		}
	}
}

func (d *TargetDiff) records(old, new []Record) {
	name := func(r Record) string { return r.Name }
	a, b := indexed(old, name), indexed(new, name)
	for _, n := range keys(a, b) {
		x, was := a[n]
		y, now := b[n]
		xf, yf := x.Fields, y.Fields
		x.Fields = nil
		y.Fields = nil
		switch {
		case !was:
			d.add("struct.added", n, nil, y)
		case !now:
			d.add("struct.removed", n, x, nil)
		case x.Layout != y.Layout:
			d.add("struct.layout", n, x, y)
		}
		fn := func(f Field) string { return f.Name }
		af, bf := indexed(xf, fn), indexed(yf, fn)
		for _, k := range keys(af, bf) {
			v, was := af[k]
			w, now := bf[k]
			sym := n + "." + k
			switch {
			case !was:
				d.add("field.added", sym, nil, w)
			case !now:
				d.add("field.removed", sym, v, nil)
			default:
				var reasons []string
				if v.Type != w.Type {
					reasons = append(reasons, "type")
				}
				if v.Index != w.Index {
					reasons = append(reasons, "index")
				}
				if v.Offset != w.Offset {
					reasons = append(reasons, "offset")
				}
				if v.Size != w.Size {
					reasons = append(reasons, "size")
				}
				if v.Align != w.Align {
					reasons = append(reasons, "align")
				}
				if len(reasons) > 0 {
					d.add("field.changed", sym, v, w, reasons...)
				}
			}
		}
	}
}
func (m Method) signature() string {
	var types []string
	for _, p := range m.Parameters {
		types = append(types, p.Type)
	}
	return m.Result + " " + m.Name + "(" + strings.Join(types, ", ") + ")"
}
func (m Method) defaults() map[int]string {
	var values map[int]string
	for i, p := range m.Parameters {
		if p.Default != "" {
			if values == nil {
				values = map[int]string{}
			}
			values[i] = p.Default
		}
	}
	return values
}
func (d *TargetDiff) classes(old, new []Class) {
	name := func(c Class) string { return c.Name }
	a, b := indexed(old, name), indexed(new, name)
	for _, n := range keys(a, b) {
		x, was := a[n]
		y, now := b[n]
		if !was {
			d.add("class.added", n, nil, n)
		} else if !now {
			d.add("class.removed", n, n, nil)
		}
		mn := func(m Method) string { return m.Name }
		am, bm := indexed(x.Methods, mn), indexed(y.Methods, mn)
		for _, k := range keys(am, bm) {
			v, was := am[k]
			w, now := bm[k]
			sym := n + "::" + k
			switch {
			case !was:
				d.add("method.added", sym, nil, w)
			case !now:
				d.add("method.removed", sym, v, nil)
			default:
				if v.Canonical != w.Canonical || (v.Canonical == "" && v.signature() != w.signature()) {
					d.add("method.signature", sym, v, w)
				} else if v.signature() != w.signature() {
					d.add("method.declaration", sym, v, w)
				}
				if !reflect.DeepEqual(v.defaults(), w.defaults()) {
					d.add("method.defaults", sym, v, w)
				}
				if v.Kind != w.Kind {
					d.add("method.dispatch", sym, v, w)
				}
				if v.Slot != nil && w.Slot != nil && *v.Slot != *w.Slot {
					d.add("method.slot", sym, v, w)
				}
			}
		}
	}
}
