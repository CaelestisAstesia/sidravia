# 命令行使用手册

## 开始使用

后文示例使用已加入 `PATH` 的程序名。Linux 系统安装版可直接调用：

```bash
sidraviactl --help
```

Linux 便携版在程序目录使用相对路径：

```bash
./sidraviactl --help
```

Windows 在程序目录打开 PowerShell：

```powershell
.\sidraviactl.exe --help
```

未加入 `PATH` 时，将后文命令开头的 `sidraviactl` 替换为对应平台的相对路径。

## 准备后台

查询命令读取当前安装可访问的后台：独立后台、正在运行的 systemd 用户服务或同一安装由 GUI 管理的后台。先查看状态：

```bash
sidraviactl daemon status
```

若后台正在运行，先查看活动认证会话，再决定是否切换或断开：

```bash
sidraviactl auth list
```

启动后台时，已启用自动登录的配置可能立即发起认证。若需启动独立后台，执行：

```bash
sidraviactl daemon start
```

若已经登记 systemd 用户服务且服务已停止，执行：

```bash
sidraviactl integration service start
```

GUI 管理的后台支持只读查询。要通过 CLI 修改配置或发起认证，请使用独立后台或正在运行的用户服务；退出应用管理的 GUI 会停止它管理的后台。

## 选择机构与网卡

查询已加载的机构，记下所需的 `PROFILE_ID`。机构目录可在首次网络观察到达前读取：

```bash
sidraviactl profile list
```

使用自动绑定时，创建配置无需提供网卡参数。需要指定接口和地址时，查询后台最近的观察：

```bash
sidraviactl network interfaces
```

每个接口显示名称、ID、运行状态及 IPv4 地址和前缀。地址分为自动候选、仅可显式绑定和当前不可绑定。自动选择使用自动候选地址。对于可显式绑定的 IPv4 地址，其下方会显示对应平台的绑定参数片段。复制从 `--interface-id` 开始的整段参数，追加到创建或更新配置的命令中。网卡 ID 和 IPv4 来自同一条地址记录，地址不含前缀长度，引号由程序生成。Linux 输出适用于 Shell，Windows 输出适用于 PowerShell。此查询仅提供文本输出。

“尚无已接受的网络观察”表示后台还未取得首份快照。查看后台状态，确认系统已启用目标接口并取得 IPv4，再执行查询。“已观察到空网卡列表”表示后台已取得观察，当时未列出接口。发起连接时会重新检查绑定。

## 保存与修改配置

首次使用可交互创建配置：

```bash
sidraviactl config create
```

自行指定配置 ID，选择已加载的机构，输入账号和密码，确认自动登录、重连及网卡设置。密码在终端隐藏输入。新配置默认使用系统密钥环、自动绑定和自动重连；启动时自动登录默认关闭。

下文将 `CONFIGURATION_ID` 替换为创建时指定的 ID。要查看已有 ID：

```bash
sidraviactl config list
```

查看所选配置：

```bash
sidraviactl config show CONFIGURATION_ID
```

将 `USERNAME` 替换为机构账号。更新机构和账号时，Linux Shell 示例为：

```bash
sidraviactl config update CONFIGURATION_ID \
  --profile PROFILE_ID \
  --username USERNAME
```

Windows PowerShell 的等价写法为：

```powershell
.\sidraviactl.exe config update CONFIGURATION_ID `
  --profile PROFILE_ID `
  --username USERNAME
```

修改绑定时，把网卡查询结果中的参数片段接在配置 ID 后；恢复自动选择使用：

```bash
sidraviactl config update CONFIGURATION_ID --automatic-binding
```

替换密码时在提示后输入新密码：

```bash
sidraviactl config set-password CONFIGURATION_ID
```

修改认证身份或绑定后，检查原会话状态，再决定是否用新配置连接。

创建或更新配置时使用覆写文件的方法见[协议上报覆写](reference/protocol-override.md#命令行)。

## 发起认证

使用保存的配置：

```bash
sidraviactl auth start --config CONFIGURATION_ID
```

只认证一次时，使用机构查询得到的 ID 和自己的账号，在提示后输入密码。此操作不创建保存配置：

```bash
sidraviactl auth start --profile PROFILE_ID --username USERNAME
```

自动化时可用 `--password-stdin` 从受信来源读取单行密码。不要将密码作为命令行参数。

## 查看、断开与切换会话

启动命令返回初始状态。将 `SESSION_ID` 替换为启动结果中的会话 ID；也可列出当前后台保留的会话：

```bash
sidraviactl auth list
```

查询后续认证结果。认证成功时，状态显示「已认证」（`authenticated`）：

```bash
sidraviactl auth status SESSION_ID
```

手动断开并保留会话：

```bash
sidraviactl auth stop SESSION_ID
```

重新连接该会话：

```bash
sidraviactl auth restart SESSION_ID
```

需要清除会话记录时执行以下操作，保存配置仍可使用：

```bash
sidraviactl auth remove SESSION_ID
```

停止和移除会话的写操作都可能启动独立后台，见[后台连接与命令副作用](reference/cli.md#后台连接与命令副作用)。

可以创建多份配置，同一时间只能运行一个活动认证会话。切换时先断开当前会话，再用另一份配置的 ID 发起认证。重启后台后重新查询会话 ID。要停止整个后台：

```bash
sidraviactl daemon stop
```

## 自动运行与系统集成

在选定配置上启用后台启动时自动登录和连接中断后重连：

```bash
sidraviactl config update CONFIGURATION_ID --auto-login true --auto-reconnect true
```

只能有一份配置启用自动登录。切换到另一份配置前，先关闭原配置的自动登录，再为目标配置启用。重连设置在下一次用该配置发起连接时生效。希望登录系统后启动后台，还需登记自启方式。仅后台运行使用：

```bash
sidraviactl integration autostart set daemon
```

图形版需要同时打开窗口时，可改选 GUI 自启：

```bash
sidraviactl integration autostart set gui
```

查询登录自启及命令入口的登记：

```bash
sidraviactl integration status
```

其他登记方式见[系统集成命令](reference/cli.md#integration系统集成)。

## 诊断与状态观察

持续观察会话和网络状态，按 Ctrl+C 结束观察：

```bash
sidraviactl auth watch
```

查询该会话收到的账户统计与通知，具体字段取决于机构服务：

```bash
sidraviactl auth business SESSION_ID
```

将 `FILE_PATH` 替换为尚不存在的目标文件路径，导出默认诊断摘要：

```bash
sidraviactl diagnostics export --output "FILE_PATH"
```

反馈问题时参阅[故障排查](troubleshooting.md#提交问题反馈)。完整导出包含更多身份及网络信息，分享前先核对[数据与隐私](privacy.md)。

## 软件更新

检查本机版本：

```bash
sidraviactl update version
```

查询可用更新：

```bash
sidraviactl update check
```

对于支持应用内安装的 MSI，使用检查结果提供的 `CANDIDATE_ID`。在 PowerShell 中下载并校验：

```powershell
.\sidraviactl.exe update download --candidate CANDIDATE_ID
```

准备安装时明确确认：

```powershell
.\sidraviactl.exe update apply --candidate CANDIDATE_ID --confirm
```

随后核对安装状态和实际版本。系统包与便携版的操作见[安装、更新与卸载](installation.md#更新)。全部公开命令、参数和输出约定见[命令行参考](reference/cli.md)。
