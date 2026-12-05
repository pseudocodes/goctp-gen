# 检查 SDK 与比较两个发行版

`inspect` 和 `diff` 读取锁文件及相邻的已导入资产，先校验 SHA-256，再按目标架构预处理 UTF-8 头文件。它们使用厂商的原生声明；父项目选择的 `go2ctp` 兼容 profile 和生成的 Go 文件不会改变结果。以下命令从 goctp-gen 根目录执行。

```sh
CGO_ENABLED=0 go build -o bin/goctp-gen ./cmd/goctp-gen
bin/goctp-gen sdk import --config examples/goctp-gen-6711.yaml
bin/goctp-gen sdk import --config examples/goctp-gen-purego.yaml

old=out/sdk-6.7.11/api/sdk.lock.json
new=out/purego/api/sdk.lock.json
bin/goctp-gen inspect --config examples/goctp-gen-purego.yaml --target linux/amd64 --summary
bin/goctp-gen inspect --lock "$new" --target linux/amd64 --symbol CThostFtdcReqUserLoginSMField
bin/goctp-gen diff --old "$old" --new "$new" --target linux/amd64 --summary
bin/goctp-gen diff --old "$old" --new "$new" --target linux/amd64 --symbol 'CThostFtdcTraderApi::SubscribePrivateTopic'
bin/goctp-gen diff --old "$old" --new "$new" --target linux/amd64 --json > changes.json
```

6.7.11 示例使用相邻 ctp-dyn 仓库中的 Linux 发行目录。SDK 在其他位置时，可在 `sdk import` 后加目录位置参数。任意命名的锁快照都从其所在目录定位资产；复制快照时应保持锁文件和资产的相对关系。

## 读报告

- `inspect` 展示目标、类型、宏/枚举、结构体的大小和对齐、每个字段的索引/偏移/大小、静态及虚方法的参数和默认值。来源行号指向该目标 `include/` 中的规范化头文件。虚表槽从对象 vptr 的地址点起算，首个虚方法是 0，静态工厂与版本函数没有槽位。
- `diff` 按产品族、具体 OS/架构、变体配对。universal 会拆为两个架构；新增、移除的平台单独报告。用 `--variant se` 指定变体。锁里若含同一配对键的多个版本，需提供单版本快照。版本与库的构建标记保存在目标的 old/new 元数据里。
- 同一类内以唯一方法名定位方法。归一化返回值和参数类型（含 typedef）有变化时记为 `method.signature`，默认值和虚槽变化分别为 `method.defaults`、`method.slot`。仅声明用的别名拼写变化记为 `method.declaration`。参数名、注释、空白和源码行号不产生变更。重命名按删除、增加各一项报告。
- `field.changed` 会指出 `type`、`index`、`offset`、`size`、`align` 中的实际变化。新增结构体的字段也计入 `field.added`。所有大小与偏移以字节为单位；`method.slot` 只统计新旧均存在的虚方法。
- 两个命令均支持 `--json`、`--summary`、`--target`、`--variant` 和 `--symbol`。符号可写结构体、`Record.field`、类、`Class::method` 或未限定成员名，未限定名可能选中多个类。成功得出差异返回 0；读取失败、摘要不符或无法可靠解析返回非零。`inspect` 在声明超出支持范围时输出可用结果及 diagnostics；`diff` 拒绝将不完整快照解释成声明删除。
- 运行时布局推导覆盖当前解析器支持的标量、具名枚举、定长数组和自然对齐的顺序结构体，虚表推导覆盖当前 SDK 使用的简单类层次。未建模的 pack、继承或重载会报诊断。

## 6.7.11 → 6.7.13 的真实结果

比较 Linux amd64、CTP SE 两套完整发行头文件。行情 API/SPI 仍为 15/13 个虚方法，交易 API 从 133 增至 140，交易 SPI 从 164 增至 178。共 437 条差异事件，同一声明可以产生不同类别的事件。

| 类别 | 结果 |
|---|---|
| 类型、常量 | 增加 6 个类型、18 个常量 |
| 结构体、字段 | 新增 17 个结构体、203 个字段（其中 197 个属于新增结构体，6 个加在已有结构体）；6 个已有结构体大小或对齐变化，4 个已有字段的位置变化 |
| 方法 | 新增 7 个交易 API 方法、14 个交易 SPI 回调；1 处签名变化、1 处默认参数变化 |
| 槽位 | 160 个已有交易 SPI 虚方法的槽号改变 |

三个代表性变化：

1. `CThostFtdcReqUserLoginSMField` 在偏移 261 插入 `SMSCode`，`BrokerName` 从 261 移到 278，`AppID` 从 359 移到 376。结构体整体从 436 字节变为 452 字节，尾部对齐也参与最终大小计算。
2. `CThostFtdcTraderApi::SubscribePrivateTopic` 从 `(THOST_TE_RESUME_TYPE)` 变为 `(THOST_TE_RESUME_TYPE, int nSeqNo = 1)`。它的槽号始终为 9，但调用方要多传一个原生参数。
3. `CThostFtdcTraderSpi::OnRtnPrivateSeqNo` 插入槽 4，原 `OnRspUserLogin` 从 4 移到 5，`OnRtnOrder` 从 75 移到 76。原槽 4 至 163 各后移一位。用旧虚表实例接收新版 SDK 回调时，会把事件分发给错误的方法。

### 独立验证

维护者可用下述可选测试复核结论。Clang 只用于测试，运行或构建 CLI 均无需安装它。测试在临时目录导入两个版本，并指定 `x86_64-unknown-linux-gnu`。

```sh
GOCTP_GEN_GO2CTP="$(cd ../go2ctp && pwd)" \
GOCTP_GEN_SDK_6711="$(cd ../ctp-dyn/api/ctp/v6.7.11/v6.7.11_20250617_api_traderapi_se_linux64 && pwd)" \
GOCTP_GEN_VERIFY_CLANGXX=clang++ CGO_ENABLED=0 \
go test -v -count=1 ./internal/inspect -run '^TestRealVersionDiff$'
```

| SDK | 编译器核验结构体 | 字段 | 方法签名及默认参数 | 虚表槽 |
|---|---:|---:|---:|---:|
| 6.7.11 | 502 | 5,463 | 329 | 325 |
| 6.7.13 | 519 | 5,666 | 350 | 346 |

逐字段的 `sizeof`、`alignof`、`offsetof` 通过原生静态断言；编译器 AST 独立核对结构体字段名、顺序、类型，以及方法参数、默认值、返回值；编译器的 vtable dump 核对四个类的每一个虚槽。这里验证的是这两版头文件在 Linux amd64 ABI 下的声明与布局。
