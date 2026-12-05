# goctp-gen

`goctp-gen` 是一个纯 Go 编写的命令行代码生成与分析工具，直接读取厂商发布的 **CTP / CTP-SOPT / CTP-Mini** C++ SDK 头文件与原生动态库，生成对标 [github.com/pseudocodes/go2ctp](https://github.com/pseudocodes/go2ctp) 风格与接口规范的 Go 代码包（`thost` 数据/接口包及 `ctp`、`ctp_dyn`、`ctp_purego` 绑定后端）。

## 1. 创建目标与核心特性

本项目的直接目标是**自动化生成对标 [`github.com/pseudocodes/go2ctp`](https://github.com/pseudocodes/go2ctp) 的项目代码**——保持与 `go2ctp` 一致的包划分（`thost` / `ctp` / `ctp_dyn` / `ctp_purego`）、`thost.MdApi`/`thost.TraderApi`/`thost.MdSpi`/`thost.TraderSpi` 接口体系、`CreateMdApi`/`CreateTraderApi` + Option 构造风格以及 `BaseMdSpi`/`BaseTraderSpi` 回调使用习惯，让现有 `go2ctp` 用户可以低成本迁移或按需自定义本地 SDK 版本，而不再依赖手工维护或第三方封装仓库的发版节奏。

在 Go 中接入 CTP 期货接口通常面临以下痛点：

- **SDK 版本演进频繁**：不同版本（如 6.7.7、6.7.11、6.7.13）的结构体字段、虚表槽位、静态工厂参数乃至跨平台函数签名（如 6.7.7 macOS 的 `ReqUserLogin`）都可能发生变化，手工维护封装极易出错且更新滞后。
- **跨平台与编码差异**：厂商发行包通常按 Linux / macOS / Windows 分别提供，头文件混用 GBK/GB18030/UTF-8 编码，动态库形态包含 `.so`、`.framework` 和 `.dll`。
- **cgo 与部署约束各异**：部分场景希望零 cgo、跨平台编译并在运行时按路径加载动态库；部分场景希望继续使用 cgo 静态/动态链接。

`goctp-gen` 为解决这些问题而设计，核心原则如下：

1. **对标 `go2ctp` 生态与接口约定**：生成物在包名、公开接口、Option 命名与 SPI 使用方式上全面对标 [github.com/pseudocodes/go2ctp](https://github.com/pseudocodes/go2ctp)，并提供 `profile: go2ctp`（6.7.13 公开声明精确兼容）及 `compare` 子命令用于直接比对基线 `go2ctp/thost`。
2. **纯 Go 零外部依赖**：生成器本身可用 `CGO_ENABLED=0` 编译，不依赖 Clang/GCC、Python 或加载厂商动态库；通过 Go 标准库 `debug/elf`、`debug/macho`、`debug/pe` 直接解析原生二进制导出符号。
3. **显式配置、资产锁定与可复现生成**：导入 SDK 时自动完成头文件 UTF-8 转码并写入 `api/sdk.lock.json`（含 SHA-256 校验和）；导入完成后即可脱离原始 SDK 目录离线重复生成，并通过 `--check` 在 CI 中校验生成物是否过期。
4. **一套 `thost` 接口，三种绑定后端按需组合**：生成的 `ctp`、`ctp_dyn`、`ctp_purego` 均实现同一套 `thost.MdApi` / `thost.TraderApi` 和 `thost.MdSpi` / `thost.TraderSpi` 接口，业务代码与加载方式解耦。
5. **原生 ABI 检查与跨版本差异分析**：内置 `inspect`、`diff` 和 `compare` 子命令，可在升级 SDK 前直接检查结构体内存布局、字段偏移、虚表槽位及跨版本接口变化。

### 支持的绑定后端对比

| 后端包名 | 绑定与加载方式 | 消费端是否需要 cgo / C++ 编译器 | 支持目标平台 | 适用场景 |
| --- | --- | --- | --- | --- |
| `ctp_purego` | 基于 `purego`，运行时按调用方指定路径加载动态库 | 否（`CGO_ENABLED=0`，支持交叉编译） | `linux/amd64`、`darwin/amd64`、`darwin/arm64`、`windows/amd64` | 推荐默认方案；跨平台构建、Windows 支持、部署时动态指定库路径 |
| `ctp_dyn` | cgo + C++ 桥接，构造 API 时通过 `dlopen` 按指定路径加载 | 是（`CGO_ENABLED=1` + C++11 编译器） | `linux/amd64`、`darwin/amd64`、`darwin/arm64` | 希望使用 C++ 原生桥接，同时在运行时灵活指定动态库路径 |
| `ctp` | cgo + C++ 桥接，编译期直接链接 `api/` 中导入的动态库 | 是（`CGO_ENABLED=1` + C++11 编译器） | `linux/amd64`、`darwin/amd64`、`darwin/arm64` | 传统编译期链接方式（注：官方 Linux `.so` 无 SONAME，编译产物会记录链接时的绝对路径） |
| *省略 `backends`* | 仅生成 `thost` 数据类型与结构体 | 否 | 全部 | 只需要数据结构定义（`ctp_datatype.go`、`ctp_struct.go`） |

> 仅导入 Windows SDK 时，配置中的 `ctp` / `ctp_dyn` 会自动跳过 Windows 目标；若配置的所有后端与已导入平台均无交集，则生成报错。

### 支持的 SDK 家族

| 家族（`family`） | 说明 | 自动识别与处理 | 配置要点 |
| --- | --- | --- | --- |
| `ctp` | 标准上期技术 CTP 期货 SDK（如 6.7.7、6.7.11、6.7.13 及后续兼容版本） | 自动提取版本号、SE/SM 变体与平台架构 | 6.7.13 可选 `profile: go2ctp` 或 `sdk`；其他版本使用 `profile: sdk` |
| `ctp-sopt` | 上期技术股票期权 CTP-SOPT SDK（如 v3.7.5） | 自动识别 `ctp_sopt` 命名空间及其 Itanium/MSVC 修饰符号，cgo 桥接自动引入 `using namespace ctp_sopt;` | 使用 `profile: sdk` |
| `ctp-mini` | 上期技术 CTP-Mini SDK（如 V1.7.7） | 自动跳过原始包中的 32 位目录（如 `win32/`）、自动合并同父目录下的 `mdapi/` + `traderapi/` 拆分目录（导入时严格核验共享结构体 ABI 一致性）；自动识别大写 `V` 版本标记、按角色独立校验 MD/Trader 小版本、支持数组长度常量表达式、`Init(...bool)` 可选参数及 `TraderApi` 字符串列表方法 | 使用 `profile: sdk` |

---

## 2. 安装与快速开始

需要 Go 1.20 及以上版本。

### 2.1 编译 CLI

```sh
CGO_ENABLED=0 go build -o bin/goctp-gen ./cmd/goctp-gen
```

或安装到 `$GOPATH/bin`：

```sh
CGO_ENABLED=0 go install ./cmd/goctp-gen
```

### 2.2 三步快速跑通

**第一步：在项目根目录创建 `goctp-gen.yaml`**（以嵌入现有 Go 项目 + 无 cgo 的 `ctp_purego` 后端为例）：

```yaml
schema: 1
project:
  mode: embedded
  parentModule: example.com/trading
  packageDir: internal/goctp
output: ./internal/goctp
backends:
  - ctp_purego
interfaces:
  - md
  - trader
sdk:
  source:
    - ./vendor-sdk/6.7.13/linux-amd64
    - ./vendor-sdk/6.7.13/macos-universal
    - ./vendor-sdk/6.7.13/windows-amd64
  encoding: auto
profile: sdk
```

**第二步：一键导入 SDK 并生成代码**

```sh
goctp-gen generate --import --config goctp-gen.yaml
```

该命令会：
1. 自动扫描 `sdk.source` 中的头文件和动态库，识别平台、架构、版本和变体（SE/SM 等）。
2. 将头文件转为 UTF-8 复制到 `<output>/api/.../include/`，原样保留动态库与 macOS `.framework` 到 `lib/`，并写入 `api/sdk.lock.json`。
3. 校验所有资产哈希、导出符号与跨平台签名一致性，生成 `thost/` 及所选后端代码。

**第三步：校验并编译**

```sh
# 只读校验生成物是否最新（适合 CI）
goctp-gen generate --check --config goctp-gen.yaml

# 编译（purego 后端无需 cgo，可直接交叉编译）
CGO_ENABLED=0 go build ./...
```

---

## 3. 配置文件详解（`goctp-gen.yaml`）

`goctp-gen` 采用**显式配置**原则：绝不向上探测父目录的 `go.mod`，也不猜测未声明的项目身份；遇到未知字段会直接报错。

### 3.1 两种项目模式

- **`embedded`（嵌入模式，默认）**：直接生成到父项目的子目录中（如 `internal/goctp`），不生成独立的 `go.mod` / `go.sum`，由父项目统一管理依赖。
- **`standalone`（独立模块模式）**：生成一个可独立编译和引用的 Go module，自动在输出目录根下生成受管的 `go.mod` 与 `go.sum`。

<details>
<summary>示例：standalone（独立模块模式）配置</summary>

```yaml
schema: 1
project:
  mode: standalone
  module: example.com/trading/goctp
output: ./out/goctp
backends: [ctp, ctp_dyn, ctp_purego]
interfaces: [md, trader]
sdk:
  source: ./downloads/ctp-sdk-6.7.13
  encoding: auto
profile: sdk
```

</details>

### 3.2 全部配置字段说明

| 字段 | 类型 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- | --- |
| `schema` | `int` | 是 | 无 | 配置格式版本，当前必须为 `1`。 |
| `project.mode` | `string` | 否 | `embedded` | 生成模式：`embedded` 或 `standalone`。 |
| `project.parentModule` | `string` | `embedded` 必填 | 无 | 父项目的 Go module 路径（如 `example.com/trading`）。仅 `embedded` 模式允许设置。 |
| `project.packageDir` | `string` | 否 | `internal/goctp` | 生成包相对父项目 module 的子路径（不能以 `/` 开头）。仅 `embedded` 模式允许设置。最终 import 路径为 `<parentModule>/<packageDir>`。 |
| `project.module` | `string` | `standalone` 必填 | 无 | 独立模块的 Go module 路径（如 `example.com/goctp`）。仅 `standalone` 模式允许设置。 |
| `output` | `string` | 否 | `embedded` 为 `project.packageDir`；`standalone` 为 `goctp` | 生成产物输出根目录。**相对路径按 YAML 配置文件所在目录解析**。 |
| `backends` | `[]string` | 否 | 空（仅生成 `thost` 数据文件） | 要生成的后端列表，可选值：`ctp`、`ctp_dyn`、`ctp_purego`，不可重复。 |
| `interfaces` | `[]string` | 否 | `[md, trader]` | 要生成的接口角色，可选值：`md`（行情）、`trader`（交易），可只选其一。 |
| `sdk.source` | `string` 或 `[]string` | 导入时需提供（或由命令行 `DIR` 覆盖） | 空 | 厂商 SDK 来源目录。可填单个目录（含单个或多个子发行包），也可填多个分散的平台目录列表。**相对路径按 YAML 所在目录解析**。 |
| `sdk.encoding` | `string` | 否 | `auto` | 头文件输入编码：`auto`（逐文件检测 UTF-8 BOM/合法 UTF-8 → GBK → GB18030）、`utf-8`、`gbk`、`gb18030`。仅作用于导入后的 `include/` UTF-8 副本，不修改源目录。 |
| `sdk.overrides.version` | `string` | 否 | 空 | 当动态库二进制中无法提取版本号时手工指定版本（如 `"6.7.7"`）。若二进制中已含版本且与此处冲突，会直接报错。 |
| `profile` | `string` | 否 | `go2ctp` | 数据声明兼容策略：<br>• `sdk`：按厂商头文件原始声明完整生成所有结构体与字段（非 6.7.13 版本必须使用此项，新项目推荐）。<br>• `go2ctp`：仅适用于 **6.7.13**，精确对标 [`github.com/pseudocodes/go2ctp`](https://github.com/pseudocodes/go2ctp) 的 `thost` 公开声明（省略 3 个结构体、3 个尾部字段和 3 个常量，并对两个多字符银行业务码类型保留 `string` 映射）。 |

> **路径解析规则区别**：YAML 中的 `output` 和 `sdk.source` 均相对**配置文件所在目录**解析；命令行末尾传入的位置参数 `DIR` 相对**当前工作目录**解析，且会覆盖 YAML 中整份 `sdk.source`。

更多可直接参考的配置示例见 [examples/](examples/) 目录：
- [examples/goctp-gen-multiplatform.yaml](examples/goctp-gen-multiplatform.yaml)：三平台嵌入模式配置
- [examples/goctp-gen-purego.yaml](examples/goctp-gen-purego.yaml)：独立模式 + `ctp_purego`
- [examples/goctp-gen-cgo.yaml](examples/goctp-gen-cgo.yaml)：独立模式 + `ctp` & `ctp_dyn`
- [examples/goctp-gen.yaml](examples/goctp-gen.yaml)：仅生成 `thost` 数据类型与结构体
- [examples/goctp-gen-677.yaml](examples/goctp-gen-677.yaml) / [examples/goctp-gen-6711.yaml](examples/goctp-gen-6711.yaml)：多版本示例
- [examples/goctp-gen-sopt.yaml](examples/goctp-gen-sopt.yaml) / [examples/goctp-gen-mini.yaml](examples/goctp-gen-mini.yaml)：CTP-SOPT 与 CTP-Mini 衍生版示例

---

## 4. 命令行使用与参数说明

```text
goctp-gen — CTP SDK data and Go bindings
  goctp-gen sdk detect DIR [--json]
  goctp-gen sdk import [DIR] [--config goctp-gen.yaml] [--select ID]
  goctp-gen generate [--config goctp-gen.yaml] [--check | --import [--select ID] [DIR]]
  goctp-gen inspect [--config FILE | --lock FILE] [--target GOOS/GOARCH] [--variant NAME] [--symbol NAME] [--summary] [--json]
  goctp-gen diff --old FILE --new FILE [--target GOOS/GOARCH] [--variant NAME] [--symbol NAME] [--summary] [--json]
  goctp-gen compare --baseline DIR --generated DIR
```

### 4.1 `sdk detect` — 扫描与识别本地 SDK

扫描目录中的厂商 SDK 发行包，输出每个候选包的 ID、家族（`ctp`/`ctp-sopt`/`ctp-mini`）、版本、平台/架构和识别依据（头文件、二进制导出符号等）。扫描时仅保留 64 位原生动态库，自动跳过 32 位库（如 `win32/`）；若同一父目录下存在互补的单角色子目录（如官方 CTP-Mini 的 `mdapi/` 与 `traderapi/`），会自动合并为一个候选，并在导入阶段严格校验共享结构体 ABI 一致性。

```sh
goctp-gen sdk detect /path/to/ctp-sdks
goctp-gen sdk detect /path/to/ctp-sdks --json
```

| 参数 | 说明 |
| --- | --- |
| `DIR` | 必填，待扫描的 SDK 目录或其上级目录。 |
| `--json` | 以格式化 JSON 输出识别结果。 |

### 4.2 `sdk import` — 单独导入并锁定 SDK

将识别到的 SDK 复制到 `<output>/api/` 并更新 `api/sdk.lock.json`，不执行代码生成。支持对同一输出目录增量追加其他平台的同版本 SDK（例如先导入 Linux/macOS，再追加 Windows）。

```sh
goctp-gen sdk import --config goctp-gen.yaml
goctp-gen sdk import /path/to/windows-sdk --config goctp-gen.yaml
goctp-gen sdk import /path/to/multi-sdk --config goctp-gen.yaml --select <candidate-id>
```

| 参数 | 说明 |
| --- | --- |
| `DIR` | 可选，显式指定 SDK 来源目录，覆盖 YAML 中的 `sdk.source`。 |
| `--config FILE` | 配置文件路径，默认 `goctp-gen.yaml`。 |
| `--select ID` | 当同一目标平台扫描出多个候选 SDK（如同时存在 SE 与 SM）时，按 `sdk detect` 输出的 ID 指定唯一候选。 |

### 4.3 `generate` — 生成或校验 Go 代码

基于 `<output>/api/sdk.lock.json` 校验资产完整性后生成代码；加上 `--import` 可先导入再生成。

```sh
# 1. 首次使用：导入 SDK 并生成代码
goctp-gen generate --import --config goctp-gen.yaml

# 2. 追加其他平台 SDK（如 Windows）后重新生成
goctp-gen generate --import --config goctp-gen.yaml /path/to/windows-amd64-sdk

# 3. 离线重复生成（无需原 SDK 目录，直接使用 api/sdk.lock.json）
goctp-gen generate --config goctp-gen.yaml

# 4. 只读校验：检查当前生成文件与锁定 SDK 是否完全一致（不一致返回非 0 退出码）
goctp-gen generate --check --config goctp-gen.yaml
```

| 参数 | 说明 |
| --- | --- |
| `--config FILE` | 配置文件路径，默认 `goctp-gen.yaml`。 |
| `--import` | 生成前先执行 SDK 导入。与 `--check` 互斥。 |
| `--select ID` | 配合 `--import` 使用，在多候选冲突时选择指定候选 ID。 |
| `DIR` | 配合 `--import` 使用，覆盖 YAML 中的 `sdk.source`。 |
| `--check` | 只读模式，不写入任何文件；若生成物缺失或过期则返回错误。与 `--import` 互斥。 |

### 4.4 `inspect` — 检查原生头文件布局与虚表

直接解析锁定 SDK 的原生 C++ 头文件（**不受 `profile` 影响**），输出结构体大小/对齐/字段偏移、类型定义以及 API/SPI 类的虚表槽位顺序与方法签名。

```sh
# 查看汇总统计
goctp-gen inspect --config goctp-gen.yaml --target linux/amd64 --summary

# 按 lock 文件检查指定结构体或方法
goctp-gen inspect --lock out/goctp/api/sdk.lock.json --target linux/amd64 --symbol CThostFtdcReqUserLoginField
goctp-gen inspect --lock out/goctp/api/sdk.lock.json --target linux/amd64 --symbol CThostFtdcTraderApi::ReqUserLogin --json
```

| 参数 | 说明 |
| --- | --- |
| `--config FILE` | 通过配置文件定位 `<output>/api/sdk.lock.json`，默认 `goctp-gen.yaml`。与 `--lock` 互斥。 |
| `--lock FILE` | 直接指定 `sdk.lock.json` 路径。与 `--config` 互斥。 |
| `--target GOOS/GOARCH` | 过滤目标平台与架构，例如 `linux/amd64`、`darwin/arm64`、`windows/amd64`。 |
| `--variant NAME` | 过滤 SDK 变体，例如 `se`、`sm`。 |
| `--symbol NAME` | 聚焦单个符号：支持 `Record`、`Record.field`、`Class`、`Class::method`。 |
| `--summary` | 仅输出计数汇总。 |
| `--json` | 输出结构化 JSON 报告。 |

### 4.5 `diff` — 跨版本原生 ABI 差异分析

对比两份 `sdk.lock.json` 对应的原生头文件声明，列出新增/删除/变更的类型、结构体字段与偏移、方法签名、默认参数以及虚表槽位变化。

```sh
goctp-gen diff \
  --old out/sdk-6.7.11/api/sdk.lock.json \
  --new out/sdk-6.7.13/api/sdk.lock.json \
  --target linux/amd64 \
  --summary
```

| 参数 | 说明 |
| --- | --- |
| `--old FILE` | 必填，旧版本 SDK 的 `sdk.lock.json`。 |
| `--new FILE` | 必填，新版本 SDK 的 `sdk.lock.json`。 |
| `--target` / `--variant` / `--symbol` / `--summary` / `--json` | 与 `inspect` 含义相同。 |

### 4.6 `compare` — 比对生成的 `thost` 包与基线目录

基于 `go/ast` 逐文件比对两个 `thost` 目录的公开声明差异；存在差异时返回非 0 退出码。

```sh
goctp-gen compare --baseline ../go2ctp/thost --generated out/internal/goctp/thost
```

| 参数 | 说明 |
| --- | --- |
| `--baseline DIR` | 必填，基线 `thost` 目录。 |
| `--generated DIR` | 必填，生成的 `thost` 目录。 |

---

## 5. 生成项目的目录结构（Layout）

### 5.1 完整目录树示例

以同时启用 `backends: [ctp, ctp_dyn, ctp_purego]`、`interfaces: [md, trader]` 且导入了 Linux / macOS / Windows 三平台 6.7.13 SDK 为例：

```text
<output>/                                   # 如 internal/goctp（embedded）或 out/goctp（standalone）
├── go.mod                                  # 仅 standalone 模式生成
├── go.sum                                  # 仅 standalone 模式生成
├── api/                                    # 导入并锁定的厂商 SDK 资产
│   ├── sdk.lock.json                       # 资产清单、目标架构、SHA-256 与编码记录
│   └── ctp/6.7.13/
│       ├── linux-amd64/se/
│       │   ├── include/                    # 转码后的 UTF-8 头文件副本
│       │   │   ├── ThostFtdcUserApiDataType.h
│       │   │   ├── ThostFtdcUserApiStruct.h
│       │   │   ├── ThostFtdcMdApi.h
│       │   │   └── ThostFtdcTraderApi.h
│       │   └── lib/                        # 原样保留的厂商动态库及 error.xml/dtd
│       │       ├── libthostmduserapi_se.so
│       │       └── libthosttraderapi_se.so
│       ├── darwin-amd64+arm64/se/
│       │   ├── include/
│       │   └── lib/                        # 原样保留 macOS .framework 结构与内部相对软链接
│       │       ├── thostmduserapi_se.framework/
│       │       └── thosttraderapi_se.framework/
│       └── windows-amd64/se/
│           ├── include/
│           └── lib/
│               ├── thostmduserapi_se.dll
│               └── thosttraderapi_se.dll
├── thost/                                  # 公共数据包与 API/SPI 接口（三后端共用）
│   ├── ctp_datatype.go                     # 基础类型、枚举、常量及 String()/GBString() 方法
│   ├── ctp_struct.go                       # 全部 CTP 请求/响应/回报结构体
│   ├── mdapi.go                            # MdApi 与 MdSpi 接口（配置了 backends 且含 md 时生成）
│   └── traderapi.go                        # TraderApi 与 TraderSpi 接口（配置了 backends 且含 trader 时生成）
├── ctp_purego/                             # 无 cgo 动态加载后端
│   ├── sdk.go                              # 会话管理、版本校验、流路径准备与生命周期封装
│   ├── unix.go                             # Linux/macOS 动态库加载与可执行内存分配
│   ├── windows.go                          # Windows DLL 加载与内存分配（导入 Windows SDK 时生成）
│   ├── symbols_linux_amd64.go              # 各目标验证过的 C++ 导出符号常量（按 build tag 隔离）
│   ├── symbols_darwin_amd64.go
│   ├── symbols_darwin_arm64.go
│   ├── symbols_windows_amd64.go
│   ├── instruments.go                      # 行情合约列表指针转换辅助（含 md 时生成）
│   ├── mdapi.go                            # CreateMdApi、MdOption 及生命周期方法
│   ├── md_bindings.go                      # 虚表绑定、方法封装、SPI 回调分发与 BaseMdSpi
│   ├── traderapi.go                        # CreateTraderApi、TraderOption 及生命周期方法
│   └── trader_bindings.go                  # 交易虚表绑定、方法封装、SPI 回调分发与 BaseTraderSpi
├── ctp/                                    # cgo 编译期链接后端（仅 Linux/macOS）
│   ├── sdk_flags.go                        # #cgo CPPFLAGS/CXXFLAGS/LDFLAGS 指令（按目标 build tag 拆分）
│   ├── mdapi.go                            # Go 包装、CreateMdApi、MdOption 与 BaseMdSpi
│   ├── md_bridge.cc                        # C++ 桥接层源码
│   ├── traderapi.go
│   └── trader_bridge.cc
└── ctp_dyn/                                # cgo 运行时 dlopen 后端（仅 Linux/macOS）
    ├── sdk_flags.go
    ├── mdapi.go
    ├── md_bridge.cc
    ├── traderapi.go
    └── trader_bridge.cc
```

### 5.2 关于多平台变体与文件安全机制

- **按布局自动拆分 `*_layoutN.go`**：当不同平台的方法签名或虚表槽位顺序不同时（例如 Linux 与 Windows 槽位顺序不同，或 6.7.7 macOS 的 `ReqUserLogin` 参数不同），生成器会自动按 build tag 拆分为 `*_layout1.go`、`*_layout2.go`（或 `.cc`），无需人工干预。
- **生成文件归属保护与原子替换**：
  - 所有受管文件顶部均带有 `// Code generated by goctp-gen. DO NOT EDIT.` 标记。
  - 重新生成时采用原子暂存替换；若调整了 `backends` 或 `interfaces`（如从 `[md, trader]` 改为 `[md]`），会自动清理过期的受管文件。
  - 若受管目录中存在你**手写的无标记文件**，生成器会拒绝覆盖并保留它们。

---

## 6. 生成代码的使用方法

### 6.1 依赖与构建要求

**Go 模块依赖**

- **`standalone` 模式**：`go.mod` 与 `go.sum` 已自动生成，可直接在输出目录下执行 `go build ./...`。
- **`embedded` 模式**：父项目的 `go.mod` 需声明以下依赖：
  - 仅用 `thost` 或 `ctp` / `ctp_dyn`：`golang.org/x/text`（验证版本 `v0.12.0`）
  - 启用 `ctp_purego`：额外需要 `github.com/ebitengine/purego`（验证版本 `v0.10.2`）和 `golang.org/x/sys`（验证版本 `v0.10.0`）

**编译命令**

```sh
# 仅使用 ctp_purego（无需 cgo，可直接交叉编译 Windows/Linux/macOS）
CGO_ENABLED=0 go build ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...

# 使用 ctp 或 ctp_dyn（需要 cgo 与目标平台的 C++11 编译器）
CGO_ENABLED=1 go build ./...
```

> **提示**：`ctp` 与 `ctp_dyn` 的 C/C++ 桥接符号均包含模块路径与后端名散列前缀，**同一 Go 进程内可以同时 import 并使用 `ctp`、`ctp_dyn` 和 `ctp_purego`** 而不会发生符号冲突。

### 6.2 导入路径

假设配置中：
- `embedded` 模式：`parentModule: example.com/trading`，`packageDir: internal/goctp`
  - `example.com/trading/internal/goctp/thost`
  - `example.com/trading/internal/goctp/ctp_purego`（或 `/ctp`、`/ctp_dyn`）
- `standalone` 模式：`module: example.com/trading/goctp`
  - `example.com/trading/goctp/thost`
  - `example.com/trading/goctp/ctp_purego`（或 `/ctp`、`/ctp_dyn`）

### 6.3 构造 Option 生成规则

`CreateMdApi(options ...MdOption)` 与 `CreateTraderApi(options ...TraderOption)` 的选项直接由当前 SDK 头文件中静态工厂方法的**参数顺序、类型与默认值**推导，三个后端保持一致：

| 选项 | 适用后端 | 对应 C++ 工厂参数 / 用途 |
| --- | --- | --- |
| `MdDynamicLibPath(path)` / `TraderDynamicLibPath(path)` | `ctp_purego`、`ctp_dyn` | 运行时加载的动态库绝对或相对路径（**必填**，缺失会 panic）。 |
| `MdFlowPath(path)` / `TraderFlowPath(path)` | 全部 | `pszFlowPath`（流文件路径/目录前缀，工具会自动创建父目录）。 |
| `MdUsingUDP(bool)` | 全部（行情） | `bIsUsingUdp` |
| `MdMultiCast(bool)` | 全部（行情） | `bIsMulticast` |
| `MdProductionMode(bool)` / `TraderProductionMode(bool)` | 全部（如 6.7.11/6.7.13） | `bIsProductionMode`（未传入时保留头文件默认值 `true`；6.7.7 无此参数故不生成）。 |
| 其他新增工厂参数 | 全部 | 按角色前缀 + 参数名自动生成（如行情工厂新增 `int nDepth = 8` 生成 `MdDepth(int32)`）。无 C++ 默认值的参数必须显式传入，否则运行时 panic。 |
| `TraderSystemInfo(_ []byte, _ int)` | 全部（交易） | 历史兼容空操作选项；现代 SDK 请通过 `RegisterUserSystemInfo` 上报终端信息。 |

### 6.4 使用示例：`ctp_purego`（推荐，零 cgo）

在 `ctp_purego` 中，通过**嵌入 `ctp_purego.BaseMdSpi` / `ctp_purego.BaseTraderSpi` 并覆写所需回调方法**来实现 SPI：

```go
package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"example.com/trading/internal/goctp/ctp_purego"
	"example.com/trading/internal/goctp/thost"
)

type myMdSpi struct {
	ctp_purego.BaseMdSpi
	api thost.MdApi
}

func (s *myMdSpi) OnFrontConnected() {
	fmt.Println("行情前置已连接，发送登录请求")
	var req thost.CThostFtdcReqUserLoginField
	copy(req.BrokerID[:], "9999")
	copy(req.UserID[:], "your_user")
	copy(req.Password[:], "your_pass")
	s.api.ReqUserLogin(&req, 1)
}

func (s *myMdSpi) OnRspUserLogin(
	pRspUserLogin *thost.CThostFtdcRspUserLoginField,
	pRspInfo *thost.CThostFtdcRspInfoField,
	nRequestID int,
	bIsLast bool,
) {
	if pRspInfo != nil && pRspInfo.ErrorID != 0 {
		// CTP 错误信息为 GBK/GB18030 编码，使用 GBString() 转为 UTF-8
		fmt.Printf("登录失败: [%d] %s\n", pRspInfo.ErrorID, pRspInfo.ErrorMsg.GBString())
		return
	}
	fmt.Println("登录成功，交易日:", pRspUserLogin.TradingDay.String())
	s.api.SubscribeMarketData("rb2510", "IF2506")
}

func (s *myMdSpi) OnRtnDepthMarketData(pDepthMarketData *thost.CThostFtdcDepthMarketDataField) {
	if pDepthMarketData == nil {
		return
	}
	// 注意：回调指针仅在当前回调期间有效；若要发往其他 goroutine，请先值拷贝：
	// snap := *pDepthMarketData
	fmt.Printf("%s 最新价: %.2f\n", pDepthMarketData.InstrumentID.String(), pDepthMarketData.LastPrice)
}

func main() {
	md := ctp_purego.CreateMdApi(
		ctp_purego.MdDynamicLibPath("./internal/goctp/api/ctp/6.7.13/linux-amd64/se/lib/libthostmduserapi_se.so"),
		ctp_purego.MdFlowPath("./flow/md/"),
	)
	// 请在业务 goroutine 中调用 Release()，避免在 SDK 回调线程内调用
	defer md.Release()

	fmt.Println("SDK Version:", md.GetApiVersion())

	spi := &myMdSpi{api: md}
	md.RegisterSpi(spi)
	md.RegisterFront("tcp://180.168.146.187:10211")
	md.Init()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
}
```

### 6.5 使用示例：`ctp` 与 `ctp_dyn`（cgo 后端）

`ctp` 和 `ctp_dyn` 除支持直接实现 `thost.MdSpi` / `thost.TraderSpi` 接口外，其 `BaseMdSpi` / `BaseTraderSpi` 还提供了 `On*Callback` 回调字段（兼容 `go2ctp` 风格）：

```go
package main

import (
	"fmt"

	"example.com/trading/internal/goctp/ctp"
	"example.com/trading/internal/goctp/ctp_dyn"
	"example.com/trading/internal/goctp/thost"
)

func example() {
	// 1. ctp：编译期已链接导入的动态库，无需传 DynamicLibPath
	linked := ctp.CreateTraderApi(
		ctp.TraderFlowPath("./flow/td_linked/"),
	)
	defer linked.Release()

	linked.RegisterSpi(&ctp.BaseTraderSpi{
		OnFrontConnectedCallback: func() {
			fmt.Println("ctp trader connected")
		},
		OnRspErrorCallback: func(pRspInfo *thost.CThostFtdcRspInfoField, nRequestID int, bIsLast bool) {
			if pRspInfo != nil {
				fmt.Println("error:", pRspInfo.ErrorMsg.GBString())
			}
		},
	})

	// 2. ctp_dyn：运行时通过 dlopen 按指定路径加载动态库
	dynamic := ctp_dyn.CreateTraderApi(
		ctp_dyn.TraderDynamicLibPath("/path/to/libthosttraderapi_se.so"),
		ctp_dyn.TraderFlowPath("./flow/td_dyn/"),
	)
	defer dynamic.Release()

	fmt.Println("linked:", linked.GetApiVersion(), "dynamic:", dynamic.GetApiVersion())
}
```

### 6.6 关键使用注意事项

1. **字符串与中文编码辅助方法**
   - `thost` 中的定长 `char[N]` 类型均生成了 `.String()`（按 `\x00` 截断转 UTF-8）和 `.GBString()`（按 `\x00` 截断并由 GB18030 解码为 UTF-8，适合 `ErrorMsg`、`InstrumentName` 等中文字段）。
   - 填充请求结构体字段时使用 `copy(req.UserID[:], "123456")`。
2. **回调内存生命周期与并发安全**
   - `On*` 回调参数中的 `*thost.CThostFtdc*Field` 指针由原生 SDK 借出，**仅在当前回调返回前有效**。如需异步处理或跨 goroutine 缓存，必须先值拷贝（`v := *ptr`）。
3. **安全释放**
   - `Release()` 会卸载回调并等待 SDK 内部工作线程退出，**切勿在 `On*` 回调线程内直接调用 `Release()`**，应在主/业务 goroutine 收到退出信号后调用。
4. **运行时版本校验**
   - `ctp_purego`、`ctp` 和 `ctp_dyn` 在 `Create*Api` 时都会调用动态库导出的 `GetApiVersion()`（兼容大小写 `v`/`V` 前缀），并按角色（`md` / `trader`）与锁定库各自的期望版本比对（例如 CTP-Mini 1.7.7 中 MD 校验 `1.7.5`、Trader 校验 `1.7.7`），不一致会直接报错/panic，防止加载错版本库导致 ABI 崩溃。
5. **6.7.7 跨平台 `ReqUserLogin` 差异**
   - CTP 6.7.7 的 Linux/Windows 头文件声明为 2 参数 `ReqUserLogin(&req, reqID)`，而 macOS 头文件声明为 4 参数 `ReqUserLogin(&req, reqID, len(info), info)`（`info` 为原始 `[]byte`，允许包含 `\x00`，长度须在 `0..273` 且不超过 `len(info)`）。
   - 生成器会按 OS build tag 分别生成对应接口与实现；跨平台业务代码只需将这两类登录调用放在 `*_darwin.go` 与 `*_{linux,windows}.go` 中。
6. **CTP-Mini 特有方法签名**
   - `Init(bContinuous ...bool)` 支持无参调用 `api.Init()`（自动传入头文件默认值 `false`）或显式传参 `api.Init(true)`。
   - `TraderApi` 的流控警告订阅方法生成为 `SubscribeFlowCtrlWarning(traderIDs ...string) int` 与 `UnSubscribeFlowCtrlWarning(traderIDs ...string) int`。

---

## 7. 开发测试与延伸文档

### 运行离线单元测试

```sh
CGO_ENABLED=0 go build -o bin/goctp-gen ./cmd/goctp-gen
CGO_ENABLED=0 go test ./...
```

### 可选真实 SDK / 编译器核验测试

以下测试依赖本机厂商 SDK 或 C++ 编译器，未设置对应环境变量时自动跳过：

| 环境变量 | 用途 |
| --- | --- |
| `GOCTP_GEN_GO2CTP` | 指向本地 `go2ctp` 6.7.13 仓库路径，运行对照与消费端集成测试 |
| `GOCTP_GEN_SDK_6711` | 指向 6.7.11 Linux SDK 目录，运行 `TestPurego6711` 与 `TestRealVersionDiff` |
| `GOCTP_GEN_SDK_677` | 指向 6.7.7 三平台 SDK 上级目录，运行 `TestLogin677` |
| `GOCTP_GEN_SDK_SOPT` | 指向本地 CTP-SOPT SDK 目录，运行 `TestDerivativeSOPT` |
| `GOCTP_GEN_SDK_MINI` | 指向本地 CTP-Mini SDK 目录，运行 `TestDerivativeMini` |
| `GOCTP_GEN_VERIFY_CLANGXX` | 指定 `clang++`，启用 `internal/inspect` 的独立 Clang AST/vtable 核验 |
| `GOCTP_GEN_CGO_LOOPBACK=1` | 在 `TestGeneratedCGO` 中启用官方库回环测试 |
| `GOCTP_GEN_VERIFY_FACTORY=1` | 启用工厂参数演进 C++ 测试替身核验 |
| `CTP_MD_LIBRARY` / `CTP_TRADER_LIBRARY` | 配合 `TestGeneratedPurego` 启用本机官方库回环探测 |

### AI Agent Skill

本仓库在 [.agents/skills/goctp-gen/](.agents/skills/goctp-gen/SKILL.md) 提供了面向使用者的 Agent Skill，涵盖 SDK 识别导入、`goctp-gen.yaml` 编写、三后端生成校验、客户端代码编写规范以及 `inspect`/`diff` 升级审计，支持 Antigravity 及其他遵循 `.agents/skills/` 约定的编码 Agent 自动发现。

### 验证记录文档

- [docs/6.7.13-validation.md](docs/6.7.13-validation.md)：6.7.13 数据包与 `go2ctp` 基线对比及布局差异说明
- [docs/purego-validation.md](docs/purego-validation.md)：`ctp_purego` 跨版本与多平台验收记录
- [docs/cgo-validation.md](docs/cgo-validation.md)：`ctp` / `ctp_dyn` 链接表、加载时机与回调验证
- [docs/inspect-diff.md](docs/inspect-diff.md)：`inspect` / `diff` 实际输出与 Clang 独立核验结果
