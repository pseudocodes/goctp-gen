package flow

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pseudocodes/goctp-gen/internal/bindings"
	"github.com/pseudocodes/goctp-gen/internal/compare"
	"github.com/pseudocodes/goctp-gen/internal/config"
	"github.com/pseudocodes/goctp-gen/internal/header"
	"github.com/pseudocodes/goctp-gen/internal/sdk"
	"github.com/pseudocodes/goctp-gen/internal/thost"
)

type Generation struct {
	thost.Output
	Backends []string
	Skipped  []string
}

func Generate(c config.Config, check bool) (Generation, error) {
	var result Generation
	api := filepath.Join(c.Output, "api")
	l, err := sdk.ReadLock(api)
	if err != nil {
		return result, err
	}
	var gen *bindings.Generator
	if len(c.Backends) > 0 {
		gen = bindings.New(c.ImportPath(), c.Backends...)
	}
	skipped := map[string]bool{}
	for _, en := range l.Entries {
		platform, _, _ := strings.Cut(en.Target, "-")
		var targets []string
		for _, arch := range en.Architectures {
			target := platform + "-" + arch
			active := gen == nil
			for _, backend := range c.Backends {
				if bindings.Supports(backend, target) {
					active = true
				} else {
					skipped[backend+" on "+target] = true
				}
			}
			if active {
				targets = append(targets, target)
			}
		}
		if len(en.Architectures) == 0 {
			return result, fmt.Errorf("missing target architecture for %s", en.Root)
		}
		if len(targets) == 0 {
			continue
		}

		if err = sdk.Verify(api, en); err != nil {
			return result, err
		}
		read := func(n string) ([]byte, error) { return os.ReadFile(filepath.Join(api, en.Root, "include", n)) }
		a, e := read(sdk.DataHeader)
		if e != nil {
			return result, e
		}
		b, e := read(sdk.StructHeader)
		if e != nil {
			return result, e
		}
		for _, target := range targets {
			m, e := header.Parse(a, b, target)
			if e != nil {
				return result, fmt.Errorf("%s (%s): %w", en.Root, target, e)
			}
			out, e := thost.Render(m, en.Version, c.Profile)
			if e != nil {
				return result, e
			}
			if gen != nil {
				if e = gen.Add(filepath.Join(api, en.Root), en, target, c.Profile, c.Interfaces, m); e != nil {
					return result, fmt.Errorf("%s: %w", target, e)
				}
			}
			if result.Data == nil {
				result.Output = out
				continue
			}
			for _, pair := range [][2][]byte{{result.Data, out.Data}, {result.Struct, out.Struct}} {
				if bytes.Equal(pair[0], pair[1]) {
					continue
				}
				x, e := compare.Parse(pair[0])
				if e != nil {
					return result, e
				}
				y, e := compare.Parse(pair[1])
				if e != nil {
					return result, e
				}
				if diff := compare.Diff(x, y); len(diff) > 0 {
					return result, fmt.Errorf("SDK declarations disagree for %s (%s): %s", en.Root, target, diff[0])
				}
			}
		}
	}
	for combination := range skipped {
		result.Skipped = append(result.Skipped, combination)
	}
	sort.Strings(result.Skipped)
	files := map[string][]byte{"thost/ctp_datatype.go": result.Data, "thost/ctp_struct.go": result.Struct}
	if gen != nil {
		generated, e := gen.Files()
		if e != nil {
			return result, e
		}
		result.Backends = gen.GeneratedBackends()
		for name, body := range generated {
			files[name] = body
		}
	}
	if c.Project.Mode == "standalone" {
		requirements := "require golang.org/x/text v0.12.0\n"
		sums := textSums
		if c.HasBackend("ctp_purego") {
			requirements = "require (\n\tgithub.com/ebitengine/purego v0.10.2\n\tgolang.org/x/sys v0.10.0\n\tgolang.org/x/text v0.12.0\n)\n"
			sums = nativeSums + sums
		}
		files["go.mod"] = []byte(fmt.Sprintf("%s\nmodule %s\n\ngo 1.20\n\n%s", thost.Banner, c.Project.Module, requirements))
		files["go.sum"] = []byte(sums)
	}
	// Remove obsolete files only when both their directory and ownership marker match.
	for _, dir := range []string{"thost", "ctp_purego", "ctp", "ctp_dyn"} {
		paths, e := filepath.Glob(filepath.Join(c.Output, dir, "*"))
		if e != nil {
			return result, e
		}
		for _, p := range paths {
			ext := filepath.Ext(p)
			if ext != ".go" && ext != ".cc" {
				continue
			}
			key := dir + "/" + filepath.Base(p)
			if _, ok := files[key]; ok {
				continue
			}
			old, e := os.ReadFile(p)
			if e != nil {
				return result, e
			}
			if ownedGo(old) {
				files[key] = nil
			}
		}
	}
	return result, writeSet(c.Output, files, check)
}

