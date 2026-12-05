package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pseudocodes/goctp-gen/internal/sdk"
)

func reportFixture(t *testing.T, version, methods string) string {
	t.Helper()
	dir := t.TempDir()
	entry := sdk.Entry{Root: "sdk", Family: "ctp", Variant: "se", Target: "linux-amd64", Version: version, Architectures: []string{"amd64"}}
	inc := filepath.Join(dir, entry.Root, "include")
	if err := os.MkdirAll(inc, 0755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		sdk.DataHeader: "typedef int Count;", sdk.StructHeader: "struct Row {Count count;};",
		"ThostFtdcMdApi.h": "class CThostFtdcMdSpi {public:" + methods + "}; class CThostFtdcMdApi {public: virtual void Init() = 0;};",
	} {
		if err := os.WriteFile(filepath.Join(inc, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
		entry.Headers = append(entry.Headers, sdk.Asset{Path: "include/" + name, SHA256: sdk.Digest([]byte(body))})
	}
	b, err := json.Marshal(sdk.Lock{Schema: 1, Entries: []sdk.Entry{entry}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sdk.lock.json")
	if err = os.WriteFile(path, b, 0644); err != nil {
		t.Fatal(err)
	}
	return path
}
func TestReportCommands(t *testing.T) {
	old := reportFixture(t, "1", "virtual void OnA() {};")
	new := reportFixture(t, "2", "virtual void OnB() {}; virtual void OnA() {};")
	var b bytes.Buffer
	if err := reportCommand("inspect", []string{"--lock", old, "--symbol", "OnA", "--json"}, &b); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(b.Bytes()) || !strings.Contains(b.String(), `"slot": 0`) {
		t.Fatal(b.String())
	}
	b.Reset()
	if err := reportCommand("diff", []string{"--old", old, "--new", new, "--target", "linux/amd64", "--symbol", "OnA"}, &b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "method.slot CThostFtdcMdSpi::OnA") || strings.Contains(b.String(), "OnB") {
		t.Fatal(b.String())
	}
	b.Reset()
	if err := reportCommand("diff", []string{"--old", old, "--new", old, "--summary", "--json"}, &b); err != nil || !strings.Contains(b.String(), `"total": 0`) {
		t.Fatal(b.String(), err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(old), "sdk", "include", sdk.StructHeader), []byte("changed"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := reportCommand("diff", []string{"--old", old, "--new", new}, &b); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatal("unverified data accepted", err)
	}
}
