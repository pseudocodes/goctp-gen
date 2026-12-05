package sdk

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/pseudocodes/goctp-gen/internal/header"
)

type Asset struct {
	Path         string `json:"path"`
	SHA256       string `json:"sha256"`
	SourceSHA256 string `json:"originalSHA256,omitempty"`
	Encoding     string `json:"encoding,omitempty"`
}
type Entry struct {
	Root          string    `json:"root"`
	Family        string    `json:"family"`
	Version       string    `json:"version"`
	Target        string    `json:"target"`
	Variant       string    `json:"variant"`
	Architectures []string  `json:"architectures"`
	Headers       []Asset   `json:"headers"`
	Libraries     []Library `json:"libraries"`
	Assets        []Asset   `json:"assets"`
	Evidence      []string  `json:"evidence"`
}
type Lock struct {
	Schema  int     `json:"schema"`
	Entries []Entry `json:"entries"`
}

func Digest(b []byte) string { x := sha256.Sum256(b); return hex.EncodeToString(x[:]) }
func hashFile(p string) (string, error) {
	f, e := os.Open(p)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	_, e = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), e
}

func ReadLock(api string) (Lock, error) {
	return ReadLockFile(filepath.Join(api, "sdk.lock.json"))
}

// ReadLockFile also accepts a named lock snapshot beside its imported asset directories.
func ReadLockFile(file string) (Lock, error) {
	var l Lock
	b, e := os.ReadFile(file)
	if e != nil {
		return l, e
	}
	if e = json.Unmarshal(b, &l); e != nil {
		return l, e
	}
	if l.Schema != 1 || len(l.Entries) == 0 {
		return l, fmt.Errorf("invalid sdk.lock.json")
	}
	for _, entry := range l.Entries {
		if !filepath.IsLocal(entry.Root) || entry.Root == "." {
			return l, fmt.Errorf("invalid entry root %q", entry.Root)
		}
		for _, a := range append(append([]Asset{}, entry.Headers...), entry.Assets...) {
			if !filepath.IsLocal(a.Path) || a.Path == "." {
				return l, fmt.Errorf("invalid asset path %q", a.Path)
			}
		}
	}
	return l, nil
}

func copyFile(src, dst string, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	in, e := os.Open(src)
	if e != nil {
		return e
	}
	defer in.Close()
	out, e := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode.Perm())
	if e != nil {
		return e
	}
	_, err := io.Copy(out, in)
	e = out.Close()
	if err != nil {
		return err
	}
	return e
}

// Preserve relative links confined to this framework. Do not follow links while walking it.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			target, e := os.Readlink(p)
			if e != nil {
				return e
			}
			if filepath.IsAbs(target) || !filepath.IsLocal(filepath.Join(filepath.Dir(rel), target)) {
				return fmt.Errorf("external framework link %s", p)
			}
			return os.Symlink(target, to)
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported SDK asset %s", p)
		}
		return copyFile(p, to, info.Mode())
	})
}