const textSums = "golang.org/x/text v0.12.0 h1:k+n5B8goJNdU7hSvEtMUz3d1Q6D/XW4COJSJR6fN0mc=\ngolang.org/x/text v0.12.0/go.mod h1:TvPlkZtksWOMsz7fbANvkp4WM8x/WCo/om8BMLbz+aE=\n"
const nativeSums = "github.com/ebitengine/purego v0.10.2 h1:W809HbnvzAxgdm+aOvlSekrM16wGCdT/e76+9tS7gzE=\ngithub.com/ebitengine/purego v0.10.2/go.mod h1:iIjxzd6CiRiOG0UyXP+V1+jWqUXVjPKLAI0mRfJZTmQ=\ngolang.org/x/sys v0.10.0 h1:SqMFp9UcQJZa+pmYuAKjd9xq1f0j5rLcDIk0mj4qAsA=\ngolang.org/x/sys v0.10.0/go.mod h1:oPkhp1MJrh7nUepCBck5+mAzfO9JrbApNNgaTdGDITg=\n"

func ownedGo(b []byte) bool {
	for _, line := range strings.Split(string(b), "\n") {
		if line == thost.Banner {
			return true
		}
		if line != "" && !strings.HasPrefix(line, "//go:build ") && !strings.HasPrefix(line, "// +build ") {
			return false
		}
	}
	return false
}

func writeSet(root string, files map[string][]byte, check bool) error {
	// Serialize publication; never take ownership of an existing handwritten file.
	guard := filepath.Join(root, ".goctp-gen-generating")
	if !check {
		if e := os.Mkdir(guard, 0700); e != nil {
			return e
		}
		defer os.Remove(guard)
	}
	var changed []string
	for name, want := range files {
		p := filepath.Join(root, name)
		old, e := os.ReadFile(p)
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if bytes.Equal(old, want) {
			continue
		}
		if e == nil && !ownedGo(old) && !(name == "go.sum" && (string(old) == textSums || string(old) == nativeSums+textSums)) {
			return fmt.Errorf("unmanaged file %s", p)
		}
		changed = append(changed, name)
	}
	sort.Strings(changed)
	if len(changed) == 0 {
		return nil
	}
	if check {
		return fmt.Errorf("stale generated files: %v", changed)
	}
	stage, e := os.MkdirTemp(root, ".goctp-gen-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(stage)
	for _, name := range changed {
		if files[name] == nil {
			continue
		}
		dest := filepath.Join(stage, "new", name)
		if e = os.MkdirAll(filepath.Dir(dest), 0755); e != nil {
			return e
		}
		if e = os.WriteFile(dest, files[name], 0644); e != nil {
			return e
		}
	}
	var published, backups []string
	defer func() {
		if e != nil {
			for _, p := range published {
				os.Remove(filepath.Join(root, p))
			}
			for _, p := range backups {
				os.Rename(filepath.Join(stage, "old", p), filepath.Join(root, p))
			}
		}
	}()
	for _, name := range changed {
		p := filepath.Join(root, name)
		if e = os.MkdirAll(filepath.Dir(p), 0755); e != nil {
			return e
		}
		if _, statErr := os.Stat(p); statErr == nil {
			backup := filepath.Join(stage, "old", name)
			if e = os.MkdirAll(filepath.Dir(backup), 0755); e != nil {
				return e
			}
			if e = os.Rename(p, backup); e != nil {
				return e
			}
			backups = append(backups, name)
		}
		if files[name] == nil {
			continue
		}
		if e = os.Rename(filepath.Join(stage, "new", name), p); e != nil {
			return e
		}
		published = append(published, name)
	}
	return nil
}
