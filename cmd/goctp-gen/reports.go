package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"github.com/pseudocodes/goctp-gen/internal/config"
	"github.com/pseudocodes/goctp-gen/internal/inspect"
)

func reportCommand(command string, args []string, w io.Writer) error {
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	asJSON := f.Bool("json", false, "emit structured JSON")
	summary := f.Bool("summary", false, "show counts only")
	target := f.String("target", "", "select GOOS/GOARCH, e.g. linux/amd64")
	variant := f.String("variant", "", "select SDK variant, e.g. se")
	symbol := f.String("symbol", "", "select a record, Record.field, class, or Class::method")
	var cfg, lock, old, new string
	if command == "inspect" {
		f.StringVar(&cfg, "config", "goctp-gen.yaml", "configuration file")
		f.StringVar(&lock, "lock", "", "explicit SDK lock file")
	} else {
		f.StringVar(&old, "old", "", "old SDK lock file")
		f.StringVar(&new, "new", "", "new SDK lock file")
	}
	if e := f.Parse(args); e != nil {
		return e
	}
	if f.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", f.Args())
	}
	filter := inspect.Filter{Target: *target, Variant: *variant}
	emit := func(v any) error { enc := json.NewEncoder(w); enc.SetIndent("", "  "); return enc.Encode(v) }
	if command == "inspect" {
		if lock == "" {
			c, e := config.Load(cfg)
			if e != nil {
				return e
			}
			lock = filepath.Join(c.Output, "api", "sdk.lock.json")
		} else {
			both := false
			f.Visit(func(a *flag.Flag) {
				if a.Name == "config" {
					both = true
				}
			})
			if both {
				return fmt.Errorf("choose --config or --lock")
			}
		}
		r, e := inspect.Load(lock, filter)
		if e != nil {
			return e
		}
		if len(r.Targets) == 0 {
			return fmt.Errorf("no matching SDK target for %+v", filter)
		}
		r = r.Select(*symbol)
		if *asJSON {
			if *summary {
				e = emit(r.Summary())
			} else {
				e = emit(r)
			}
			if e != nil {
				return e
			}
		} else {
			r.Print(w, *summary)
		}
		if e = r.Complete(); e != nil {
			return e
		}
		if *symbol != "" {
			for _, t := range r.Targets {
				if len(t.Types)+len(t.Records)+len(t.Classes) > 0 {
					return nil
				}
			}
			return fmt.Errorf("symbol %q not found", *symbol)
		}
		return nil
	}
	if old == "" || new == "" {
		return fmt.Errorf("diff requires --old and --new SDK lock files")
	}
	a, e := inspect.Load(old, filter)
	if e != nil {
		return fmt.Errorf("old SDK: %w", e)
	}
	b, e := inspect.Load(new, filter)
	if e != nil {
		return fmt.Errorf("new SDK: %w", e)
	}
	if len(a.Targets)+len(b.Targets) == 0 {
		return fmt.Errorf("no matching SDK target for %+v", filter)
	}
	r, e := inspect.Diff(a, b)
	if e != nil {
		return e
	}
	r = r.Select(*symbol)
	if *asJSON {
		if *summary {
			return emit(r.Summary())
		}
		return emit(r)
	}
	r.Print(w, *summary)
	return nil
}
