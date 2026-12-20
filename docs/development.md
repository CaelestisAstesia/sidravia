# 开发指南

本文面向修改代码、验证和构建发行包的开发者。日常 GUI 使用见[使用指南](guide.md)，CTL 操作见[命令行高级使用](advance.md)。

后台、CTL 和系统维护工具使用 Go，GUI 使用 Flutter。当前优先 Linux 原生日常使用、共享 GUI 与 Linux 分发，同时保留 Windows GUI 和安装器。先阅读[设计哲学](development/design.md)，了解[架构中的状态归属](architecture.md)，再按改动范围选择验证。

## 工具与验证入口

当前仓库固定 Go **1.26.11**、Flutter **3.47.0**，CI 使用 Python **3.14.4**。工具版本与完整参数见 [developer 工具说明](../tools/developer/README.md)和[验证工作流](../.github/workflows/verify.yml)。不需要为每次修改创建新编译环境或清理缓存。

将固定 Go 放入 PATH。从仓库根目录使用统一入口，GUI 命令中的路径替换为本机 Flutter 可执行文件：

```bash
python3 tools/developer/dev.py check
python3 tools/developer/dev.py check --scope go --go-package ./internal/update/...
python3 tools/developer/dev.py check --scope gui --flutter /absolute/path/to/flutter
python3 tools/developer/dev.py check --scope go --go-checks cross
```

