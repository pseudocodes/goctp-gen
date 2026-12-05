package inspect

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/pseudocodes/goctp-gen/internal/sdk"
)

// Use imported headers, never the go2ctp Go compatibility projections.
func TestRealVersionDiff(t *testing.T) {
	older, repo := os.Getenv("GOCTP_GEN_SDK_6711"), os.Getenv("GOCTP_GEN_GO2CTP")
	if older == "" || repo == "" {
		t.Skip("set GOCTP_GEN_SDK_6711 and GOCTP_GEN_GO2CTP to validate the vendor SDKs")
	}
	var reports []Report
	for _, src := range []string{older, filepath.Join(repo, "ctp", "lib")} {
		cs, e := sdk.Detect(src)
		if e != nil {
			t.Fatal(e)
		}
		var linux []sdk.Candidate
		for _, c := range cs {
			if c.Target == "linux-amd64" && c.Variant == "se" {
				linux = append(linux, c)
			}
		}
		if len(linux) != 1 {
			t.Fatal("expected exactly one Linux amd64 SE distribution", linux)
		}
		out := t.TempDir()
		if _, e = sdk.Import(linux, out, "auto", ""); e != nil {
			t.Fatal(e)
		}
		lock := filepath.Join(out, "api", "sdk.lock.json")
		// Named lock snapshots must use their own contents, not a sibling's default filename.
		named := filepath.Join(out, "api", "release.lock.json")
		if e = os.Rename(lock, named); e != nil {
			t.Fatal(e)
		}
		r, e := Load(named, Filter{Target: "linux/amd64"})
		if e != nil || len(r.Targets) != 1 {
			t.Fatal(r, e)
		}
		if e = r.Complete(); e != nil {
			t.Fatal(e)
		}
		s := r.Targets[0]
		if cxx := os.Getenv("GOCTP_GEN_VERIFY_CLANGXX"); cxx != "" {
			verifyCompiler(t, cxx, filepath.Join(filepath.Dir(lock), s.Root, "include"), s)
		}
		reports = append(reports, r)
	}
	old, new := reports[0], reports[1]
	if old.Targets[0].Version != "6.7.11" || new.Targets[0].Version != "6.7.13" {
		t.Fatal("unexpected input versions")
	}
	d, e := Diff(old, new)
	if e != nil {
		t.Fatal(e)
	}
	want := map[string]int{"type.added": 6, "constant.added": 18, "struct.added": 17, "struct.layout": 6, "field.added": 203, "field.changed": 4, "method.added": 21, "method.signature": 1, "method.defaults": 1, "method.slot": 160}
	if !reflect.DeepEqual(d.Targets[0].Counts, want) {
		t.Fatal(d.Targets[0].Counts)
	}
	for _, tc := range []struct{ symbol, kind, before, after string }{
		{"CThostFtdcTraderApi::SubscribePrivateTopic", "method.signature", "void SubscribePrivateTopic(THOST_TE_RESUME_TYPE)", "void SubscribePrivateTopic(THOST_TE_RESUME_TYPE, int)"},
		{"CThostFtdcTraderSpi::OnRspUserLogin", "method.slot", "4", "5"},
		{"CThostFtdcTraderSpi::OnRtnOrder", "method.slot", "75", "76"},
		{"CThostFtdcReqUserLoginSMField.AppID", "field.changed", "359", "376"},
	} {
		found := false
		for _, c := range d.Select(tc.symbol).Targets[0].Changes {
			if c.Kind != tc.kind {
				continue
			}
			found = true
			describe := func(a any) string {
				switch v := a.(type) {
				case Method:
					if tc.kind == "method.slot" {
						return fmt.Sprint(*v.Slot)
					}
					return v.signature()
				case Field:
					return fmt.Sprint(v.Offset)
				}
				panic("unexpected test value")
			}
			if describe(c.Before) != tc.before || describe(c.After) != tc.after {
				t.Fatal(tc.symbol, c)
			}
		}
		if !found {
			t.Fatal("missing", tc.symbol)
		}
	}
	self, e := Diff(new, new)
	if e != nil || len(self.Targets[0].Changes) != 0 {
		t.Fatal("nonempty self-diff", e)
	}
}
