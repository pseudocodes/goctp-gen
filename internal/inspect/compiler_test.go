package inspect

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Independent, opt-in maintainer oracle. No compiler invocation or compiler
// dependency is present in the goctp-gen executable.
type clangNode struct {
	Kind, Name, StorageClass, Init          string
	IsImplicit, CompleteDefinition, Virtual bool
	Type                                    struct{ QualType string }
	Value                                   json.RawMessage
	Inner                                   []clangNode
}

func cppType(s string) string {
	s = strings.Join(strings.Fields(s), "")
	if !strings.Contains(s, "*") {
		s = strings.TrimPrefix(s, "const")
	}
	return s
}
func literal(n clangNode) string {
	if len(n.Value) > 0 {
		var v string
		if json.Unmarshal(n.Value, &v) == nil {
			return v
		}
		return string(n.Value)
	}
	for _, c := range n.Inner {
		if v := literal(c); v != "" {
			return v
		}
	}
	return ""
}
func verifyCompiler(t *testing.T, cxx, include string, s Snapshot) {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "verify.cc")
	var cpp strings.Builder
	fmt.Fprintln(&cpp, "#include \"ThostFtdcMdApi.h\"\n#include \"ThostFtdcTraderApi.h\"")
	fields := 0
	for _, r := range s.Records {
		fmt.Fprintf(&cpp, "static_assert(sizeof(%s)==%d && alignof(%s)==%d, \"%s\");\n", r.Name, r.Size, r.Name, r.Align, r.Name)
		for _, f := range r.Fields {
			fields++
			fmt.Fprintf(&cpp, "static_assert(__builtin_offsetof(%s,%s)==%d && sizeof(decltype(%s::%s))==%d && alignof(decltype(%s::%s))==%d, \"%s.%s\");\n", r.Name, f.Name, f.Offset, r.Name, f.Name, f.Size, r.Name, f.Name, f.Align, r.Name, f.Name)
		}
	}
	for _, c := range s.Classes {
		m := "Init"
		if strings.HasSuffix(c.Name, "Spi") {
			m = "OnFrontConnected"
		}
		fmt.Fprintf(&cpp, "void probe(%s* p){p->%s();}\n", c.Name, m)
	}
	if e := os.WriteFile(source, []byte(cpp.String()), 0600); e != nil {
		t.Fatal(e)
	}
	run := func(args ...string) []byte {
		t.Helper()
		argv := []string{"-target", "x86_64-unknown-linux-gnu", "-std=c++11", "-I", include}
		argv = append(argv, args...)
		argv = append(argv, source)
		cmd := exec.Command(cxx, argv...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		b, e := cmd.Output()
		if e != nil {
			t.Fatalf("compiler verification: %v\n%s", e, stderr.String())
		}
		return b
	}
	astJSON := run("-Xclang", "-ast-dump=json", "-Xclang", "-ast-dump-filter=CThostFtdc", "-fsyntax-only")
	dec := json.NewDecoder(bytes.NewReader(astJSON))
	records := indexed(s.Records, func(r Record) string { return r.Name })
	classes := indexed(s.Classes, func(c Class) string { return c.Name })
	methods := 0
	for {
		var n clangNode
		if e := dec.Decode(&n); e == io.EOF {
			break
		} else if e != nil {
			t.Fatal(e)
		}
		if n.Kind != "CXXRecordDecl" || !n.CompleteDefinition {
			continue
		}
		if cl, ok := classes[n.Name]; ok {
			ms := indexed(cl.Methods, func(m Method) string { return m.Name })
			for _, child := range n.Inner {
				if child.Kind != "CXXMethodDecl" || child.IsImplicit {
					continue
				}
				m, ok := ms[child.Name]
				if !ok {
					t.Fatalf("%s: undeclared compiler method %s", cl.Name, child.Name)
				}
				delete(ms, child.Name)
				methods++
				ret, _, _ := strings.Cut(child.Type.QualType, "(")
				if cppType(ret) != m.Result || (child.StorageClass == "static") != (m.Kind == "static") || child.Virtual != (m.Slot != nil) {
					t.Fatal("method type", cl.Name, m.Name, child.Type.QualType)
				}
				i := 0
				for _, param := range child.Inner {
					if param.Kind != "ParmVarDecl" {
						continue
					}
					if i >= len(m.Parameters) {
						t.Fatal("missing parameter", m.Name)
					}
					expected := m.Parameters[i]
					if cppType(param.Type.QualType) != expected.Type || param.Name != expected.Name || literal(param) != expected.Default {
						t.Fatalf("%s.%s parameter %d: compiler %s %s default %q, report %+v", cl.Name, m.Name, i, param.Type.QualType, param.Name, literal(param), expected)
					}
					i++
				}
				if i != len(m.Parameters) {
					t.Fatal("extra parameter", m.Name)
				}
			}
			if len(ms) != 0 {
				t.Fatal("extra snapshot methods", ms)
			}
			delete(classes, n.Name)
			continue
		}
		r, ok := records[n.Name]
		if !ok {
			t.Fatal("missing struct", n.Name)
		}
		delete(records, n.Name)
		i := 0
		for _, child := range n.Inner {
			if child.Kind != "FieldDecl" {
				continue
			}
			if i >= len(r.Fields) || r.Fields[i].Name != child.Name || r.Fields[i].Type != cppType(child.Type.QualType) {
				t.Fatal("field declaration mismatch", r.Name, child.Name, i)
			}
			i++
		}
		if i != len(r.Fields) {
			t.Fatal("extra fields", r.Name)
		}
	}
	if len(records)+len(classes) != 0 {
		t.Fatalf("unverified declarations: %d records, %d classes", len(records), len(classes))
	}
	dump := string(run("-Xclang", "-fdump-vtable-layouts", "-S", "-emit-llvm", "-o", os.DevNull))
	table := regexp.MustCompile(`^VTable indices for '([^']+)' `)
	row := regexp.MustCompile(`^\s*(\d+) \| .*?([A-Za-z_][A-Za-z_0-9]*)::([A-Za-z_][A-Za-z_0-9]*)\(`)
	slots := map[string]int{}
	for _, c := range s.Classes {
		for _, m := range c.Methods {
			if m.Slot != nil {
				slots[c.Name+"::"+m.Name] = *m.Slot
			}
		}
	}
	total := len(slots)
	active := ""
	for _, line := range strings.Split(dump, "\n") {
		if m := table.FindStringSubmatch(line); m != nil {
			active = m[1]
			continue
		}
		if line == "" {
			active = ""
		}
		if active == "" {
			continue
		}
		if m := row.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[1])
			k := m[2] + "::" + m[3]
			v, ok := slots[k]
			if m[2] != active || !ok || v != n {
				t.Fatal("compiler vtable mismatch", k, n, v)
			}
			delete(slots, k)
		}
	}
	if len(slots) > 0 {
		t.Fatal("compiler did not confirm virtual slots", slots)
	}
	t.Logf("Linux amd64 %s: compiler verified %d record layouts, %d fields, %d method signatures/default lists and %d virtual slots", s.Version, len(s.Records), fields, methods, total)
}
