# Usage Patterns, Version Quirks, and Troubleshooting

## 1. Client Code Examples

### `ctp_purego` (Zero cgo, Cross-Platform)

Embed `ctp_purego.BaseMdSpi` or `ctp_purego.BaseTraderSpi` and override only the callbacks you need:

```go
type myMdSpi struct {
	ctp_purego.BaseMdSpi
	api thost.MdApi
}

func (s *myMdSpi) OnFrontConnected() {
	var req thost.CThostFtdcReqUserLoginField
	copy(req.BrokerID[:], "9999")
	copy(req.UserID[:], "user")
	copy(req.Password[:], "pass")
	s.api.ReqUserLogin(&req, 1)
}

func (s *myMdSpi) OnRspUserLogin(
	rsp *thost.CThostFtdcRspUserLoginField,
	info *thost.CThostFtdcRspInfoField,
	reqID int,
	isLast bool,
) {
	if info != nil && info.ErrorID != 0 {
		fmt.Println("login failed:", info.ErrorID, info.ErrorMsg.GBString())
		return
	}
	s.api.SubscribeMarketData("rb2510", "IF2506")
}

func run(libPath string) {
	md := ctp_purego.CreateMdApi(
		ctp_purego.MdDynamicLibPath(libPath),
		ctp_purego.MdFlowPath("./flow/md/"),
	)
	defer md.Release() // call from a business goroutine, never inside an On* callback

	md.RegisterSpi(&myMdSpi{api: md})
	md.RegisterFront("tcp://180.168.146.187:10211")
	md.Init()
	// Wait for shutdown signal before returning so defer md.Release() runs cleanly.
}
```

### `ctp` and `ctp_dyn` (cgo Backends)

Both support either implementing `thost.MdSpi`/`thost.TraderSpi` directly or setting callback fields on `BaseMdSpi`/`BaseTraderSpi` (`go2ctp` style):

```go
// Compile-time linked backend (no DynamicLibPath option):
td := ctp.CreateTraderApi(ctp.TraderFlowPath("./flow/td/"))
defer td.Release()
td.RegisterSpi(&ctp.BaseTraderSpi{
	OnFrontConnectedCallback: func() { /* ... */ },
	OnRspErrorCallback: func(info *thost.CThostFtdcRspInfoField, reqID int, isLast bool) {
		if info != nil {
			fmt.Println(info.ErrorMsg.GBString())
		}
	},
})

// Runtime dlopen backend:
dynTd := ctp_dyn.CreateTraderApi(
	ctp_dyn.TraderDynamicLibPath("/path/to/libthosttraderapi_se.so"),
	ctp_dyn.TraderFlowPath("./flow/td_dyn/"),
)
defer dynTd.Release()
```

## 2. Factory Options & Method Mapping Rules

- Published option names are preserved: `MdFlowPath`/`TraderFlowPath`, `MdUsingUDP`, `MdMultiCast`, `MdProductionMode`/`TraderProductionMode`.
- Additional supported C++ factory parameters (`bool`, `short`, `int`, `long long`, `float`, `double`, `const char*`, or scalar typedefs) generate `<Role><Name>(<GoType>)` automatically. Parameters without a C++ default are required at runtime (omitting them panics).
- `MdDynamicLibPath` / `TraderDynamicLibPath` are emitted only for `ctp_purego` and `ctp_dyn` and are required at runtime.
- `TraderSystemInfo` is kept as a legacy no-op option; modern SDKs report terminal info via `RegisterUserSystemInfo`.
- Fixed `char[N]` fields in `thost` have `.String()` (NUL-terminated UTF-8/ASCII) and `.GBString()` (NUL-terminated GB18030 → UTF-8). Use `copy(field[:], str)` to populate request fields.

## 3. SDK Family & Version-Specific Details

| SDK | Notable Generated API / Runtime Behavior |
| --- | --- |
| **Standard CTP 6.7.7** | Linux/Windows `TraderApi.ReqUserLogin(&req, reqID)` takes 2 args; macOS `ReqUserLogin(&req, reqID, len(info), info)` takes 4 args where `info` is `[]byte` (embedded NULs allowed, length `0..273` and `<= len(info)`). Put OS-specific login calls in `*_darwin.go` and `*_{linux,windows}.go`. |
| **Standard CTP 6.7.11 / 6.7.13** | Factory includes `bIsProductionMode = true` → `MdProductionMode(bool)` / `TraderProductionMode(bool)`. `profile: go2ctp` is only valid for 6.7.13; use `profile: sdk` for all other versions. |
| **CTP-SOPT (e.g. v3.7.5)** | Headers live in `namespace ctp_sopt`. Symbol mangling (Itanium & MSVC) and cgo `using namespace ctp_sopt;` are handled automatically. Use `profile: sdk`. |
| **CTP-Mini (e.g. V1.7.7)** | Raw official archives with `win32/`+`win64/` and split `mdapi/`+`traderapi/` folders are handled automatically. `Init` is variadic (`Init(bContinuous ...bool)` — calling `Init()` passes `false`). `TraderApi` includes `SubscribeFlowCtrlWarning(traderIDs ...string)` / `UnSubscribeFlowCtrlWarning`. MD and Trader validate their own binary versions independently at runtime (e.g. MD `1.7.5`, Trader `1.7.7`). Use `profile: sdk`. |

## 4. Safety & Troubleshooting Checklist

- **Callback pointer lifetime**: `*thost.CThostFtdc*Field` arguments are borrowed from native memory only until the callback returns. Always copy (`snap := *p`) before sending to another goroutine or storing in a slice/map.
- **Deadlock on `Release()`**: `Release()` joins SDK worker threads. Never call `Release()` inside an `On*` callback; signal a business goroutine to release instead.
- **Version mismatch panic at runtime**: `ctp_purego`, `ctp`, and `ctp_dyn` verify `GetApiVersion()` against the locked role version on startup. Ensure the loaded `.so`/`.dylib`/`.dll` matches the imported SDK version.
- **`go2ctp compatibility is defined for 6.7.13`**: Set `profile: sdk` in `goctp-gen.yaml`.
- **`unmanaged file ...`**: A handwritten file without `// Code generated by goctp-gen. DO NOT EDIT.` exists at a generated path; move or remove it rather than expecting `goctp-gen` to overwrite it.
- **`multiple SDKs for <target>`**: Two distinct distributions for the same OS/arch were scanned. Point `sdk.source` to one specific distribution or pass `--select <id>` from `sdk detect`.
- **Linux `ctp` binary deployment**: Official Linux CTP `.so` files have no SONAME, so the compile-time linked `ctp` backend records the absolute library path at link time. Use `ctp_dyn` or `ctp_purego` when deploying binaries to machines with different library paths.