默认 `check` 执行 Go 原生检查与 Python 测试，GUI 和交叉编译按需选择。完整参数与 JSON 回执见[工具说明](../tools/developer/README.md#combined-local-checks-and-formatted-results)。

根据改动选择检查范围；局部 Go 修改也可以直接运行对应包的 `go test -count=1`。目标平台的运行行为需要原生验证。真实认证、安装卸载和系统集成验证需要对应环境与明确操作范围。

## Windows GUI

Windows GUI 需要原生 Windows 工具链。可从 Windows 或具备 PowerShell 互操作的 WSL 运行：

```bash
python3 tools/developer/dev.py windows --check-gui
```

该入口复用受管理的 Windows 工作区与缓存，执行 Flutter 分析、测试和 Release 编译。Flutter、Go 和工作区位置可显式指定，参数见工具说明。同步源码前需处理未跟踪文件；工具不会自动把文件暂存到 Git。

需要热重载时，在 Windows 的 `gui` 目录运行 `flutter run -d windows`；它会使用实际后台与用户数据。只做视觉开发可使用隔离的预览入口，见 [GUI 开发说明](../gui/README.md)。

## Linux GUI

在配置好固定 SDK 的 Linux 开发环境中运行：

```bash
python3 tools/developer/dev.py linux --check-gui --flutter /absolute/path/to/flutter
```

该入口执行原生窗口策略、Flutter 分析与测试以及 Release 编译，不安装或启动产品。Linux GUI 便携包和 RPM 构建、隔离集成验收的参数见 [developer 工具说明](../tools/developer/README.md)。初始运行环境与依赖见 [Linux 便携包](linux-portable.md)和 [RPM 说明](linux-rpm.md)。

## 构建发行包

发行包构建要求干净的源码提交与尚不存在的输出目录。产品版本来自仓库根目录的 [VERSION](../VERSION)。更改版本只需修改此文件。以下命令在仓库根目录执行，请将 Windows 工具路径换成本机路径。

```bash
python3 tools/developer/dev.py windows --package --windows-python 'C:\Python314\python.exe'
```

该入口从当前检出编译 Windows GUI 和 Core，构建并检查便携包。MSI 在 Fedora 构建环境中用固定 Wixl 从目标架构的 Windows 构建输入制包，由 Package 工作流连接两步。以下命令从 Linux x86_64 干净检出构建核心便携包。

```bash
mkdir -p dist
python3 tools/developer/dev.py package --output dist/linux-amd64
```

需要同时构建 Linux 图形界面和核心便携包时，使用以下命令。两包共享核心程序，分别生成和验证 XZ 归档。

```bash
python3 tools/developer/dev.py linux --package --with-core --output dist/linux-pair
```

核心包入口 `dev.py package` 支持 `--target linux-arm64` 和 `--target windows-arm64`，应分别使用尚不存在的输出目录。核心包可交叉编译。GUI 构建需匹配架构的 Flutter 和原生插件。分发矩阵包括 Windows 双架构 ZIP／MSI、Linux 双架构便携包、Fedora RPM 和 Debian DEB；逐架构实跑结果以对应候选回执为准。

输出目录的父目录需存在。以上入口不会安装程序、启动 GUI、真实认证、签名或发布。包内容、哈希与 help smoke 检查也不能代替实际安装和网络验证。

手动触发 [Package 工作流](../.github/workflows/package.yml)时，选择要构建的分支，工作流从该提交读取版本。Windows 的 x86_64（制品标识为 `amd64`）和 ARM64 都生成用户安装版 `-setup.msi`、系统安装版 `-system-setup.msi` 及便携归档。核对制品时同时检查架构、安装范围和构建身份。Core、GUI 和各平台制品共用同一个分发构建入口。

## 代码入口

命名、领域术语和模块边界统一遵循[命名与模块约定](code-conventions.md)。

| 路径 | 职责 |
| --- | --- |
| `cmd/sidraviactl`、`internal/cli` | 命令行入口与呈现 |
| `cmd/sidraviad`、`internal/daemon` | 后台组合、配置、会话、网络与协议 |
| `internal/connection/configstore`、`internal/document/securefile` | 连接配置、凭据引用与受保护文件写入 |
| `internal/installation/layout`、`internal/cli/paths.go` | 安装布局、数据路径和只读位置查询 |
| `internal/background/winservice`、`internal/installation/msi` | Windows 服务授权、通信及安装身份 |
| `internal/ipc` | 本机通信契约、客户端与服务端 |
| `internal/background/daemonctl` | 后台探测、启动与连接 |
| `cmd/sidraviamanager`、`internal/background/management` | 当前用户命令入口、登录自启与后台管理方式 |
| `internal/installation/userservice` | Linux systemd 用户服务登记和切换租约 |
| `cmd/sidraviaupdater`、`internal/update` | 更新候选选择、下载、校验与受限生命周期协作 |
| `gui/lib` | Flutter 应用、通信与界面 |
| `packaging`、`tools/build`、`tools/developer` | 安装模板、包生产和独立验证工具 |

CLI 中，`cli.go` 负责命令装配与分派，`help.go` 保存帮助规格。分组用例在 `internal/cli/internal/` 下复用公共的 daemon 查询和诊断契约。`read_only.go` 是连接已有后台的查询边界；认证、配置和其他命令在各自文件中执行用例，不另持有后台状态。

核心应用层的 `application.go` 负责依赖装配和共享状态边界，`configuration_operations.go` 负责配置写入与关联会话退役，`session_operations.go` 负责会话意图，`read_models.go` 负责可管理的只读视图。它们仍属于同一个 `Application`；文件拆分不新增状态所有者或改变锁顺序。IPC handler 只做契约转换，认证执行继续由 Supervisor、Session 和协议 Run 各自拥有。

继续阅读[架构概览](architecture.md)与[协议适配](protocols.md)。

## 审查兼容与重复实现

先从实际调用者追到状态所有者，再比较不同入口的权限、提交顺序、错误处理和清理责任。相同规则应由同一处维护。两个协议即使共享编码或网络操作，也要分别保留能验证各自报文的测试。

准备移除兼容逻辑时，列出仍受支持的消费者、受影响的数据和退出条件。检查脚本、安装器、平台构建条件与旧版本发起的升级。升级测试应保留旧程序作为起点，覆盖新旧数据并存、中断后重试和未知格式保护。涉及安装范围时，分别验证当前用户和系统服务身份。

## 提交改动

说明实际问题、改动后的行为和验证结果。测试优先覆盖领域规则、公共契约与真实调用链；避免只重复实现逻辑。涉及凭据、协议、并发生命周期或发行流程时，需要特别核对取消、清理、错误处理和敏感信息边界。

不要提交账号、密码、原始现场日志、用户数据或生成的发行产物。涉及协议兼容性时，分别说明来源、确定性测试和真实环境结果；不要将 mock 通过写成网络现场验证。
