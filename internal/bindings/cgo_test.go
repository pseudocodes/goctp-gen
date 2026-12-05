package bindings

import (
	"strings"
	"testing"
)

func TestUnixBackendFlags(t *testing.T) {
	for _, target := range []string{"linux-amd64", "darwin-arm64"} {
		lib := "lib/thostmduserapi_sm.so"
		if strings.HasPrefix(target, "darwin") {
			lib = "lib/thostmduserapi_sm.framework/Versions/A/thostmduserapi_sm"
		}
		for _, backend := range []string{"ctp", "ctp_dyn"} {
			b, e := cgoFlags(backend, target, "ctp/6.7.13/test/sm", []string{lib})
			if e != nil {
				t.Fatal(e)
			}
			if !strings.Contains(string(b), "/include") || strings.Contains(string(b), "thostmduserapi_sm") != (backend == "ctp") {
				t.Fatal(string(b))
			}
			if strings.Contains(string(b), "-ldl") != (backend == "ctp_dyn" && target == "linux-amd64") {
				t.Fatal(string(b))
			}
		}
	}
}
func TestCGOOnlyWindows(t *testing.T) {
	g := New("example.org/trading/internal/goctp", "ctp", "ctp_dyn")
	if Supports("ctp", "windows-amd64") || Supports("ctp_dyn", "windows-amd64") {
		t.Fatal("unexpected Windows cgo target")
	}
	if _, err := g.Files(); err == nil {
		t.Fatal("accepted Windows-only/no SDK plan")
	}
}
