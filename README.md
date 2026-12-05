# goctp-gen

独立的纯 Go 命令行工具。从厂商 SDK 头文件生成父项目本地的 `thost` 和所选的行情、交易后端。生成器可用 `CGO_ENABLED=0` 构建；消费端编译 `ctp`、`ctp_dyn` 时需要 cgo 和目标平台的 C++ 编译器。

## 检查和对比 SDK

```sh
bin/goctp-gen inspect --config examples/goctp-gen-purego.yaml --target linux/amd64 --summary
bin/goctp-gen diff --old out/sdk-6.7.11/api/sdk.lock.json --new out/purego/api/sdk.lock.json --target linux/amd64 --summary
```

直接检查已导入的原生头文件与锁定资产。用 `--symbol` 聚焦一个结构体或方法，`--json` 输出机器可读报告。[两版 SDK 的导入命令、实际差异与编译器核验结果](docs/inspect-diff.md)

## 一条命令导入分散的三平台 SDK

`sdk.source` 可以是单个目录或目录列表。每个相对路径均从 YAML 所在目录解析。将 [三平台嵌入配置示例](examples/goctp-gen-multiplatform.yaml) 放到父项目根目录，填写父项目 module 和三个 SDK 目录，即可执行：

```sh
goctp-gen generate --import --config goctp-gen.yaml
```

CLI 会先识别所有目录，再一次性导入并生成。`ctp_purego` 覆盖所导入的 Linux、macOS 和 Windows 架构，`ctp`、`ctp_dyn` 自动跳过 Windows。显式传在命令末尾的 `DIR` 将覆盖整份来源列表。

## 构造参数如何生成 Go option

`CreateMdApi` 和 `CreateTraderApi` 按当前头文件中静态工厂的**参数顺序、类型与默认值**生成 option。三个后端采用同一份规则；`DynamicLibPath` 单独用于运行时加载的后端。例如 `bool bIsProductionMode = true` 生成 `MdProductionMode(bool)` 或 `TraderProductionMode(bool)`，未传 option 时向工厂传 `true`。6.7.7 的工厂缺少该参数，生成的原生调用使用旧实参数量；6.7.11 和 6.7.13 的标准发行包均带该参数。

已公开的 FlowPath、UsingUDP、MultiCast、ProductionMode 拼写保留。新增的受支持参数按角色前缀和参数名生成，例如行情工厂的 `int nDepth = 8` 生成 `MdDepth(int32)`。没有 C++ 默认值的参数要求调用方显式传 option（零值也可以显式传入）。支持 bool、short、int、float、double、只读 C 字符串以及受支持标量的简单 typedef。字符串支持区分空串与默认空指针，生成的包装保留底层字符串至 API 释放。未建模的指针语义、无法解释的默认表达式及命名冲突会在生成时报错。

`Req*` 的输入和 `On*` 回调参数使用方法签名。对于 6.7.7 的交易登录，生成器读取各目标的头文件并生成带 build tag 的接口与实现。Linux/Windows 调用 `td.ReqUserLogin(&req, id)`；macOS 调用 `td.ReqUserLogin(&req, id, len(info), info)`，其中 `info` 是原始 `[]byte`。缓冲区可以包含零字节，长度须在 0 到 SDK 缓冲区容量（6.7.7 为 273）内，且不能超过切片长度。跨平台业务代码可把这两种调用放进对应的 OS 文件。参见 [6.7.7 三平台配置](examples/goctp-gen-677.yaml)。旧 Go API 的 `TraderSystemInfo` 只作为兼容空操作保留。

## 生成 ctp 和 ctp_dyn

| 后端 | SDK 绑定方式 | 当前目标 |
|---|---|---|
| `ctp` | 构建时链接导入清单中的实际库文件，启动时由系统加载 | Linux amd64、macOS amd64/arm64 |
| `ctp_dyn` | 通过 cgo/C++ 桥，在构造函数中按调用方指定的路径加载 | Linux amd64、macOS amd64/arm64 |
| `ctp_purego` | 无 cgo，按调用方路径加载 | Linux amd64、macOS amd64/arm64、Windows amd64 |

```sh
CGO_ENABLED=0 go build -o bin/goctp-gen ./cmd/goctp-gen
bin/goctp-gen generate --import --config examples/goctp-gen-cgo.yaml
bin/goctp-gen generate --check --config examples/goctp-gen-cgo.yaml
(cd out/cgo && CGO_ENABLED=1 go build ./...)
```

