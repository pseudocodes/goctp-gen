// Package config reads explicit project identity. It never probes an ancestor go.mod.
package config

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/mod/module"
	"gopkg.in/yaml.v3"
)

// SourcePaths accepts either the original scalar path or a YAML list of SDK roots.
type SourcePaths []string

func (paths *SourcePaths) UnmarshalYAML(node *yaml.Node) error {
	nodes := node.Content
	switch node.Kind {
	case yaml.ScalarNode:
		if node.ShortTag() == "!!str" && node.Value == "" {
			*paths = nil
			return nil
		}
		nodes = []*yaml.Node{node}
	case yaml.SequenceNode:
	default:
		return fmt.Errorf("sdk.source must be a path or a list of paths (line %d)", node.Line)
	}
	var result SourcePaths
	for _, n := range nodes {
		if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" || strings.TrimSpace(n.Value) == "" {
			return fmt.Errorf("sdk.source: expected a nonempty path at line %d", n.Line)
		}
		result = append(result, n.Value)
	}
	*paths = result
	return nil
}

type Config struct {
	Schema  int
	Project struct {
		Mode         string
		ParentModule string `yaml:"parentModule"`
		Module       string
		PackageDir   string `yaml:"packageDir"`
	}
	Output string
	SDK    struct {
		Source    SourcePaths
		Encoding  string
		Overrides struct{ Version string }
	}
	Profile    string
	Backends   []string
	Interfaces []string
}

func Load(file string) (Config, error) {
	var c Config
	f, err := os.Open(file)
	if err != nil {
		return c, err
	}
	defer f.Close()
	d := yaml.NewDecoder(f)
	d.KnownFields(true)
	if err = d.Decode(&c); err != nil {
		return c, err
	}
	if err = d.Decode(new(any)); err != io.EOF {
		return c, fmt.Errorf("expected one YAML document")
	}
	if c.Schema != 1 {
		return c, fmt.Errorf("expected schema: 1")
	}
	if c.Project.Mode == "" {
		c.Project.Mode = "embedded"
	}
	switch c.Project.Mode {
	case "embedded":
		if c.Project.Module != "" || c.Project.ParentModule == "" {
			return c, fmt.Errorf("embedded mode requires project.parentModule only")
		}
		if err := module.CheckPath(c.Project.ParentModule); err != nil {
			return c, err
		}
		if c.Project.PackageDir == "" {
			c.Project.PackageDir = "internal/goctp"
		}
		if c.Project.PackageDir != path.Clean(c.Project.PackageDir) || strings.HasPrefix(c.Project.PackageDir, "/") {
			return c, fmt.Errorf("invalid project.packageDir")
		}
		if err := module.CheckImportPath(c.ImportPath()); err != nil {
			return c, err
		}
		if c.Output == "" {
			c.Output = c.Project.PackageDir
		}
	case "standalone":
		if c.Project.ParentModule != "" || c.Project.PackageDir != "" {
			return c, fmt.Errorf("standalone mode requires project.module only")
		}
		if err := module.CheckPath(c.Project.Module); err != nil {
			return c, err
		}
		if c.Output == "" {
			c.Output = "goctp"
		}
	default:
		return c, fmt.Errorf("unknown project.mode %q", c.Project.Mode)
	}
	if c.Profile == "" {
		c.Profile = "go2ctp"
	}
	if c.Profile != "go2ctp" && c.Profile != "sdk" {
		return c, fmt.Errorf("unknown profile %q", c.Profile)
	}
	backends := map[string]bool{}
	for _, b := range c.Backends {
		if backends[b] || (b != "ctp" && b != "ctp_dyn" && b != "ctp_purego") {
			return c, fmt.Errorf("unsupported or duplicate backend %q", b)
		}
		backends[b] = true
	}
	if len(c.Interfaces) == 0 {
		c.Interfaces = []string{"md", "trader"}
	}
	seen := map[string]bool{}
	for _, name := range c.Interfaces {
		if seen[name] || (name != "md" && name != "trader") {
			return c, fmt.Errorf("invalid or duplicate interface %q", name)
		}
		seen[name] = true
	}

	base, err := filepath.Abs(filepath.Dir(file))
	if err != nil {
		return c, err
	}
	if !filepath.IsAbs(c.Output) {
		c.Output = filepath.Join(base, c.Output)
	}
	for i, dir := range c.SDK.Source {
		if !filepath.IsAbs(dir) {
			c.SDK.Source[i] = filepath.Join(base, dir)
		}
	}
	return c, nil
}
func (c Config) ImportPath() string {
	if c.Project.Mode == "standalone" {
		return c.Project.Module
	}
	return c.Project.ParentModule + "/" + c.Project.PackageDir
}

func (c Config) HasBackend(name string) bool {
	for _, b := range c.Backends {
		if b == name {
			return true
		}
	}
	return false
}
