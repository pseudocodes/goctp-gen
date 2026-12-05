package inspect

import (
	"reflect"
	"strings"
	"testing"

	"github.com/pseudocodes/goctp-gen/internal/header"
)

func TestLayoutPaddingNestedAndArray(t *testing.T) {
	m := header.Model{Types: []header.Type{{Name: "B", Base: "char"}, {Name: "I", Base: "int"}, {Name: "A", Base: "char", Length: 3}, {Name: "D", Base: "double"}}, Structs: []header.Struct{
		{Name: "Child", Fields: []header.Field{{Name: "a", Type: "A"}, {Name: "i", Type: "I"}}},
		{Name: "Row", Fields: []header.Field{{Name: "tag", Type: "B"}, {Name: "child", Type: "Child"}, {Name: "d", Type: "D"}, {Name: "end", Type: "B"}}},
		{Name: "Empty"},
	}}
	_, rs, e := layouts(m)
	if e != nil {
		t.Fatal(e)
	}
	var offsets []int64
	for _, f := range rs[1].Fields {
		offsets = append(offsets, f.Offset)
	}
	if rs[0].Layout != (Layout{8, 4}) || rs[1].Layout != (Layout{32, 8}) || rs[2].Layout != (Layout{1, 1}) || !reflect.DeepEqual(offsets, []int64{0, 4, 16, 24}) {
		t.Fatal(rs)
	}
}
func one(s Snapshot) Report { return Report{1, []Snapshot{s}} }
func slot(n int) *int       { return &n }
func TestDiffIgnoresLocationsCommentsAndParameterNames(t *testing.T) {
	a := Snapshot{Identity: Identity{Family: "ctp", Target: "linux/amd64", Variant: "se"}, Classes: []Class{{"Api", []Method{{Name: "M", Kind: "virtual", Slot: slot(0), Result: "int", Parameters: []Parameter{{"a", "int", "1"}}}}}}}
	b := a
	b.Classes = []Class{{"Api", []Method{{Name: "M", Kind: "virtual", Slot: slot(0), Result: "int", Parameters: []Parameter{{"renamed", "int", "1"}}, Source: Source{"api.h", 25}}}}}
	d, e := Diff(one(a), one(b))
	if e != nil || len(d.Targets[0].Changes) != 0 {
		t.Fatal(d, e)
	}
	b.Classes[0].Methods[0].Parameters[0].Default = "2"
	d, e = Diff(one(a), one(b))
	if e != nil || !reflect.DeepEqual(d.Targets[0].Counts, map[string]int{"method.defaults": 1}) {
		t.Fatal(d, e)
	}
}
func TestDirectionsAndMovedSlots(t *testing.T) {
	old := Snapshot{Identity: Identity{Family: "ctp", Target: "linux/amd64", Variant: "se"}, Classes: []Class{{"Spi", []Method{{Name: "A", Kind: "virtual", Slot: slot(0), Result: "void"}, {Name: "Factory", Kind: "static", Result: "int"}}}}}
	new := old
	new.Classes = []Class{{"Spi", []Method{{Name: "B", Kind: "virtual", Slot: slot(0), Result: "void"}, {Name: "A", Kind: "virtual", Slot: slot(1), Result: "void", Parameters: []Parameter{{"v", "int", ""}}}, {Name: "Factory", Kind: "static", Result: "int"}}}}
	d, e := Diff(one(old), one(new))
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(d.Targets[0].Counts, map[string]int{"method.slot": 1, "method.signature": 1, "method.added": 1}) {
		t.Fatal(d)
	}
	rev, _ := Diff(one(new), one(old))
	if rev.Targets[0].Counts["method.removed"] != 1 {
		t.Fatal(rev)
	}
	new.Target = "darwin/arm64"
	d, e = Diff(one(old), one(new))
	if e != nil || len(d.Targets) != 2 || d.Targets[0].Counts["target.added"] != 1 || d.Targets[1].Counts["target.removed"] != 1 {
		t.Fatal(d, e)
	}
	old.Diagnostics = []string{"unknown type X"}
	if _, e := Diff(one(old), one(new)); e == nil || !strings.Contains(e.Error(), "unknown type") {
		t.Fatal("reported a partial comparison", e)
	}
}
func TestFieldTypeIndexOffsetAndSize(t *testing.T) {
	old := Snapshot{Identity: Identity{Target: "linux/amd64"}, Records: []Record{{Name: "R", Layout: Layout{4, 4}, Fields: []Field{{Name: "F", Type: "I", Layout: Layout{4, 4}}}}}}
	new := old
	new.Records = []Record{{Name: "R", Layout: Layout{16, 8}, Fields: []Field{{Name: "tag", Type: "I", Layout: Layout{4, 4}}, {Name: "F", Type: "D", Index: 1, Offset: 8, Layout: Layout{8, 8}}}}}
	d, e := Diff(one(old), one(new))
	if e != nil {
		t.Fatal(e)
	}
	changes := d.Select("R.F").Targets[0].Changes
	if len(changes) != 1 || !reflect.DeepEqual(changes[0].Reasons, []string{"type", "index", "offset", "size", "align"}) {
		t.Fatal(changes)
	}
}

func TestCanonicalMethodTypesAndIncompleteSnapshot(t *testing.T) {
	id := Identity{Family: "ctp", Variant: "se", Target: "linux/amd64"}
	headers := map[string][]byte{"include/ThostFtdcUserApiDataType.h": []byte("typedef int Count;"), "include/ThostFtdcUserApiStruct.h": []byte("struct Row {Count n;};"), "include/ThostFtdcMdApi.h": []byte("class CThostFtdcMdSpi {public: virtual void On(Count n) {};}; class CThostFtdcMdApi {public: virtual void Init()=0;};")}
	old := snapshot(id, headers)
	headers["include/ThostFtdcUserApiDataType.h"] = []byte("typedef double Count;")
	updated := snapshot(id, headers)
	d, e := Diff(one(old), one(updated))
	if e != nil || d.Targets[0].Counts["method.signature"] != 1 {
		t.Fatal("typedef signature change missing", d, e)
	}
	method := updated.Classes[1].Methods[0]
	if method.Canonical != "void On(double)" {
		t.Fatal(method)
	}
	headers["include/ThostFtdcMdApi.h"] = []byte("class CThostFtdcMdApi : public Unknown {};")
	incomplete := snapshot(id, headers)
	if len(incomplete.Diagnostics) == 0 || len(incomplete.Records) != 1 {
		t.Fatal(incomplete)
	}
	if _, e = Diff(one(incomplete), one(updated)); e == nil {
		t.Fatal("accepted incomplete snapshot")
	}
}