[示例配置](examples/goctp-gen-cgo.yaml) 生成两个 Unix 后端，可单独选用，也可与 `ctp_purego` 同时生成。仅导入 Windows SDK 时配置的 cgo 后端会跳过，若没有可生成的组合则返回错误。三个包复用同一套 `thost.MdApi/TraderApi` 和 SPI 接口。cgo 包保持 go2ctp 的 option 风格，以及可嵌入、可设置回调字段的 `BaseMdSpi` / `BaseTraderSpi`。

```go
linked := ctp.CreateTraderApi(ctp.TraderFlowPath(flowPath))
defer linked.Release()

dynamic := ctp_dyn.CreateTraderApi(
    ctp_dyn.TraderDynamicLibPath(traderLibrary),
    ctp_dyn.TraderFlowPath(otherFlowPath),
)
defer dynamic.Release()
```

当前官方 Linux 库没有 SONAME，`ctp` 可执行文件会记录链接时库的绝对路径。需要在部署时指定其他路径可使用 `ctp_dyn`。[链接表、加载时机和回调验证](docs/cgo-validation.md)

## 生成无 cgo 行情和交易绑定

从仓库根目录执行。示例读取相邻 go2ctp 仓库中的 6.7.13 SDK；也可将配置的 `sdk.source` 换成解压后的厂商目录。

```sh
CGO_ENABLED=0 go build -o bin/goctp-gen ./cmd/goctp-gen
bin/goctp-gen generate --import --config examples/goctp-gen-purego.yaml
bin/goctp-gen generate --check --config examples/goctp-gen-purego.yaml
(cd out/purego && CGO_ENABLED=0 go build ./...)
```

**需要 Windows amd64 时**，给同一配置再导入一份相同版本的 Windows SDK（含所选接口头文件和 DLL）。示例默认的 `../go2ctp/ctp/lib` 只含 Linux 和 macOS。生成器按锁文件中的目标生成并验证导出符号，运行 `generate` 的主机可以是 macOS 或 Linux。

```sh
bin/goctp-gen generate --import --config examples/goctp-gen-purego.yaml /path/to/windows-amd64-sdk
(cd out/purego && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...)
```

[配置示例](examples/goctp-gen-purego.yaml) 生成独立 module `example.com/trading/goctp`。嵌入父项目时同样设置 `backends: [ctp_purego]`，配置 `project.mode: embedded` 和必填的 `project.parentModule`。例如父项目为 `example.com/trading`、包目录为 `internal/goctp`，两个包的 import 分别为 `example.com/trading/internal/goctp/ctp_purego` 和 `example.com/trading/internal/goctp/thost`。嵌入模式下父项目声明依赖 purego v0.10.2、x/sys v0.10.0 和 x/text v0.12.0；独立模式自动写入依赖及校验和。

```go
md := ctp_purego.CreateMdApi(ctp_purego.MdDynamicLibPath(mdLibrary))
defer md.Release()
md.RegisterSpi(mdSpi)
md.RegisterFront(mdFront)
md.Init()

td := ctp_purego.CreateTraderApi(ctp_purego.TraderDynamicLibPath(traderLibrary))
defer td.Release()
td.RegisterSpi(traderSpi)
td.RegisterFront(traderFront)
td.Init()
// 在业务 goroutine 中等待结束信号，再释放 API。
```

- `interfaces: [md, trader]` 为默认值，写 `[md]` 或 `[trader]` 可单独生成。切换配置时移除已过期的受管 Go 文件，保留手写文件。省略 backends 时继续提供原有数据文件生成。
- 每个目标从头文件取得虚表槽位、参数宽度和默认值，用实际动态库验证导出符号。运行时必须显式提供对应库路径。业务代码可嵌入 `BaseMdSpi` 或 `BaseTraderSpi`；回调中跨线程保存数据时先复制 SDK 结构体。避免在 SDK 回调线程中调用 Release。
- 6.7.13 可选 `profile: go2ctp` 或 `sdk`。6.7.11 使用 `profile: sdk` 和独立输出目录。一个生成根绑定一个 SDK 版本；对外签名冲突会报错，方法集合相同而槽位顺序不同的目标分别生成 build tag 文件。
- 首批已验证的形态为标准 CTP SDK 的无基类 API/SPI 声明及上述支持类型组成的静态工厂签名；不支持的类成员、重载、虚析构或导出符号缺失会在生成阶段报错。[跨版本和平台验收记录](docs/purego-validation.md)

## 用本地 SDK 跑通

需要 Go 1.20 或更高版本构建工具。运行编译好的 CLI 无需 Go、Python、Clang、cgo 或模型服务。示例假定 `goctp-gen` 和 `go2ctp` 是兄弟目录，从本项目根目录执行：

