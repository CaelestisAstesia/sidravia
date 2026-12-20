# 架构概览

Sidravia 将认证核心与用户界面分开。GUI 面向日常使用，CTL 提供高级控制；两者使用同一后台能力，不各自实现认证规则。当前协议实现为 Dr.Com 5.2.0 D，新增协议需要实现和验证对应代码。

## 程序组成

| 程序 | 职责 |
| --- | --- |
| `Sidravia.exe`（Windows）/ `sidravia_gui`（Linux） | Flutter 界面、窗口、托盘、通知和学校公告 |
| `sidraviactl` | 命令行意图收集、结果呈现，以及 GUI 启动所需的受限桥接 |
| `sidraviad` | 配置和凭据、网络观察、认证会话与协议执行 |
| `sidraviamanager` | 管理当前用户的命令入口、登录自启和受支持的后台服务方式 |
| `sidraviaupdater` | Windows 当前用户 MSI 安装版的下载、校验、更新交接和故障恢复 |

Windows 和 Linux 的 `sidraviactl update check` 在 CTL 进程内检查更新。Windows 当前用户 MSI 更新需用户确认，更新器会核对发布者、安装包摘要和已安装文件。Windows 系统版通过同范围安装包升级。Linux 的 RPM 和 DEB 由系统包管理器维护。便携版检查可用更新后由用户替换。见[更新说明](advance.md#更新检查与下载)。

本文描述当前源码职责，各发行版的支持范围以对应说明为准。Linux 核心包也包含管理工具，支持能力由安装形态和平台决定。系统集成见 [维护工具说明](manager.md)。

GUI 与 CTL 通过本机 IPC 调用后台。客户端不直接改写后台配置文件；维护工具不拥有认证会话。

通信契约在 `internal/ipc/contract` 中定义。桌面 GUI 和 CTL 按操作系统选择本机传输。Linux 使用 Unix 域套接字，Windows 使用命名管道。应用管理、独立后台和系统服务共用各自系统的传输方式，原生连接失败时不会切换到回环 WebSocket。

应用管理和独立后台通过私有运行记录识别当前进程，并在同一连接上验证后台实例。Linux 用户服务沿用这套验证。Windows 系统服务另外核对服务控制管理器登记的进程、服务身份和获授权的管理者。保留的回环 WebSocket 监听用于迁移期的旧工具。

## 对象与状态归属

| 对象或模块 | 拥有的事实 |
| --- | --- |
| Institution Profile | 随版本提供的非秘密机构参数、协议选择和可选公告入口 |
| Configuration Catalog | 保存的账号、凭据引用、绑定与覆写，以及普通模式的所选配置和全局自动连接策略。系统密钥环或私有文件保存密码 |
| Environment | 主机信息、网卡与网络观察。原生变化通知触发重读，按平台补齐通知覆盖缺口 |
| Supervisor | 会话集合、普通／多会话准入、端点占用检查和网络快照分发 |
| Session | 连接意图、本次不可变运行定义、状态与重试 |
| 协议 Factory / Run | 协议输入校验和一次可取消的协议执行 |
| daemon app | 跨所有者用例的执行顺序 |
| GUI | 界面偏好、草稿、窗口、通知和公告呈现 |

配置 ID 随持久数据保留；Session ID 只属于当前后台，后台重启后失效。普通后台最多一个活动会话。多会话独立后台允许多个配置并行认证，每份配置至多一路，且每路都需显式绑定本地接口与 IPv4。两种模式都可保留多条运行记录。Profile 不是用户账号，也不是可执行插件。

## 运行模式与生命周期

**headless** 后台由 CTL 启动，普通模式可由同一安装的 GUI 连接。多会话只在显式选择后启用，由 CTL 管理且跳过启动时自动登录。命令结束后后台继续运行。

**desktop** 后台绑定 GUI 的精确进程身份。GUI 退出或崩溃后，后台需要有界取消、等待与清理；窗口隐藏到托盘时后台继续运行。同一安装的 CTL 可以连接已有后台，进程的生命周期仍由 GUI 管理。

**systemd** 后台由 Linux 用户服务管理器托管。GUI 和 CTL 可连接同一后台，退出 GUI 后后台继续运行。主动停止服务或切换管理方式请用[用户服务命令](linux-portable.md#systemd-用户服务)。

**Windows 系统服务**由服务控制管理器托管。服务账户按已授权管理员的 SID 隔离连接配置，凭据存入服务账户的凭据管理器。GUI 偏好仍属于桌面用户。撤销管理授权会保留该账户的数据，不能据此认定凭据已删除。

同一用户的数据实例只能由一个后台管理。平台差异集中在主机、文件保护与系统集成等边界，认证核心保持共享。未支持的能力明确返回 Unsupported。

## 配置变更与状态读取

修改认证输入时，应用先校验候选值并提交持久配置，再退役旧的不可变 Session。保存本身不自动连接，GUI 可根据用户确认另外发起连接。保存失败与提交后的清理失败需要区别呈现。

客户端通过公开查询、快照和有界状态事件读取后台事实，不独立推导或拥有认证状态。事件只传递当前状态变化。

协议覆写由具体协议校验，只改变允许的有效输入，不改写实际网卡观察和 socket 绑定。错误保留稳定机器码、安全用户描述与内部原因各自的边界。

## 源码入口

1. [后台组合与生命周期](../internal/daemon/runtime.go)。
2. [应用编排](../internal/daemon/internal/application)和 [IPC 契约](../internal/ipc/contract)。
3. [认证会话](../internal/daemon/internal/session)与[协议契约](../internal/connection/auth/protocol)。
4. [命令行](../internal/cli)与 [Flutter 应用与导航](../gui/lib/app)、[连接状态](../gui/lib/connection)。
5. [Windows MSI 打包](../packaging/windows/msi)、[应用内更新](../internal/update)和[Linux 包维护](../packaging/linux)。

命名与领域术语见[命名与模块约定](code-conventions.md)。构建与验证见[开发指南](development.md)，协议扩展见[协议支持与适配](protocols.md)。
