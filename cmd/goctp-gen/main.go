package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pseudocodes/goctp-gen/internal/compare"
	"github.com/pseudocodes/goctp-gen/internal/config"
	"github.com/pseudocodes/goctp-gen/internal/flow"
	"github.com/pseudocodes/goctp-gen/internal/sdk"
)

const usage = `goctp-gen — CTP SDK data and Go bindings
  goctp-gen sdk detect DIR [--json]
  goctp-gen sdk import [DIR] [--config goctp-gen.yaml] [--select ID]
  goctp-gen inspect [--config FILE | --lock FILE] [--target GOOS/GOARCH] [--symbol NAME] [--summary] [--json]
  goctp-gen diff --old FILE --new FILE [--target GOOS/GOARCH] [--symbol NAME] [--summary] [--json]
  goctp-gen generate [--config goctp-gen.yaml] [--check | --import [--select ID] [DIR]]
  goctp-gen compare --baseline DIR --generated DIR
`

func run(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Print(usage)
		return nil
	}
	cmd := args[0]
	args = args[1:]
	if cmd == "inspect" || cmd == "diff" {
		return reportCommand(cmd, args, os.Stdout)
	}
	if cmd == "sdk" {
		if len(args) == 0 {
			return fmt.Errorf("sdk requires detect or import")
		}
		cmd += " " + args[0]
		args = args[1:]
	}
	f := flag.NewFlagSet(cmd, flag.ContinueOnError)
	var file, selectID, baseline, generated, dir string
	var asJSON, check, importFirst bool
	switch cmd {
	case "sdk detect", "sdk import":
		if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
			dir = args[0]
			args = args[1:]
		}
		if cmd == "sdk detect" {
			f.BoolVar(&asJSON, "json", false, "JSON output")
		} else {
			f.StringVar(&file, "config", "goctp-gen.yaml", "configuration file")
			f.StringVar(&selectID, "select", "", "candidate ID")
		}
	case "generate":
		f.StringVar(&file, "config", "goctp-gen.yaml", "configuration file")
		f.BoolVar(&check, "check", false, "verify without writing")
		f.BoolVar(&importFirst, "import", false, "import the SDK from DIR or sdk.source before generating")
		f.StringVar(&selectID, "select", "", "SDK candidate ID (with --import)")
	case "compare":
		f.StringVar(&baseline, "baseline", "", "existing thost directory")
		f.StringVar(&generated, "generated", "", "generated thost directory")
	default:
		return fmt.Errorf("unknown command %q\n%s", cmd, usage)
	}
	if err := f.Parse(args); err != nil {
		return err
	}
	if importFirst && check {
		return fmt.Errorf("--check is read-only and cannot be combined with --import")
	}
	if cmd == "generate" && selectID != "" && !importFirst {
		return fmt.Errorf("--select requires --import")
	}
	if f.NArg() == 1 && dir == "" && (strings.HasPrefix(cmd, "sdk ") || importFirst) {
		dir = f.Arg(0)
	} else if f.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", f.Args())
	}
	switch cmd {
	case "compare":
		if baseline == "" || generated == "" {
			return fmt.Errorf("compare requires --baseline and --generated")
		}
		rs, e := compare.Directories(baseline, generated)
		if e != nil {
			return e
		}
		total := 0
		for _, r := range rs {
			fmt.Printf("%s: %d declarations, %d differences\n", r.File, r.Declarations, len(r.Differences))
			for _, d := range r.Differences {
				fmt.Println(d)
			}
			total += len(r.Differences)
		}
		if total > 0 {
			return fmt.Errorf("%d API differences", total)
		}
		return nil
	case "sdk detect":
		if dir == "" {
			return fmt.Errorf("detect requires an SDK directory")
		}
		cs, e := sdk.Detect(dir)
		if e != nil {
			return e
		}
		if asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(cs)
		}
		for _, c := range cs {
			fmt.Printf("%s  family=%s version=%q arch=%v\n", c.ID, c.Family, c.Version, c.Architectures)
			for _, v := range c.Evidence {
				fmt.Println("  " + v)
			}
		}
		return nil
	}
	c, e := config.Load(file)
	if e != nil {
		return e
	}
	if cmd == "sdk import" {
		return importSDK(c, dir, selectID)
	}
	if importFirst {
		if err := importSDK(c, dir, selectID); err != nil {
			return err
		}
	}
	o, e := flow.Generate(c, check)
	if e != nil {
		return e
	}
	fmt.Printf("%s/thost: %d types, %d constants, %d structs, %d fields\n", c.ImportPath(), o.Types, o.Constants, o.Structs, o.Fields)
	for _, b := range o.Backends {
		fmt.Printf("%s/%s: %s\n", c.ImportPath(), b, strings.Join(c.Interfaces, ", "))
	}
	for _, s := range o.Skipped {
		fmt.Println("unsupported target skipped:", s)
	}
	for _, k := range o.Excluded {
		fmt.Println("go2ctp compatibility exclusion:", k)
	}
	return nil
}
func importSDK(c config.Config, dir, selectID string) error {
	dirs := c.SDK.Source
	if dir != "" {
		dirs = []string{dir}
	}
	if len(dirs) == 0 {
		return fmt.Errorf("import requires DIR or sdk.source")
	}
	var cs []sdk.Candidate
	for _, source := range dirs {
		candidates, e := sdk.Detect(source)
		if e != nil {
			return fmt.Errorf("detect SDK in %s: %w", source, e)
		}
		cs = append(cs, candidates...)
	}
	seen := map[string]sdk.Candidate{}
	unique := make([]sdk.Candidate, 0, len(cs))
	for _, v := range cs {
		if selectID != "" && selectID != v.ID {
			continue
		}
		if prev, ok := seen[v.Target]; ok {
			if prev.Directory == v.Directory && prev.Variant == v.Variant {
				continue
			}
			return fmt.Errorf("multiple SDKs for %s: %s (%s) and %s (%s); select a source DIR or use --select", v.Target, prev.Directory, prev.ID, v.Directory, v.ID)
		}
		seen[v.Target] = v
		unique = append(unique, v)
	}
	if selectID != "" && len(unique) != 1 {
		return fmt.Errorf("unknown or ambiguous candidate %q", selectID)
	}
	l, e := sdk.Import(unique, c.Output, c.SDK.Encoding, c.SDK.Overrides.Version)
	if e != nil {
		return e
	}
	fmt.Printf("%s: %d SDK target(s)\n", filepath.Join(c.Output, "api/sdk.lock.json"), len(l.Entries))
	return nil
}

func main() {
	if e := run(os.Args[1:]); e != nil {
		if e == flag.ErrHelp {
			return
		}
		fmt.Fprintln(os.Stderr, "goctp-gen:", e)
		os.Exit(1)
	}
}
