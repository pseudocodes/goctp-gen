# CTP 链接时绑定与运行时加载

`ctp` 和 `ctp_dyn` 共享头文件解析、`thost` 类型、Go 接口和 ABI 检查，分别生成自己的 cgo 入口、C ABI 函数和 C++ SPI 派生类。桥接符号包含 module 路径与后端名的散列，同一进程可以导入两个包。C++ 对象只持有整数 `runtime/cgo.Handle`，回调时据此找到 Go 实例。释放会先移除业务接收者，再注销原生 SPI、释放 API；动态后端随后关闭库句柄。

| 验证 | `ctp` | `ctp_dyn` |
|---|---|---|
| 构造 API | C++ 直接引用 SDK 的静态工厂和版本函数，按导入清单生成链接参数 | 构造时要求显式库路径，使用 `dlopen(RTLD_NOW \| RTLD_LOCAL)` 加载，`dlsym` 取得版本与工厂 |
| Linux ELF 依赖 | 行情和交易两个 `.so` 出现在 `DT_NEEDED` | `DT_NEEDED` 中无 CTP 库 |
| macOS Mach-O 依赖 | 包含两个 `@rpath/…framework/Versions/A/…` 安装名 | `LC_LOAD_DYLIB` 中无 CTP 库 |
| 移走测试 SDK | 测试可执行文件在进入 Go 代码前被系统加载器拒绝 | 可执行文件正常启动；传入不存在的路径时构造失败，macOS 上传入迁移后的实际路径重新加载成功 |

**部署。** 当前官方 Linux 6.7.11、6.7.13 发行库缺少 SONAME。通过库原名的完整路径链接后，本次实测 `DT_NEEDED` 含构建目录绝对路径；部署该 `ctp` 二进制需要提供对应路径，仅设置 `LD_LIBRARY_PATH` 无法重定向。macOS 用导入清单推导 framework 搜索目录与 rpath。需要在部署时自由指定库位置的程序使用 `ctp_dyn`。

**实机。** Go 1.27.4。Linux amd64 对 6.7.11 和 6.7.13 分别生成并构建两个后端，验证行情、交易官方 SDK 回环回调、释放、ELF 依赖和同一进程构造两个后端。macOS arm64 和 amd64（Rosetta）使用 6.7.13 的两个官方 framework，验证了两个后端的行情与交易回调。独立 SDK 测试替身另行检查 `ctp_dyn` 的虚方法转发、负返回码、两个实例、原生线程回调和重复释放。回环测试无需账户。

复现（相邻目录为本地 go2ctp 6.7.13 checkout）：

```sh
GOCTP_GEN_GO2CTP="$(cd ../go2ctp && pwd)" GOCTP_GEN_CGO_LOOPBACK=1 \
  go test -count=1 -v -run '^TestGeneratedCGO$' ./internal/flow
```

该集成测试使用临时生成模块，实际构建两个**可执行文件**，用 Go 标准库读取 ELF/Mach-O 导入表，并在临时模块内移动库目录检验启动行为。启用回环后还会复测 `ctp_dyn` 从移动后的路径加载。