```sh
CGO_ENABLED=0 go build -o bin/goctp-gen ./cmd/goctp-gen
bin/goctp-gen sdk detect ../go2ctp/ctp/lib --json
bin/goctp-gen generate --import --config examples/goctp-gen.yaml
bin/goctp-gen generate --check --config examples/goctp-gen.yaml
bin/goctp-gen compare --baseline ../go2ctp/thost --generated out/internal/goctp/thost
```

比较成功时返回状态码 0。识别证据、实际库路径、头文件原始/规范化哈希和编码写在 `out/internal/goctp/api/sdk.lock.json`。完成导入后可以移走 SDK 原目录，离线重复生成。跨目标产生不同的公开声明时生成会报错。

### 配置和目录

```yaml
schema: 1
project:
  mode: embedded
  parentModule: example.com/trading
  packageDir: internal/goctp
output: ./internal/goctp
sdk:
  source: ./downloads/ctp-sdk
  encoding: auto
profile: go2ctp
```

嵌入模式必填 `parentModule`；生成包路径为 `example.com/trading/internal/goctp/thost`。工具只读取显式配置。相对 `output` 和 `sdk.source` 从 YAML 所在目录解析；命令行位置参数从当前工作目录解析。父项目需要 Go 依赖 `golang.org/x/text`（本阶段验证版本 v0.12.0）。独立产物可以用 `project: {mode: standalone, module: example.com/goctp}`，在输出根一起生成 `go.mod` 及初始 `go.sum`。

```text
internal/goctp/
  api/sdk.lock.json
  api/ctp/6.7.13/linux-amd64/se/{include,lib}/
  api/ctp/6.7.13/darwin-amd64+arm64/se/{include,lib}/
  thost/ctp_datatype.go
  thost/ctp_struct.go
```

- **识别。** 检查本地发行目录或含多个发行目录的父目录。当前识别标准 CTP 数据/接口头文件以及 ELF、Mach-O（含 universal）、PE32+ 的导出符号。按行情和交易工厂导出确定库角色，从构建串提取版本。发行目录名只提供旁证。缺少可读版本时可设置 `sdk.overrides.version`；与二进制证据冲突时返回错误。Windows PE 识别已有实现，本次完整验收使用 Linux/macOS SDK。
- **一键生成。** `goctp-gen generate --import` 读取当前目录的 `goctp-gen.yaml`，先导入 `sdk.source` 再生成。可用 `--config FILE` 选择配置，末尾的 `DIR` 覆盖源目录，多候选时可加 `--select ID`。单独运行 `generate` 可直接复用锁定资产，`generate --check` 只读检查生成物。
- **导入。** 保留库文件的实际名称及 framework 目录结构，区分 SE、SM 和其他后缀。优先使用未混装的发行目录。同一目标发现多个候选，可执行 `goctp-gen sdk import DIR --select ID --config FILE`。已锁定的同一资产可重复导入，哈希冲突时报告具体条目。框架中的头文件原样保存，解析使用单独的 UTF-8 副本。
- **转码。** `auto` 按文件检查 UTF-8 BOM/有效 UTF-8，然后尝试 GBK 和 GB18030。已知输入编码可指定 `utf-8`、`gbk` 或 `gb18030`；损坏的字节序列报告文件和位置。规范化 CRLF；不修改输入 SDK。转码仅用于头文件文本。
- **解析。** 当前支持这两份数据头中的 include guard、条件分支、pragma once、字符宏、整型枚举、char/short/int/double typedef、定长数组和顺序结构体。按声明顺序将厂商宏组归入具名类型。未知的活动声明、字段类型、布局 pragma 及无法解释的宏报错。当前用同目录头文件或 `include/` 下的头文件，尚未实现通用 C++ 前端。
- **兼容。** 默认 `profile: go2ctp` 复现 6.7.13 基线。选择 `profile: sdk` 会包含头文件中的全部 519 个结构体和全部字段；两个历史上的多字符银行业务代码保留可读字符串常量，标量 typedef 按原生 char 映射。**若后续要把结构体直接传给原生库，先核对布局差异**，尤其是兼容模式省略尾部字段的三个类型。详见 [6.7.13 对比结果](docs/6.7.13-validation.md)。

## 验证

```sh
CGO_ENABLED=0 go test ./...
GOCTP_GEN_GO2CTP="$(cd ../go2ctp && pwd)" CGO_ENABLED=0 go test -count=1 -v ./internal/flow
```

第二条包含数据文件对照及 purego 消费端测试。数据测试比较布局和方法行为，并验证 GBK 转码。purego 测试调用本地测试库；官方 SDK 回环测试通过环境变量单独启用。
