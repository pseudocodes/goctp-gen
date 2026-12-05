// Package sdk discovers vendor packages by inspecting their files without loading native code.
package sdk

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const DataHeader = "ThostFtdcUserApiDataType.h"
const StructHeader = "ThostFtdcUserApiStruct.h"

type Library struct {
	Role  string `json:"role"`
	Path  string `json:"path"`
	Build string `json:"build,omitempty"`
}
type Candidate struct {
	ID            string    `json:"id"`
	Directory     string    `json:"directory"`
	Headers       string    `json:"headers"`
	HeaderDirs    []string  `json:"headerDirs,omitempty"`
	Family        string    `json:"family"`
	Version       string    `json:"version,omitempty"`
	Target        string    `json:"target"`
	Architectures []string  `json:"architectures"`
	Variant       string    `json:"variant"`
	Libraries     []Library `json:"libraries"`
	Evidence      []string  `json:"evidence"`
}

var buildPattern = regexp.MustCompile(`v([0-9]+\.[0-9]+\.[0-9]+)(?:_[A-Za-z0-9]+)*_[0-9]{8}(?: [0-9:.]+)?`)
var miniVersionPattern = regexp.MustCompile(`\x00(V([0-9]+\.[0-9]+\.[0-9]+)(?:_[A-Za-z0-9]+)*)\x00`)
var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
var dirVersion = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])v?([0-9]+\.[0-9]+\.[0-9]+)(?:[^0-9.]|$)`)
var customVariant = regexp.MustCompile(`(?i)(?:mduserapi|traderapi)_([a-z0-9][a-z0-9_-]*)$`)
var variantPattern = regexp.MustCompile(`(?i)_(se|sm)$`)

// ReleaseVersion extracts the numeric X.Y.Z release from a library build string.
func ReleaseVersion(build string) string {
	s := strings.TrimSpace(build)
	if len(s) > 0 && (s[0] == 'v' || s[0] == 'V') {
		s = s[1:]
	}
	release, _, _ := strings.Cut(s, "_")
	release, _, _ = strings.Cut(release, " ")
	if versionPattern.MatchString(release) {
		return release
	}
	return ""
}

func detectFamily(im image) string {
	for _, names := range im.exports {
		for _, name := range names {
			if (strings.Contains(name, "CreateFtdcMdApi") || strings.Contains(name, "CreateFtdcTraderApi")) &&
				strings.Contains(name, "ctp_sopt") {
				return "ctp-sopt"
			}
		}
	}
	return "ctp"
}

func compareVersion(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		na, _ := strconv.Atoi(pa[i])
		nb, _ := strconv.Atoi(pb[i])
		if na != nb {
			if na > nb {
				return 1
			}
			return -1
		}
	}
	return len(pa) - len(pb)
}

func isFile(p string) bool { s, e := os.Stat(p); return e == nil && s.Mode().IsRegular() }
func isRoot(p string) bool {
	return isFile(filepath.Join(p, DataHeader)) && isFile(filepath.Join(p, StructHeader)) &&
		(isFile(filepath.Join(p, "ThostFtdcMdApi.h")) || isFile(filepath.Join(p, "ThostFtdcTraderApi.h")))
}

func Detect(dir string) ([]Candidate, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("SDK source must be a directory: %s", root)
	}
	var found []Candidate
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if !d.IsDir() {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".framework") {
			return filepath.SkipDir
		}
		headers := p
		if !isRoot(headers) {
			headers = filepath.Join(p, "include")
			if !isRoot(headers) {
				return nil
			}
		}
		group, err := scanRoot(root, p, headers)
		if err != nil {
			return err
		}
		found = append(found, group...)
		return filepath.SkipDir
	})
	if err != nil {
		return nil, err
	}
	found, err = mergeSplitRoles(root, found)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("no CTP SDK found under %s (expected data/struct headers and native libraries)", dir)
	}
	sort.Slice(found, func(i, j int) bool { return found[i].ID < found[j].ID })
	return found, nil
}

// mergeSplitRoles combines sibling single-role directories (such as mdapi/ and traderapi/)
// under the same parent distribution directory into a single multi-role candidate.
func mergeSplitRoles(root string, found []Candidate) ([]Candidate, error) {
	type key struct{ parent, family, target, variant string }
	groups := map[key][]int{}
	for i, c := range found {
		if len(c.Libraries) != 1 {
			continue
		}
		parent := filepath.Dir(c.Directory)
		rel, err := filepath.Rel(root, parent)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		k := key{parent, c.Family, c.Target, c.Variant}
		groups[k] = append(groups[k], i)
	}
	consumed := map[int]bool{}
	var merged []Candidate
	for k, idxs := range groups {
		if len(idxs) != 2 {
			continue
		}
		a, b := found[idxs[0]], found[idxs[1]]
		if a.Libraries[0].Role == b.Libraries[0].Role {
			continue
		}
		version := a.Version
		if b.Version != "" {
			if version == "" {
				version = b.Version
			} else if version != b.Version {
				if k.family != "ctp-mini" {
					return nil, fmt.Errorf("%s: split MD and Trader SDK versions disagree (%s vs %s)", k.parent, a.Version, b.Version)
				}
				if compareVersion(b.Version, version) > 0 {
					version = b.Version
				}
			}
		}
		// Pick the higher-version (or trader on tie) directory as the primary header source.
		primary, secondary := a, b
		if (b.Version != "" && a.Version == "") ||
			(b.Version != "" && a.Version != "" && compareVersion(b.Version, a.Version) > 0) ||
			(b.Version == a.Version && b.Libraries[0].Role == "trader") {
			primary, secondary = b, a
		}
		rebase := func(base, sub, rel string) string {
			r, err := filepath.Rel(base, filepath.Join(sub, rel))
			if err != nil {
				return filepath.ToSlash(rel)
			}
			return filepath.ToSlash(r)
		}
		pHeaders := rebase(k.parent, primary.Directory, primary.Headers)
		sHeaders := rebase(k.parent, secondary.Directory, secondary.Headers)
		var libs []Library
		var evidence []string
		for _, sub := range []Candidate{a, b} {
			subRel, _ := filepath.Rel(k.parent, sub.Directory)
			subRel = filepath.ToSlash(subRel)
			for _, l := range sub.Libraries {
				l.Path = rebase(k.parent, sub.Directory, l.Path)
				libs = append(libs, l)
			}
			for _, ev := range sub.Evidence {
				evidence = append(evidence, subRel+"/"+ev)
			}
		}
		sort.Slice(libs, func(i, j int) bool { return libs[i].Role < libs[j].Role })
		if v := dirVersion.FindStringSubmatch(filepath.Base(k.parent)); v != nil {
			if version != "" && version != v[1] {
				return nil, fmt.Errorf("%s: directory version %s conflicts with binary %s", k.parent, v[1], version)
			}
			evidence = append(evidence, "directory version hint: "+v[1])
		}
		dr, _ := filepath.Rel(root, k.parent)
		merged = append(merged, Candidate{
			ID:            filepath.ToSlash(filepath.Join(dr, k.target, k.variant)),
			Directory:     k.parent,
			Headers:       pHeaders,
			HeaderDirs:    []string{pHeaders, sHeaders},
			Family:        k.family,
			Version:       version,
			Target:        k.target,
			Architectures: primary.Architectures,
			Variant:       k.variant,
			Libraries:     libs,
			Evidence:      evidence,
		})
		consumed[idxs[0]] = true
		consumed[idxs[1]] = true
	}
	if len(consumed) == 0 {
		return found, nil
	}
	result := make([]Candidate, 0, len(found)-len(consumed)+len(merged))
	for i, c := range found {
		if !consumed[i] {
			result = append(result, c)
		}
	}
	result = append(result, merged...)
	return result, nil
}

func scanRoot(root, dir, headers string) ([]Candidate, error) {
	groups := map[string]*Candidate{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		n := d.Name()
		ext := strings.ToLower(filepath.Ext(n))
		frameworkBin := strings.Contains(p, ".framework"+string(filepath.Separator)) && strings.Contains(p, string(filepath.Separator)+"Versions"+string(filepath.Separator)) && ext == ""
		if ext != ".so" && ext != ".dll" && ext != ".dylib" && !frameworkBin {
			return nil
		}
		if frameworkBin {
			rel := filepath.ToSlash(p)
			if strings.Contains(rel, "/Versions/Current/") {
				return nil
			}
			bundle, _, _ := strings.Cut(rel, ".framework/")
			if filepath.Base(bundle) != n {
				return nil
			}
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		im, err := inspectImage(raw)
		if err != nil {
			if errors.Is(err, errUnsupported32Bit) {
				return nil
			}
			return fmt.Errorf("%s: %w", p, err)
		}
		roles := im.roles
		if len(roles) == 0 {
			return nil
		}
		if len(roles) > 1 {
			return fmt.Errorf("%s: ambiguous factory exports", p)
		}
		osname, arch := im.os, im.arches
		sort.Strings(arch)
		target := osname + "-" + strings.Join(arch, "+")
		stem := strings.TrimSuffix(n, filepath.Ext(n))
		variant := "unknown"
		if v := variantPattern.FindStringSubmatch(stem); v != nil {
			variant = strings.ToLower(v[1])
		} else if v := customVariant.FindStringSubmatch(stem); v != nil {
			variant = strings.ToLower(v[1])
		}
		family := detectFamily(im)
		builds := buildPattern.FindAllSubmatch(raw, -1)
		build, version := "", ""
		isMini := false
		for _, v := range builds {
			if version != "" && version != string(v[1]) {
				return fmt.Errorf("%s: conflicting version markers", p)
			}
			version = string(v[1])
			build = string(v[0])
		}
		if version == "" && family == "ctp" {
			minis := miniVersionPattern.FindAllSubmatch(raw, -1)
			for _, v := range minis {
				if version != "" && version != string(v[2]) {
					return fmt.Errorf("%s: conflicting version markers", p)
				}
				version = string(v[2])
				build = string(v[1])
				isMini = true
			}
			if isMini {
				family = "ctp-mini"
			}
		}
		rel, _ := filepath.Rel(dir, p)
		groupKey := target + "/" + variant
		c := groups[groupKey]
		if c == nil {
			dr, _ := filepath.Rel(root, dir)
			hr, _ := filepath.Rel(dir, headers)
			c = &Candidate{ID: filepath.ToSlash(filepath.Join(dr, target, variant)), Directory: dir, Headers: hr, Family: family, Target: target, Architectures: arch, Variant: variant}
			groups[groupKey] = c
		} else if c.Family != family {
			return fmt.Errorf("%s: mixed SDK families %s and %s", dir, c.Family, family)
		}
		if version != "" && c.Version != "" && version != c.Version {
			if !isMini {
				return fmt.Errorf("%s: MD and Trader SDK versions disagree", dir)
			}
			// CTP-Mini bundles may pair an updated Trader binary with an unchanged MD binary.
			if compareVersion(version, c.Version) > 0 {
				c.Version = version
			}
		} else if version != "" {
			c.Version = version
		}
		for _, lib := range c.Libraries {
			if lib.Role == roles[0] {
				return fmt.Errorf("%s: multiple %s libraries for %s; select a single distribution directory", dir, roles[0], groupKey)
			}
		}
		c.Libraries = append(c.Libraries, Library{roles[0], filepath.ToSlash(rel), build})
		c.Evidence = append(c.Evidence, fmt.Sprintf("%s: %s, %s factory export, build %q", filepath.ToSlash(rel), target, roles[0], build))
		return nil
	})
	if err != nil {
		return nil, err
	}
	list := make([]Candidate, 0, len(groups))
	for _, c := range groups {
		if v := dirVersion.FindStringSubmatch(filepath.Base(dir)); v != nil {
			if c.Version != "" && c.Version != v[1] {
				return nil, fmt.Errorf("%s: directory version %s conflicts with binary %s", dir, v[1], c.Version)
			}
			c.Evidence = append(c.Evidence, "directory version hint: "+v[1])
		}
		list = append(list, *c)
	}
	return list, nil
}
