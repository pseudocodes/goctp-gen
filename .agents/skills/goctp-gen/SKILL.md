---
name: goctp-gen
description: >-
  Generate and use Go CTP, CTP-SOPT, and CTP-Mini bindings (thost, ctp, ctp_dyn, ctp_purego)
  aligned with github.com/pseudocodes/go2ctp using the pure-Go goctp-gen CLI.
  Use this skill when importing vendor CTP/SOPT/Mini SDKs, writing goctp-gen.yaml,
  generating or CI-checking Go bindings, writing MdApi/TraderApi/SPI client code,
  or auditing ABI layout and cross-version changes with inspect/diff/compare.
---

# goctp-gen Workflow

`goctp-gen` is a standalone, pure-Go (`CGO_ENABLED=0`) CLI that reads vendor **CTP / CTP-SOPT / CTP-Mini** C++ headers and native libraries (ELF / Mach-O / PE32+) to generate `go2ctp`-compatible Go packages (`thost`, `ctp`, `ctp_dyn`, `ctp_purego`).

## 1. Ensure the CLI Is Available

Check whether `goctp-gen` is installed or build it locally from source (requires Go 1.20+, no cgo or C++ compiler needed):

```sh
command -v goctp-gen || CGO_ENABLED=0 go install github.com/pseudocodes/goctp-gen/cmd/goctp-gen@latest
# Or inside the goctp-gen repository:
CGO_ENABLED=0 go build -o bin/goctp-gen ./cmd/goctp-gen
```

## 2. Inspect Vendor SDK Directories First

Before writing config or importing, always run `sdk detect` on the vendor folder(s) to verify family (`ctp`, `ctp-sopt`, `ctp-mini`), version, target/arch, variant, and candidate IDs:

```sh
goctp-gen sdk detect /path/to/vendor-sdk --json
```

Key behaviors to know:
- **64-bit only**: 32-bit DLLs/SOs (such as `win32/` beside `win64/`) are skipped automatically.
- **Split `mdapi/` + `traderapi/` folders**: Sibling single-role directories under the same parent folder (e.g. official CTP-Mini archives) are auto-merged, with strict ABI verification on shared structs.
- **Multiple candidates for the same target** (e.g. SE and SM side by side): pass `--select <candidate-id>` or point `sdk.source` to the specific distribution folder.
- **Missing binary version**: set `sdk.overrides.version` (must not conflict with binary build evidence).

## 3. Choose Backend, Mode, and Profile

| Decision | Options | Guidance |
| --- | --- | --- |
| **Backend (`backends`)** | `ctp_purego` (default pick), `ctp_dyn`, `ctp`, or omit for data-only `thost` | Use `ctp_purego` for `CGO_ENABLED=0`, cross-compilation, Windows amd64, and runtime library paths. Use `ctp_dyn` for cgo + runtime `dlopen` (Linux/macOS). Use `ctp` for compile-time cgo linking (Linux/macOS; note official Linux `.so` lacks SONAME). Multiple backends can coexist in one process. |
| **Mode (`project.mode`)** | `embedded` (default) vs `standalone` | Use `embedded` to generate directly inside a parent Go project (e.g. `internal/goctp`; must set `project.parentModule`). Use `standalone` for a self-contained Go module with managed `go.mod`/`go.sum` (must set `project.module`). |
| **Profile (`profile`)** | `sdk` vs `go2ctp` | Always use `profile: sdk` for new projects, CTP versions other than 6.7.13, `ctp-sopt`, and `ctp-mini`. Only use `profile: go2ctp` when exact 6.7.13 `go2ctp/thost` compatibility is required. |

> `goctp-gen` never probes parent directories for `go.mod`. Relative `output` and `sdk.source` paths in YAML are resolved **relative to the YAML file directory**, while a positional `DIR` on the command line is resolved **relative to the current working directory** and overrides `sdk.source`.

