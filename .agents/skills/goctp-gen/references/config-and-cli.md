# goctp-gen Configuration, CLI, and Layout Reference

## YAML Configuration Schema (`schema: 1`)

Unknown fields are rejected. Every relative path in YAML is resolved relative to the YAML file's directory.

| Field | Type | Required | Default | Details |
| --- | --- | --- | --- | --- |
| `schema` | `int` | Yes | — | Must be `1`. |
| `project.mode` | `string` | No | `embedded` | `embedded` or `standalone`. |
| `project.parentModule` | `string` | `embedded` only | — | Parent Go module path (e.g. `example.com/trading`). Forbidden in `standalone`. |
| `project.packageDir` | `string` | No (`embedded` only) | `internal/goctp` | Clean relative subpackage path (no leading `/`). Forbidden in `standalone`. |
| `project.module` | `string` | `standalone` only | — | Standalone Go module path (e.g. `example.com/goctp`). Forbidden in `embedded`. |
| `output` | `string` | No | `project.packageDir` (`embedded`) or `goctp` (`standalone`) | Output root directory. |
| `backends` | `[]string` | No | `[]` (data-only `thost`) | Subset of `[ctp, ctp_dyn, ctp_purego]`, no duplicates. |
| `interfaces` | `[]string` | No | `[md, trader]` | Subset of `[md, trader]`, no duplicates. |
| `sdk.source` | `string` or `[]string` | On `--import` unless `DIR` passed | `[]` | Single SDK dir, parent dir of multiple SDKs, or list of platform SDK dirs. |
| `sdk.encoding` | `string` | No | `auto` | `auto` (UTF-8 BOM/valid UTF-8 → GBK → GB18030), `utf-8`, `gbk`, or `gb18030`. |
| `sdk.overrides.version` | `string` | No | `""` | Explicit `X.Y.Z` when binary version cannot be extracted; errors if conflicting with binary evidence. |
| `profile` | `string` | No | `go2ctp` | `sdk` (full raw declarations; required for non-6.7.13, `ctp-sopt`, `ctp-mini`) or `go2ctp` (6.7.13 baseline compatibility). |

### Standalone Mode Example

```yaml
schema: 1
project:
  mode: standalone
  module: example.com/trading/goctp
output: ./out/goctp
backends: [ctp, ctp_dyn, ctp_purego]
interfaces: [md, trader]
sdk:
  source:
    - ./vendor-sdk/linux-amd64
    - ./vendor-sdk/windows-amd64
  encoding: auto
profile: sdk
```

## CLI Subcommands

```text
goctp-gen sdk detect DIR [--json]
goctp-gen sdk import [DIR] [--config goctp-gen.yaml] [--select ID]
goctp-gen generate [--config goctp-gen.yaml] [--check | --import [--select ID] [DIR]]
goctp-gen inspect [--config FILE | --lock FILE] [--target GOOS/GOARCH] [--variant NAME] [--symbol NAME] [--summary] [--json]
goctp-gen diff --old FILE --new FILE [--target GOOS/GOARCH] [--variant NAME] [--symbol NAME] [--summary] [--json]
goctp-gen compare --baseline DIR --generated DIR
```

Notes:
- `--check` and `--import` are mutually exclusive; `--select` requires `--import` on `generate`.
- Positional `DIR` overrides `sdk.source` and is resolved relative to the current working directory.
- After import, `api/sdk.lock.json` stores SHA-256 digests of every header and library; `generate`, `inspect`, and `diff` verify all hashes before parsing and run completely offline without the original source directory.

## Supported Targets by Backend

| Backend | Supported Targets | Build Requirements |
| --- | --- | --- |
| `ctp_purego` | `linux/amd64`, `darwin/amd64`, `darwin/arm64`, `windows/amd64` | `CGO_ENABLED=0` (cross-compile ready) |
| `ctp_dyn` | `linux/amd64`, `darwin/amd64`, `darwin/arm64` | `CGO_ENABLED=1` + C++11 compiler |
| `ctp` | `linux/amd64`, `darwin/amd64`, `darwin/arm64` | `CGO_ENABLED=1` + C++11 compiler |

Windows targets are automatically skipped for `ctp` and `ctp_dyn`.

## Required Go Module Dependencies

- `standalone` mode writes managed `go.mod` and `go.sum` automatically.
- `embedded` mode requires the parent `go.mod` to declare:
  - Always (`thost`, `ctp`, `ctp_dyn`): `golang.org/x/text` (verified `v0.12.0`)
  - When `ctp_purego` is enabled: also `github.com/ebitengine/purego` (verified `v0.10.2`) and `golang.org/x/sys` (verified `v0.10.0`)

## Generated Project Layout

```text
<output>/
├── go.mod                                  # standalone mode only
├── go.sum                                  # standalone mode only
├── api/
│   ├── sdk.lock.json                       # locked asset manifest + SHA-256 + encodings
│   └── <family>/<version>/<target>/<variant>/
│       ├── include/                        # normalized UTF-8 headers
│       └── lib/                            # verbatim libraries (.so/.dll/.framework) + error.xml/dtd
├── thost/
│   ├── ctp_datatype.go                     # typedefs, enums, constants, String()/GBString()
│   ├── ctp_struct.go                       # all CTP request/response/return structs
│   ├── mdapi.go                            # MdApi & MdSpi interfaces
│   └── traderapi.go                        # TraderApi & TraderSpi interfaces
├── ctp_purego/
│   ├── sdk.go                              # session lifecycle, version check, flow path prep
│   ├── unix.go / windows.go                # OS dynamic loader & native memory allocator
│   ├── symbols_<os>_<arch>.go              # verified mangled symbol names & expected role version
│   ├── instruments.go                      # generic callStringList helper (when any role uses char**)
│   ├── mdapi.go / md_bindings.go           # CreateMdApi, MdOption, vtable calls, BaseMdSpi
│   └── traderapi.go / trader_bindings.go   # CreateTraderApi, TraderOption, vtable calls, BaseTraderSpi
├── ctp/                                    # compile-time linked cgo backend (Unix only)
│   ├── sdk_flags.go                        # #cgo CPPFLAGS/CXXFLAGS/LDFLAGS per target build tag
│   ├── mdapi.go / md_bridge.cc
│   └── traderapi.go / trader_bridge.cc
└── ctp_dyn/                                # runtime dlopen cgo backend (Unix only)
    ├── sdk_flags.go
    ├── mdapi.go / md_bridge.cc
    └── traderapi.go / trader_bridge.cc
```

Layout details:
- When platforms differ in vtable order or OS-specific signatures (e.g. 6.7.7 macOS `ReqUserLogin`), files split automatically into `*_layout1.go`, `*_layout2.go` with explicit `//go:build` tags.
- All generated files start with `// Code generated by goctp-gen. DO NOT EDIT.`. Regeneration publishes atomically, cleans obsolete generated files when `backends`/`interfaces` shrink, and refuses to overwrite unmanaged handwritten files.
