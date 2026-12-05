package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestExplicitModule(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "config.yaml")
	os.WriteFile(filepath.Join(d, "go.mod"), []byte("module example.com/wrong"), 0644)
	for _, v := range []struct{ fields, want string }{{"parentModule: example.com/caller", "example.com/caller/internal/goctp"}, {"mode: standalone\n  module: example.com/goctp", "example.com/goctp"}, {"mode: embedded", ""}, {"mode: standalone\n  module: invalid module", ""}} {
		if e := os.WriteFile(p, []byte("schema: 1\nproject:\n  "+v.fields+"\n"), 0644); e != nil {
			t.Fatal(e)
		}
		c, e := Load(p)
		if v.want == "" {
			if e == nil {
				t.Fatal("invalid config accepted")
			}
		} else if e != nil || c.ImportPath() != v.want {
			t.Fatal(c, e)
		}
	}
}

func TestSDKSourcePaths(t *testing.T) {
	dir := t.TempDir()
	absolute := filepath.Join(dir, "windows")
	cases := []struct {
		yaml string
		want []string
	}{
		{"linux", []string{filepath.Join(dir, "linux")}},
		{"[linux, mac, " + absolute + "]", []string{filepath.Join(dir, "linux"), filepath.Join(dir, "mac"), absolute}},
		{"[linux, '']", nil}, {"[42]", nil}, {"{path: wrong}", nil},
	}
	for _, tc := range cases {
		p := filepath.Join(dir, "goctp-gen.yaml")
		if err := os.WriteFile(p, []byte("schema: 1\nproject: {parentModule: example.com/test}\nsdk:\n  source: "+tc.yaml+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		c, err := Load(p)
		if tc.want == nil {
			if err == nil {
				t.Errorf("accepted %s", tc.yaml)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual([]string(c.SDK.Source), tc.want) {
			t.Errorf("%s: paths=%v, err=%v", tc.yaml, c.SDK.Source, err)
		}
	}
}
