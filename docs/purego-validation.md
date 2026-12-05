# ctp_purego 生成与验证

生成器把目标预处理后的 C++ 类解析成有序的静态方法和虚方法。每个导入架构都独立解析，并对实际库的导出表验证工厂与版本函数。Linux 和 macOS 的 Itanium 符号与 Windows amd64 的 MSVC 符号分别处理；framework 的 Mach-O 符号正规化为 dlsym 名称。平台支持范围取自本次导入的 SDK，生成文件用 build tag 约束。

| SDK | 行情 API / SPI 虚方法 | 交易 API / SPI 虚方法 | 实测 |
|---|---:|---:|---|
| 6.7.13 | 15 / 13 | 140 / 178 | 独立 module 通过 Linux amd64、macOS arm64 和 macOS amd64（Rosetta）的官方行情和交易库回环测试。同一生成根追加 6.7.13 Windows amd64 SDK 后，核对了两份 DLL 的工厂和版本导出，行情和交易示例均以 CGO_ENABLED=0 编译为 Windows x64 PE 程序。Windows 实机运行待验。 |
| 6.7.11 | 15 / 13 | 133 / 164 | 独立 module 在 Linux amd64 使用该版本的官方两库通过回环测试；另导入 Windows amd64 发行包，核对 DLL 导出并完成 Windows 交叉编译。Windows 运行行为待实机验证。 |

采用 Go 1.27.4、purego v0.10.2、CGO_ENABLED=0。回环测试从调用方传入库路径，注册 SPI，调用 Init，通过 SDK 工作线程收到连接事件，最后释放实例。测试未连接真实柜台或发送交易。

6.7.11 的 SubscribePrivateTopic 只传恢复模式；6.7.13 原生声明增加默认序号 1，Go 对外保留可变序号参数。两版工厂在加载时校验各自的版本。SDK 未声明的 SPI 方法不占槽位。

在 6.7.13 测试中，独立父 module 与 go2ctp 基线逐项比较行情和交易 Go 接口签名与顺序。再用按官方头文件编译的测试库检查请求、负返回码、原生线程回调、两个实例的分发和重复释放。这个测试的 C++ 编译器只用于构建测试替身，生成器以及生成包的构建均为纯 Go。

复现命令（从 goctp-gen 仓库根目录执行）：

```sh
GOCTP_GEN_GO2CTP="$(cd ../go2ctp && pwd)" CGO_ENABLED=0 go test -count=1 -v ./internal/flow -run '^TestGeneratedPurego$'
GOCTP_GEN_SDK_6711=/path/to/6.7.11/linux-sdk CGO_ENABLED=0 go test -count=1 -v ./internal/flow -run '^TestPurego6711$'
```

本机已有对应官方库时，可给第一条命令额外设置 CTP_MD_LIBRARY、CTP_TRADER_LIBRARY（绝对路径），开启该生成包的本机 TCP 回环探测。运行 Linux/macOS SDK 绑定、生成 Windows PE 绑定，所需资产分别取自对应平台的发行包。

## 构造函数的选项演进

`TestFactoryParameterEvolution` 使用一个含必填 short、新增 int/double 及可空字符串的 C++ 行情工厂。测试通过三个后端分别创建 API，验证显式零值、负数默认值、option 覆盖、NULL 与空串的区别，并在构造返回后读回字符串。请求的参数始终由对应方法传入。

```sh
GOCTP_GEN_VERIFY_FACTORY=1 go test -v -count=1 ./internal/flow -run '^TestFactoryParameterEvolution$'
```

6.7.7 官方行情工厂使用三个实参，交易工厂使用一个实参。macOS 的官方 6.7.7 行情库已用三个后端分别创建、读取版本并释放；Linux/Windows 交易库的旧工厂通过生成时的导出名核验。

## 6.7.7 交易登录

```sh
bin/goctp-gen generate --import --config examples/goctp-gen-677.yaml
```

同一输出根按实际头文件拆分 `thost.TraderApi` 和绑定。Linux、Windows 的虚槽 14 接收请求指针和请求号。macOS 的同一槽还接收原生 int 长度和 char 指针。生成器核对 `TThostFtdcSystemInfoLenType` 和 `TThostFtdcClientSystemInfoType` 的 typedef，再按头文件定义的容量分配零填充字节数组，只复制本次调用声明的有效字节。三个后端使用相同的边界检查；此适配只放行这两种已识别的登录签名，其他跨目标不兼容的方法仍会报错。

```go
// macOS，info 为本次请求的二进制终端信息。
rc := td.ReqUserLogin(&req, requestID, len(info), info)

// Linux、Windows
rc := td.ReqUserLogin(&req, requestID)
```

`TestLogin677` 加载本机的官方交易库，只向离线本地前置调用，返回值不代表柜台登录成功。Unix 上还通过用真实头文件编译的独立 C++ 测试库核对实参数量、请求号、长度、二进制内容、零填充和非法长度处理。复现时将 `GOCTP_GEN_SDK_677` 指向三平台发行目录的共同上级，并执行 `go test -count=1 -v ./internal/flow -run '^TestLogin677$'`。

本轮使用同一套三平台生成物对官方 6.7.7 交易库实际调用了 `ReqUserLogin`：

| 目标 | 后端与运行环境 | 原生调用结果 |
|---|---|---|
| macOS arm64 / amd64 | `ctp`、`ctp_dyn`、`ctp_purego`；arm64 原生及 amd64 Rosetta | 四参数，SDK `v6.7.7_MacOS_20240716 15:00:00`，返回 `-1` |
| Linux amd64 | Ubuntu 22.04，三个后端 | 二参数，SDK `v6.7.7_20240607 15:51:36.7347`，返回 `-1` |
| Windows amd64 | 官方 DLL，在 Ubuntu 的 Wine 6.0.3 中执行 Go 1.20.3 编译的 `ctp_purego` Windows 程序 | 二参数，同一 20240607 构建戳，返回 `-1` |

上述返回值来自未连接柜台的本地测试。macOS 的独立 C++ 替身还分别验证了三个后端的参数内容，包括中间含 NUL 的有效载荷、零长输入、完整 273 字节及越界拒绝。Windows 原生系统和真实柜台认证未在本轮验证。
