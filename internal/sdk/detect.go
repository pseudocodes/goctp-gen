// Package sdk discovers vendor packages by inspecting their files without loading native code.
package sdk

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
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
	Family        string    `json:"family"`
	Version       string    `json:"version,omitempty"`
	Target        string    `json:"target"`
	Architectures []string  `json:"architectures"`
	Variant       string    `json:"variant"`
	Libraries     []Library `json:"libraries"`
	Evidence      []string  `json:"evidence"`
}

var buildPattern = regexp.MustCompile(`v([0-9]+\.[0-9]+\.[0-9]+)(?:_[A-Za-z0-9]+)*_[0-9]{8}(?: [0-9:.]+)?`)
var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
var dirVersion = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])v?([0-9]+\.[0-9]+\.[0-9]+)(?:[^0-9.]|$)`)
var customVariant = regexp.MustCompile(`(?i)(?:mduserapi|traderapi)_([a-z0-9][a-z0-9_-]*)$`)
var variantPattern = regexp.MustCompile(`(?i)_(se|sm)$`)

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
	if len(found) == 0 {
		return nil, fmt.Errorf("no CTP SDK found under %s (expected data/struct headers and native libraries)", dir)
	}
	sort.Slice(found, func(i, j int) bool { return found[i].ID < found[j].ID })
	return found, nil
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
		builds := buildPattern.FindAllSubmatch(raw, -1)
		build, version := "", ""
		for _, v := range builds {
			if version != "" && version != string(v[1]) {
				return fmt.Errorf("%s: conflicting version markers", p)
			}
			version = string(v[1])
			build = string(v[0])
		}
		rel, _ := filepath.Rel(dir, p)
		groupKey := target + "/" + variant
		c := groups[groupKey]
		if c == nil {
			dr, _ := filepath.Rel(root, dir)
			hr, _ := filepath.Rel(dir, headers)
			c = &Candidate{ID: filepath.ToSlash(filepath.Join(dr, target, variant)), Directory: dir, Headers: hr, Family: "ctp", Target: target, Architectures: arch, Variant: variant}
			groups[groupKey] = c
		}
		if version != "" && c.Version != "" && version != c.Version {
			return fmt.Errorf("%s: MD and Trader SDK versions disagree", dir)
		}
		if version != "" {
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