func stageEntry(c Candidate, stage, encoding, override string) (Entry, error) {
	version := c.Version
	if override != "" {
		if !versionPattern.MatchString(override) {
			return Entry{}, fmt.Errorf("invalid version override %q", override)
		}
		if version != "" && version != override {
			return Entry{}, fmt.Errorf("version override conflicts with binary build %q", version)
		}
		version = override
	}
	if version == "" {
		return Entry{}, fmt.Errorf("%s: unknown binary version; confirm sdk.overrides.version", c.ID)
	}
	en := Entry{Root: filepath.ToSlash(filepath.Join(c.Family, version, c.Target, c.Variant)), Family: c.Family, Version: version, Target: c.Target, Variant: c.Variant, Architectures: c.Architectures, Evidence: c.Evidence}
	if override != "" {
		en.Evidence = append(append([]string{}, en.Evidence...), "configured version: "+override)
	}
	dir := filepath.Join(stage, en.Root)
	if err := os.MkdirAll(filepath.Join(dir, "include"), 0755); err != nil {
		return en, err
	}
	var e error
	headerDirs := c.HeaderDirs
	if len(headerDirs) == 0 {
		headerDirs = []string{c.Headers}
	}
	primaryNorm := map[string][]byte{}
	copiedHeaders := map[string]bool{}
	for idx, hrel := range headerDirs {
		headerDir := filepath.Join(c.Directory, hrel)
		// The current SDK's local include graph is flat; include all vendor header siblings.
		headers, e := os.ReadDir(headerDir)
		if e != nil {
			return en, e
		}
		secNorm := map[string][]byte{}
		secAPIs := map[string][]byte{}
		for _, d := range headers {
			ext := strings.ToLower(filepath.Ext(d.Name()))
			if ext != ".h" && ext != ".hpp" {
				continue
			}
			raw, e := os.ReadFile(filepath.Join(headerDir, d.Name()))
			if e != nil {
				return en, e
			}
			norm, enc, e := Normalize(raw, encoding)
			if e != nil {
				return en, fmt.Errorf("%s: %w", d.Name(), e)
			}
			if idx == 0 {
				primaryNorm[d.Name()] = norm
			} else {
				secNorm[d.Name()] = norm
				if copiedHeaders[d.Name()] {
					if d.Name() != DataHeader && d.Name() != StructHeader && !bytes.Equal(primaryNorm[d.Name()], norm) {
						return en, fmt.Errorf("conflicting header %s across split SDK directories", d.Name())
					}
					continue
				}
				switch d.Name() {
				case "ThostFtdcMdApi.h":
					secAPIs["Md"] = norm
				case "ThostFtdcTraderApi.h":
					secAPIs["Trader"] = norm
				}
			}
			rel := "include/" + d.Name()
			if e = os.WriteFile(filepath.Join(dir, rel), norm, 0644); e != nil {
				return en, e
			}
			copiedHeaders[d.Name()] = true
			en.Headers = append(en.Headers, Asset{rel, Digest(norm), Digest(raw), enc})
		}
		if idx > 0 && (!bytes.Equal(primaryNorm[DataHeader], secNorm[DataHeader]) || !bytes.Equal(primaryNorm[StructHeader], secNorm[StructHeader])) {
			if e := verifyMergedHeaders(primaryNorm, secNorm, secAPIs, c.Target, c.Architectures); e != nil {
				return en, fmt.Errorf("%s: %w", c.ID, e)
			}
		}
	}
	sort.Slice(en.Headers, func(i, j int) bool { return en.Headers[i].Path < en.Headers[j].Path })
	copied := map[string]bool{}
	for _, lib := range c.Libraries {
		src := filepath.Join(c.Directory, lib.Path)
		dest := "lib/" + filepath.Base(src)
		if prefix, tail, ok := strings.Cut(lib.Path, ".framework/"); ok {
			base := prefix + ".framework"
			dst := "lib/" + filepath.Base(base)
			if !copied[dst] {
				if e = copyTree(filepath.Join(c.Directory, base), filepath.Join(dir, dst)); e != nil {
					return en, e
				}
				copied[dst] = true
			}
			dest = dst + "/" + tail
		} else if e = copyFile(src, filepath.Join(dir, dest), 0755); e != nil {
			return en, e
		}
		lib.Path = dest
		en.Libraries = append(en.Libraries, lib)
	}
	for _, name := range []string{"error.xml", "error.dtd"} {
		for _, sub := range append([]string{"."}, headerDirs...) {
			src := filepath.Join(c.Directory, sub, name)
			if isFile(src) {
				if e = copyFile(src, filepath.Join(dir, "lib", name), 0644); e != nil {
					return en, e
				}
				break
			}
		}
	}
	// Hash the complete packaged asset tree, including framework contents and relative link text.
	e = filepath.WalkDir(filepath.Join(dir, "lib"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		h, err := assetDigest(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		en.Assets = append(en.Assets, Asset{Path: filepath.ToSlash(rel), SHA256: h})
		return nil
	})
	return en, e
}
func assetDigest(p string) (string, error) {
	s, e := os.Lstat(p)
	if e != nil {
		return "", e
	}
	if s.Mode()&os.ModeSymlink != 0 {
		v, e := os.Readlink(p)
		return Digest([]byte("link:" + v)), e
	}
	return hashFile(p)
}
func Verify(api string, en Entry) error {
	for _, a := range append(append([]Asset{}, en.Headers...), en.Assets...) {
		h, e := assetDigest(filepath.Join(api, en.Root, a.Path))
		if e != nil {
			return e
		}
		if h != a.SHA256 {
			return fmt.Errorf("%s/%s: SHA-256 mismatch", en.Root, a.Path)
		}
	}
	return nil
}

func Import(candidates []Candidate, output, encoding, version string) (Lock, error) {
	var l Lock
	api := filepath.Join(output, "api")
	if err := os.MkdirAll(api, 0755); err != nil {
		return l, err
	}
	guard := filepath.Join(api, ".importing")
	if err := os.Mkdir(guard, 0700); err != nil {
		return l, fmt.Errorf("acquire import lock %s: %w", guard, err)
	}
	defer os.Remove(guard)
	old, err := ReadLock(api)
	if err != nil && !os.IsNotExist(err) {
		return l, err
	}
	l = old
	l.Schema = 1
	stage, err := os.MkdirTemp(api, ".stage-")
	if err != nil {
		return l, err
	}
	defer os.RemoveAll(stage)
	existing := map[string]Entry{}
	for _, en := range old.Entries {
		existing[en.Root] = en
	}
	var additions []Entry
	for _, c := range candidates {
		en, e := stageEntry(c, stage, encoding, version)
		if e != nil {
			return l, e
		}
		if prev, ok := existing[en.Root]; ok {
			if !reflect.DeepEqual(prev, en) {
				return l, fmt.Errorf("different SDK already imported at %s; use a separate output", en.Root)
			}
			if e = Verify(api, prev); e != nil {
				return l, e
			}
			continue
		}
		dst := filepath.Join(api, en.Root)
		if _, e = os.Lstat(dst); !os.IsNotExist(e) {
			return l, fmt.Errorf("SDK destination already exists: %s", dst)
		}
		additions = append(additions, en)
		existing[en.Root] = en
	}
	if len(additions) == 0 {
		return l, nil
	}
	l.Entries = append(l.Entries, additions...)
	sort.Slice(l.Entries, func(i, j int) bool { return l.Entries[i].Root < l.Entries[j].Root })
	raw, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return l, err
	}
	lockTmp := filepath.Join(stage, "sdk.lock.json")
	if err = os.WriteFile(lockTmp, append(raw, '\n'), 0644); err != nil {
		return l, err
	}
	var installed []string
	defer func() {
		if err != nil {
			for _, dir := range installed {
				os.RemoveAll(dir)
			}
		}
	}()
	for _, en := range additions {
		dst := filepath.Join(api, en.Root)
		if err = os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return l, err
		}
		if err = os.Rename(filepath.Join(stage, en.Root), dst); err != nil {
			return l, err
		}
		installed = append(installed, dst)
	}
	err = os.Rename(lockTmp, filepath.Join(api, "sdk.lock.json"))
	return l, err
}

