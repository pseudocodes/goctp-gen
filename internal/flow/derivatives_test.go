package flow_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/pseudocodes/goctp-gen/internal/config"
	"github.com/pseudocodes/goctp-gen/internal/flow"
	"github.com/pseudocodes/goctp-gen/internal/inspect"
	"github.com/pseudocodes/goctp-gen/internal/sdk"
)

func testDerivativeSDK(t *testing.T, envVar, wantFamily, wantVersion string) {
	t.Helper()
	root := os.Getenv(envVar)
	if root == "" {
		t.Skipf("set %s to a local %s SDK directory", envVar, wantFamily)
	}
	candidates, err := sdk.Detect(root)
	if err != nil {
		t.Fatal(err)
	}
	var filtered []sdk.Candidate
	for _, c := range candidates {
		if c.Family == wantFamily {
			filtered = append(filtered, c)
		}
	}
	if len(filtered) == 0 {
		t.Fatalf("no %s candidates detected under %s", wantFamily, root)
	}
	out := filepath.Join(t.TempDir(), "out")
	if _, err := sdk.Import(filtered, out, "auto", ""); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(t.TempDir(), "goctp-gen.yaml")
	yaml := "schema: 1\nproject:\n  mode: standalone\n  module: example.com/test/" + wantFamily + "\noutput: " + out + "\nbackends: [ctp, ctp_dyn, ctp_purego]\ninterfaces: [md, trader]\nprofile: sdk\n"
	if err := os.WriteFile(cfgFile, []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := flow.Generate(cfg, false); err != nil {
		t.Fatal(err)
	}
	if _, err := flow.Generate(cfg, true); err != nil {
		t.Fatalf("generate --check failed: %v", err)
	}
	rep, err := inspect.Load(filepath.Join(out, "api", "sdk.lock.json"), inspect.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if err := rep.Complete(); err != nil {
		t.Fatalf("inspect diagnostics: %v", err)
	}
	for _, target := range rep.Targets {
		if target.Family != wantFamily || target.Version != wantVersion {
			t.Fatalf("unexpected target identity: %+v", target.Identity)
		}
	}
	for _, goos := range []string{"linux", "windows"} {
		cmd := exec.Command("go", "build", "./thost", "./ctp_purego")
		cmd.Dir = out
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH=amd64")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build (%s/amd64) failed: %v\n%s", goos, err, output)
		}
	}
}

func TestDerivativeSOPT(t *testing.T) {
	testDerivativeSDK(t, "GOCTP_GEN_SDK_SOPT", "ctp-sopt", "3.7.5")
}

func TestDerivativeMini(t *testing.T) {
	testDerivativeSDK(t, "GOCTP_GEN_SDK_MINI", "ctp-mini", "1.7.7")
}