For the full YAML schema, CLI flags, and generated directory layout, read [references/config-and-cli.md](./references/config-and-cli.md).

## 4. Import, Generate, and Validate

1. **Create `goctp-gen.yaml`** (example for an embedded project using `ctp_purego`):
   ```yaml
   schema: 1
   project:
     mode: embedded
     parentModule: example.com/trading
     packageDir: internal/goctp
   output: ./internal/goctp
   backends: [ctp_purego]
   interfaces: [md, trader]
   sdk:
     source:
       - ./vendor-sdk/linux-amd64
       - ./vendor-sdk/macos-universal
       - ./vendor-sdk/windows-amd64
     encoding: auto
   profile: sdk
   ```
2. **Import and generate**:
   ```sh
   goctp-gen generate --import --config goctp-gen.yaml
   ```
   To add another platform of the same SDK version later, re-run with that directory:
   ```sh
   goctp-gen generate --import --config goctp-gen.yaml /path/to/windows-amd64-sdk
   ```
3. **Verify determinism and build** (always run both checks):
   ```sh
   # Read-only check: exits non-zero if any generated file is stale or missing
   goctp-gen generate --check --config goctp-gen.yaml

   # Build check (purego supports CGO_ENABLED=0 and cross-compilation)
   CGO_ENABLED=0 go build ./...
   # For ctp / ctp_dyn on Linux or macOS:
   CGO_ENABLED=1 go build ./...
   ```
   In `embedded` mode, make sure the parent `go.mod` includes the required runtime dependencies (`golang.org/x/text`, plus `github.com/ebitengine/purego` and `golang.org/x/sys` when using `ctp_purego`).

## 5. Write Client Code Against Generated Packages

When implementing or updating Go trading/market-data code that consumes generated packages, read [references/usage-and-pitfalls.md](./references/usage-and-pitfalls.md) first. Key rules:

- **SPI style differs by backend**:
  - `ctp_purego`: embed `ctp_purego.BaseMdSpi` / `ctp_purego.BaseTraderSpi` in your struct and override `On*` methods.
  - `ctp` / `ctp_dyn`: assign `On*Callback` function fields on `&ctp.BaseMdSpi{...}` / `&ctp_dyn.BaseTraderSpi{...}` (or implement `thost.MdSpi` / `thost.TraderSpi` directly).
- **Dynamic library path**: `ctp_purego` and `ctp_dyn` require `MdDynamicLibPath(path)` / `TraderDynamicLibPath(path)` at runtime; `ctp` links at build time and does not take it.
- **Factory options**: generated directly from the C++ factory signature (e.g. `MdFlowPath`, `MdUsingUDP`, `MdMultiCast`, `MdProductionMode`; omitted when absent from the SDK).
- **Encoding & memory safety**: use `.String()` for ASCII/UTF-8 and `.GBString()` for GBK/GB18030 fields like `ErrorMsg`; always value-copy `*thost.CThostFtdc*Field` callback pointers before sending across goroutines; never call `Release()` from an SDK callback thread.

## 6. Inspect ABI and Diff SDK Upgrades

Before upgrading an SDK version, inspect native struct layouts/vtables or diff two `sdk.lock.json` snapshots (always reflects raw vendor declarations, unaffected by `profile`):

```sh
# Summary or single symbol inspection (Record, Record.field, Class, Class::method)
goctp-gen inspect --config goctp-gen.yaml --target linux/amd64 --summary
goctp-gen inspect --lock out/api/sdk.lock.json --target linux/amd64 --symbol CThostFtdcReqUserLoginField

# Cross-version ABI diff (fields, offsets, method signatures, defaults, vtable slots)
goctp-gen diff --old old/api/sdk.lock.json --new new/api/sdk.lock.json --target linux/amd64 --summary

# Compare generated thost declarations against an existing go2ctp/thost baseline
goctp-gen compare --baseline ../go2ctp/thost --generated ./internal/goctp/thost
```
