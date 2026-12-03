# 参与开发

Sidravia 的认证核心使用 Go，桌面界面使用 Flutter。开发者可以独立修改认证核心、图形界面、机构配置或发行工具。

- [设计哲学](design.md)
- [系统架构](architecture.md)：组件职责、状态归属与认证流程。
- [协议扩展与机构适配](protocols.md)：新增认证协议和机构配置。
- [开发工具说明](../../tools/developer/README.md)：完整构建、检查、制包及验收入口。

## 开发环境

根据需要修改的组件选择工具链。版本约束以仓库中的定义为准：

| 工具或依赖 | 版本与配置来源 |
| --- | --- |
| Go | [go.mod](../../go.mod)、[go.sum](../../go.sum) |
| Flutter | [gui/.flutter-version](../../gui/.flutter-version) |
| Dart、Flutter 依赖 | [gui/pubspec.yaml](../../gui/pubspec.yaml)、[gui/pubspec.lock](../../gui/pubspec.lock) |
| 发行制品验收工具 | [Taskfile.yml](../../Taskfile.yml)、[开发工具说明](../../tools/developer/README.md) |

### Go 核心

准备 Git 和项目指定版本的 Go。使用统一开发脚本时另需 Python 3。

Go 包的常规开发与测试无需安装 Flutter、MSI 制作工具或 Linux 软件包构建工具。构建完整 Linux Core 发行包时，还需要目标平台的 C 编译器和 libsecret 开发文件，用于构建凭据助手。

### 图形界面

使用 `gui/.flutter-version` 指定的 Flutter SDK 及其随附 Dart SDK。项目通过锁文件约束 Flutter 依赖解析。

Linux 原生桌面构建需要 Go、Python、Clang/C++、CMake、Ninja、pkg-config，以及 GTK 3、Ayatana AppIndicator GTK 3、WebKitGTK 4.1、Wayland 和 libsecret 的开发文件。运行时需要对应的系统共享库；使用系统密钥环还需要用户会话中的 Secret Service。

Windows 原生桌面构建需要匹配目标架构的 Flutter SDK、Go、Python、Windows PowerShell、Visual Studio C++ 桌面开发工具、Windows SDK 和 CMake/MSBuild。WebView2 SDK 由 Runner 的构建配置管理；在应用内查看公告需要 WebView2 Runtime。

### 发行工程

正式制包需要匹配目标平台的工具链、干净的源码提交及对应的归档或软件包工具。Windows MSI、Fedora RPM 和 Debian DEB 各自有专用构建入口。Task、uv 及锁定的 Python 测试依赖用于专项制品验收。

具体工具版本和完整环境准备见[开发工具说明](../../tools/developer/README.md)。普通代码贡献无需准备全部发行环境。

## 获取源码

在准备保存源码的父目录执行。以下两行适用于 Bash 和 PowerShell：

```bash
git clone https://github.com/CaelestisAstesia/sidravia.git
cd sidravia
```

复现 `0.6.0-alpha.1` 时，在新克隆中选择该版本实际使用的源码提交：

```bash
git switch --detach 3f50b0ee653c921454d890f70cd9dd058ac826d5
```

除非另有说明，后续命令均从仓库根目录执行。

## 构建核心

如果只需要编译 Go 程序，可以直接使用 Go 工具链，将产物输出至 `bin/`。

Linux：

```bash
mkdir -p bin
go build -mod=readonly -o ./bin/ \
  ./cmd/sidraviad ./cmd/sidraviactl ./cmd/sidraviamanager
./bin/sidraviactl --help
```

Windows PowerShell：

```powershell
New-Item -ItemType Directory -Force bin | Out-Null
go build -mod=readonly -o ./bin/ `
  ./cmd/sidraviad ./cmd/sidraviactl `
  ./cmd/sidraviamanager ./cmd/sidraviaupdater
.\bin\sidraviactl.exe --help
```

这些是独立开发二进制。完整运行布局还包括机构资料、布局描述和平台所需的辅助组件。需要测试可解压运行的 Core 时，使用开发工具中的制包入口。

`VERSION` 为构建使用的有效产品版本；`OUTPUT_DIRECTORY` 为新的输出目录，其父目录应已存在，目标目录本身尚不存在。制包需要干净提交和准确的项目工具链。

Linux x86-64：

```bash
python3 tools/developer/dev.py package \
  --target linux-amd64 --version VERSION \
  --output "OUTPUT_DIRECTORY"
```

Windows x86-64（PowerShell）：

```powershell
python tools/developer/dev.py package `
  --target windows-amd64 --version VERSION `
  --output "OUTPUT_DIRECTORY"
```

ARM64 目标分别使用 `linux-arm64` 和 `windows-arm64`。构建后的完整软件包可按[安装说明](../installation.md)在测试环境中使用。

## 构建图形界面

`FLUTTER_EXECUTABLE` 为项目指定 Flutter SDK 中的可执行文件路径。

### Linux

使用 Linux 桌面开发入口构建 Go 配套程序和 Flutter Release bundle：

```bash
python3 tools/developer/dev.py linux --flutter "FLUTTER_EXECUTABLE"
```

