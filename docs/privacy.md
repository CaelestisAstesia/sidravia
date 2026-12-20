# 数据与隐私

## 账号与密码

每条连接配置的账号、网卡绑定、协议上报覆写和密码保存方式都保存在 `configurations.json`。使用密钥环时，配置文件只保存密码引用。

**便携版新配置默认在程序目录的 `config/configurations.json` 中保存明文密码。** 复制目录也会复制密码，请勿将配置文件或备份公开分享。修改密码时默认沿用原保存方式。

便携版也可以选择「系统密钥环」。密钥环条目按配置文件路径区分。移动或复制到其他路径后，需要重新输入密码。从未区分路径的旧便携版升级时，也需要重新输入。程序不会自动读取或删除原路径的密码，原条目可能仍留在系统密钥环中。便携版主动选择密钥环后，保存失败不会改存明文。

**普通安装版**默认使用 Windows 凭据管理器或 Linux 桌面的 Secret Service。密钥环暂时锁定时，后台等待解锁再认证。没有密钥环服务时，普通安装版可使用受文件权限保护的明文存储。**Windows 系统安装版**仅使用服务账户的凭据管理器。

文件权限无法阻止持有当前账户或更高权限的程序读取明文密码。请按凭据保管含密码的文件及备份。CTL 从终端输入密码时不会回显，脚本可用 `--password-stdin`。

## 数据位置

在桌面版「设置 → 诊断与更多信息 → 文件位置」中可复制路径，或打开可访问的目录。命令行运行 `sidraviactl paths --all` 可查看当前安装的路径及兼容位置。路径可能尚未创建。Windows 系统服务版的连接配置受服务账户保护，界面偏好和工具日志仍属于当前用户。

从 0.7.0-alpha.5 升级时，若尚未生成新版文件，程序会读取原有的 `configurations-v5.json` 和 `gui-settings.json`，分别在保存时写入新文件。连接配置保存到 `configurations.json`，文件内的格式版本统一为 7。旧文件不会同步后续修改。修改或删除密码后，旧文件中的凭据引用可能已失效，回退时可能需要重新输入密码。

桌面版不会导入早期同名的旧格式明文配置。首次成功保存时，新文件会替换已识别的旧格式明文配置，不再额外保留一份明文备份。请在升级前自行备份需要保留的文件，备份中可能包含密码。

### Windows

下表列出 Windows 用户安装版与便携版的主要数据位置。`<程序目录>` 指程序文件所在的文件夹；开发和测试使用的数据位置另行隔离。