// verifyMergedHeaders ensures that when split role directories (e.g. mdapi/ and
// traderapi/) carry different DataType/Struct headers, every type and struct
// reachable from the secondary API header has an identical ABI layout in the
// primary headers.
func verifyMergedHeaders(primary, secondary, secAPIs map[string][]byte, targetKey string, arches []string) error {
	if len(secAPIs) == 0 {
		return nil
	}
	platform, _, _ := strings.Cut(targetKey, "-")
	for _, arch := range arches {
		target := platform + "-" + arch
		pModel, err := header.Parse(primary[DataHeader], primary[StructHeader], target)
		if err != nil {
			return fmt.Errorf("parse primary headers (%s): %w", target, err)
		}
		sModel, err := header.Parse(secondary[DataHeader], secondary[StructHeader], target)
		if err != nil {
			return fmt.Errorf("parse secondary headers (%s): %w", target, err)
		}
		if pModel.Namespace != sModel.Namespace {
			return fmt.Errorf("split SDK namespaces disagree: %q vs %q", pModel.Namespace, sModel.Namespace)
		}
		pTypes := map[string]header.Type{}
		for _, t := range pModel.Types {
			pTypes[t.Name] = t
		}
		sTypes := map[string]header.Type{}
		for _, t := range sModel.Types {
			sTypes[t.Name] = t
		}
		pStructs := map[string]header.Struct{}
		for _, s := range pModel.Structs {
			pStructs[s.Name] = s
		}
		sStructs := map[string]header.Struct{}
		for _, s := range sModel.Structs {
			sStructs[s.Name] = s
		}
		for kind, apiBytes := range secAPIs {
			secAPI, err := header.ParseAPI(apiBytes, target, kind)
			if err != nil {
				return fmt.Errorf("parse secondary %s API (%s): %w", kind, target, err)
			}
			if secAPI.Namespace != pModel.Namespace {
				return fmt.Errorf("split %s API namespace %q disagrees with primary %q", kind, secAPI.Namespace, pModel.Namespace)
			}
			builtins := map[string]bool{
				"void": true, "bool": true, "char": true, "short": true, "int": true,
				"unsigned int": true, "long long": true, "float": true, "double": true,
				"CThostFtdc" + kind + "Api": true, "CThostFtdc" + kind + "Spi": true,
			}
			checked := map[string]bool{}
			var checkType func(string) error
			checkType = func(raw string) error {
				base := strings.TrimRight(raw, "*")
				_, inT := sTypes[base]
				_, inS := sStructs[base]
				if !builtins[base] && !inT && !inS {
					base = strings.TrimPrefix(base, "const")
				}
				if builtins[base] || checked[base] {
					return nil
				}
				checked[base] = true
				if st, ok := sTypes[base]; ok {
					pt, exists := pTypes[base]
					if !exists || pt.Base != st.Base || pt.Length != st.Length {
						return fmt.Errorf("split SDK type %s differs between primary and secondary headers", base)
					}
					return nil
				}
				if ss, ok := sStructs[base]; ok {
					ps, exists := pStructs[base]
					if !exists || len(ps.Fields) != len(ss.Fields) {
						return fmt.Errorf("split SDK struct %s differs between primary and secondary headers", base)
					}
					for i, sf := range ss.Fields {
						pf := ps.Fields[i]
						if pf.Name != sf.Name || pf.Type != sf.Type {
							return fmt.Errorf("split SDK struct %s field %d differs: %s %s vs %s %s", base, i, pf.Type, pf.Name, sf.Type, sf.Name)
						}
						if err := checkType(sf.Type); err != nil {
							return err
						}
					}
					return nil
				}
				return fmt.Errorf("split SDK unresolved type %q", raw)
			}
			for _, group := range [][]header.Method{secAPI.Static, secAPI.Methods, secAPI.Callbacks} {
				for _, m := range group {
					if err := checkType(m.Result); err != nil {
						return fmt.Errorf("%s: %w", m.Name, err)
					}
					for _, p := range m.Params {
						if err := checkType(p.Type); err != nil {
							return fmt.Errorf("%s(%s): %w", m.Name, p.Name, err)
						}
					}
				}
			}
		}
	}
	return nil
}
