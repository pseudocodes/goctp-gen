package flow

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pseudocodes/goctp-gen/internal/thost"
)

func TestWriteSetPreservesUnmanagedFiles(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "thost"), 0755)
	p := filepath.Join(dir, "thost", "existing.go")
	if e := os.WriteFile(p, []byte("package thost"), 0644); e != nil {
		t.Fatal(e)
	}
	files := map[string][]byte{"thost/new.go": []byte(thost.Banner + "\npackage thost\n"), "thost/existing.go": []byte(thost.Banner + "\npackage thost\n")}
	if e := writeSet(dir, files, false); e == nil {
		t.Fatal("overwrote handwritten file")
	}
	if _, e := os.Stat(filepath.Join(dir, "thost/new.go")); !os.IsNotExist(e) {
		t.Fatal("partial output", e)
	}
}