x86-64 产物位于 `gui/build/linux/x64/release/bundle/`，ARM64 产物位于 `gui/build/linux/arm64/release/bundle/`。

在隔离测试账户或测试桌面会话中启动 x86-64 构建：

```bash
./gui/build/linux/x64/release/bundle/sidravia_gui
```

ARM64 使用对应的 bundle 目录。保留完整目录及其配套文件。

### Windows

Windows 的普通桌面构建入口负责编译 Flutter Runner 与资源。需要可运行整套产品时，还应装配对应版本的认证核心、维护工具和机构资料。

以下入口从干净源码构建并检查完整 GUI 便携包。`WINDOWS_WORKSPACE` 为专用的新本地工作目录，`GO_EXECUTABLE` 和 `FLUTTER_EXECUTABLE` 为 Windows 原生工具的完整路径，`VERSION` 为产品版本。

```powershell
python tools/developer/dev.py windows --package --version VERSION `
  --workspace "WINDOWS_WORKSPACE" `
  --flutter "FLUTTER_EXECUTABLE" --windows-go "GO_EXECUTABLE"
```

根据脚本输出的报告，在对应 `distribution` 目录中找到 GUI ZIP。将 `GUI_ZIP_PATH` 替换为该归档的实际路径，`EXTRACT_DIRECTORY` 替换为新的解压目录：

```powershell
Expand-Archive -LiteralPath "GUI_ZIP_PATH" -DestinationPath "EXTRACT_DIRECTORY"
```

在隔离测试账户中，从解压后 `Sidravia.exe` 所在目录打开 PowerShell：

```powershell
.\Sidravia.exe
```

只编译 Runner、检查未提交的 GUI 修改或进行 Windows 桌面联调时，按[开发工具说明](../../tools/developer/README.md)选择相应入口。

### 页面预览

开发工具的 `preview` 入口提供采用合成内存数据的 Web 页面演示，可用于检查共享界面的布局和交互。原生窗口、托盘、后台通信和实际认证应在目标平台的桌面构建中验证。

## 检查与测试

按修改范围选择测试。以下入口不需要全部依次执行。

### Go

对较大改动，可先取得针对当前变更的检查建议。`BASE_REF` 为用于比较的基准分支或提交，例如项目当前的主分支：

```bash
python3 tools/developer/dev.py check --recommend --base BASE_REF
```

Windows 下可用 `python` 调用同一脚本。

运行原生 Go 检查（格式、测试和 vet）：

```bash
python3 tools/developer/dev.py verify --scope go --go-checks native
```

对于协议及机构配置改动，可执行：

```bash
go test -count=1 ./internal/connection/auth/... ./internal/connection/profile/catalog
```

涉及 CLI、IPC 及后台的改动，可执行：

```bash
go test -count=1 ./internal/cli/... ./internal/ipc/... ./internal/daemon/...
```

上述 Go 包测试可在没有图形桌面的环境中运行。需要验证平台原生行为时，选择相应操作系统的检查入口。

### GUI

运行 Flutter 分析及组件测试：

```bash
python3 tools/developer/dev.py check --scope gui --flutter "FLUTTER_EXECUTABLE"
```

Linux 的原生策略检查、Flutter 测试和桌面编译入口：

```bash
python3 tools/developer/dev.py linux --check-gui --flutter "FLUTTER_EXECUTABLE"
```

需要验证真实桌面进程、后台及 IPC 配合时，使用隔离集成测试。该入口需要图形桌面、会话 D-Bus 及相应运行依赖：

```bash
python3 tools/developer/dev.py linux --integration --flutter "FLUTTER_EXECUTABLE"
```

Windows 的原生 GUI 检查使用 `windows --check-gui` 开发入口。原生窗口策略与桌面 IPC 验收的专用脚本及执行条件见[开发工具说明](../../tools/developer/README.md)。

### 软件包

制品检查使用 Task 任务 `accept:distribution`。安装、升级、卸载及系统服务生命周期验收需要相应目标平台的隔离环境。完整入口见[开发工具说明](../../tools/developer/README.md)。

构建检查、原生运行、桌面交互和真实网络认证分别验证不同的产品能力。测试应与改动涉及的行为相匹配。

## 提交贡献

通过 [Issues](https://github.com/CaelestisAstesia/sidravia/issues) 讨论问题或建议，通过 Pull Request 提交代码与文档。

提交 Go 代码前使用 `gofmt` 格式化，并运行与改动相关的测试及 vet 检查。GUI 改动应通过 Flutter 分析及相关测试。新增或修改依赖时，更新对应依赖定义和锁文件，检查许可证及第三方声明。

持续集成入口见 [Verify 工作流](../../.github/workflows/verify.yml)。正式制品构建由 [Package 工作流](../../.github/workflows/package.yml) 负责。

涉及认证、凭据、系统集成或安装维护的测试，应使用隔离目录、测试凭据及专用测试环境。不要将真实账号、密码、运行访问令牌或原始认证报文提交到仓库。

项目及第三方许可材料见 [LICENSE](../../LICENSE)、[THIRD-PARTY-NOTICES.txt](../../THIRD-PARTY-NOTICES.txt) 和[许可证与致谢](../acknowledgements.md)。