| 数据 | 用户安装版 | 便携版 |
| --- | --- | --- |
| 账号配置 | `%APPDATA%\Sidravia\configurations.json` | `<程序目录>\config\configurations.json` |
| GUI 设置 | `%APPDATA%\Sidravia\preferences.json` | `<程序目录>\config\preferences.json` |
| 后台运行信息 | `%LOCALAPPDATA%\Sidravia\runtime.json` | `<程序目录>\runtime\runtime.json` |
| 后台日志 | `%LOCALAPPDATA%\Sidravia\logs\` | `<程序目录>\logs\` |

**Windows 系统安装版**的后台以独立服务账户运行。服务按已授权管理员的 Windows 安全标识符（SID）分开保存连接配置和自动登录设置，文件位于 `%SystemRoot%\ServiceProfiles\Sidravia\AppData\Local\Sidravia\operators\<SID>\configurations.json`。服务密码仅保存在服务账户的 Windows 凭据管理器中，不支持明文保存。服务不会自动导入桌面账户的配置或没有管理员标识的旧服务配置。

`institution-profiles` 是随版本提供的机构参数，不含用户账号密码；GUI 设置文件也不保存密码。不要用旧版机构配置替换新版随包资源。

随包的 `sidravia.layout` 描述安装布局。请保留原文件，资料始终留在各自布局的目录中。Linux 核心便携包也将配置、运行信息和日志保存在程序目录下。

学校公告使用的 WebView2 缓存，在两种 Windows 布局下均位于 `%LOCALAPPDATA%\Sidravia\announcement-webview\production\`；删除便携目录不会清理这部分缓存。隔离实例使用同一父目录下的 `ns-<小写命名空间>`。

### Linux

| 数据 | RPM／DEB 安装版 | 便携布局 |
| --- | --- | --- |
| 账号配置 | `~/.config/Sidravia/configurations.json` | `<程序目录>/config/configurations.json` |
| GUI 设置 | `~/.config/Sidravia/preferences.json` | `<程序目录>/config/preferences.json` |
| 后台运行信息 | `~/.cache/Sidravia/runtime.json` | `<程序目录>/runtime/runtime.json` |
| 后台日志 | `~/.cache/Sidravia/logs/` | `<程序目录>/logs/` |

`XDG_CONFIG_HOME` 和 `XDG_CACHE_HOME` 为绝对路径时，分别替换上表的 `~/.config` 与 `~/.cache`；空值或相对值使用默认路径。GUI 与核心共享同一布局，系统安装包与便携版的数据分别保存在各自目录。Linux 公告使用临时 WebKit 会话，不创建 Windows WebView2 的共享持久缓存。

指定 `SIDRAVIA_NAMESPACE` 的隔离实例中，非便携布局的配置、GUI 设置、运行信息和日志集中到 `<配置根>/Sidravia/namespaces/<namespace>/`；便携布局使用 `<程序目录>/namespaces/<namespace>/`。这些隔离配置也可能含明文密码。

更新检查及下载还会使用受保护的用户缓存保存候选包、签名证据和操作回执；这些缓存位于程序目录之外。不要在更新仍进行或结果不明时删除这些记录，应先用 `update status` 核对。

## 网络通信

- **认证通信**：Dr.COM 按协议向认证服务器发送账号、认证数据及主机和网络信息。这类通信不能视为加密传输。
- **本机通信**：GUI、CTL 与后台通过本机通信通道交换信息，用于控制认证和查询状态。
- **更新**：手动检查、下载或应用更新会访问 GitHub Releases 与其资产下载服务，以获取版本、软件包及签名证明；这些操作不需要上传账号配置或校园认证凭据。
- **学校公告**：公告窗口加载学校原网页，学校网站会收到相应网页请求。两份吉林大学配置在能取得账号时，都可能把账号作为 URL 编码的参数发给学校公告地址。手动查看时，即使还未连接，也可能使用所选配置中的账号。公告使用 HTTP，该请求及参数不受 HTTPS 保护。公告请求不包含密码。

## 日志与诊断

TRACE 会记录完整认证协议报文，可能包含账号和认证信息，仅在排障需要时开启。排障结束后恢复原日志等级，并重启核心使其生效。降低日志等级不会删除此前已生成的 TRACE 日志。

GUI「运行状态快照」显示并复制界面已接收的公共状态，排除密码、IPC 授权令牌、认证密钥和原始认证报文。账号、IP、网卡名称、地址和各种标识等非秘密字段保留原值，没有身份脱敏。快照基于已有界面数据，无法恢复后端未提供的内部字段。CTL 的 `diagnostics export` 默认提供脱敏摘要，`--full` 导出与 GUI 共用数据来源的完整后台快照。分享前请检查快照、日志、截图和其他附加材料，不要直接上传整个程序目录或数据目录。

协议上报覆写文件可能包含主机名、MAC 和 IP 等信息，分享前也应检查并遮蔽不希望公开的内容。

导出的诊断文件、手动复制的日志和配置备份由你自行保管；程序卸载或日志轮转不会自动清理这些副本。

## 备份与卸载

备份前，请正常退出 GUI 和后台。Linux 使用 systemd 托管时，先停止用户服务。便携版在包根目录运行 `./sidraviactl integration service stop`，RPM 安装后运行 `sidraviactl integration service stop`。需要保留账号与连接设置时，备份 `configurations.json`。需要保留外观等 GUI 设置时，同时备份 `preferences.json`。明文模式的配置备份包含密码。系统密钥环密码由当前账户的密钥环保管，跨设备恢复配置时应准备重新输入。

无需为恢复配置备份 `runtime.json` 等临时运行信息，也不要用旧版运行记录替换新版文件。从 0.6.0-alpha.1 起支持正向升级，旧版不支持直接读取新版数据。连接配置和 GUI 设置若需迁移，程序会先创建本次迁移的副本；确认迁移成功后删除本次副本，失败时保留供恢复。既有历史备份由用户保管。

Windows MSI 安装版卸载默认保留用户数据和公告缓存。卸载前先退出当前账户中的 Sidravia 图形界面和后台。使用交互式卸载完成移除时，若 Windows Installer 支持回滚，可勾选同时清理本地数据。

RPM 和 DEB 卸载保留用户数据。需要主动删除本机数据时，安装版 GUI 可在「设置 → 诊断与更多信息 → 清理本机数据」查看范围并确认。CTL 可用 `sidraviactl cleanup status` 预览，再把返回的 `confirmation` 值交给 `sidraviactl cleanup apply --confirm TOKEN`。操作会停止当前安装的后台，并删除预览中列出的当前用户数据；Windows 的共享公告缓存也可能包含在内。需要用这条入口清理时，请在卸载程序之前操作。

删除便携目录会同时删除其中的账号配置、GUI 设置和日志。先备份需要保留的数据，按[更新、移动与卸载](guide.md#更新移动与卸载)处理相应的系统集成。Windows 维护命令见 [Windows 维护工具](manager.md)。
