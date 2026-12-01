# 命令行使用手册

Sidravia 提供 `sidraviactl` 命令行工具，可以独立完成认证、配置管理、后台控制和诊断操作。

本文介绍常见使用任务。完整命令语法、选项和行为约束见[命令行参考](reference/cli.md)。

## 开始使用

以下命令假定 `sidraviactl` 已加入当前用户的 PATH。

如果尚未加入 PATH：

- Windows PowerShell：在程序目录中使用 `.\sidraviactl.exe`。
- Linux 便携版：在程序目录中使用 `./sidraviactl`。
- Linux RPM、DEB 安装版：直接使用 `sidraviactl`。

使用 `--help` 查看帮助：

```sh
sidraviactl --help
sidraviactl help auth start
```

命令中的 `<configuration-id>`、`<session-id>` 等表示需要替换的参数，实际输入时不保留尖括号。

不要将密码写入命令行参数。

## 保存配置并连接

首次使用时，先创建一份认证配置：

```sh
sidraviactl config create
```

交互模式会引导你填写配置 ID、选择机构、输入账号和密码，并按需选择网卡。

新配置的默认行为：

- 网卡采用自动选择。
- 自动登录默认关闭。
- 自动重连默认开启。
- 密码默认保存在系统密钥环。

创建完成后，使用配置 ID 发起认证：

```sh
sidraviactl auth start --config campus
```

这里的 `campus` 是创建时指定的配置 ID。

`auth start` 返回初始状态及 Session ID，不会等待认证完成。使用返回的 ID 查询实际状态：

```sh
sidraviactl auth status <session-id>
```

如果没有记住 Session ID，可以先执行：

```sh
sidraviactl auth list
```

认证成功应以对应 Session 进入已连接状态为准，而不是仅凭 `auth start` 的命令返回结果判断。

通常无需手动启动后台再创建配置或发起认证。使用 systemd 管理后台且服务已停止时，需要先启动相应服务。

## 一次性认证

如果不需要保存账号配置，可以直接使用机构 Profile 发起一次性认证：

```sh
sidraviactl auth start --profile jlu --username <username>
```

程序会在终端中隐藏输入密码。

一次性认证不会创建持久配置。后续需要重新认证时，应重新提供账号和密码。

非交互场景可以使用 `--password-stdin`，由受信任的秘密管理程序通过标准输入提供单行密码。

```sh
sidraviactl auth start --profile jlu --username <username> --password-stdin
```

不要把密码放入命令行参数、脚本字符串或日志。

当前只允许一个活动认证会话。已有会话正在认证或连接时，发起另一份配置的认证可能冲突。

## 查看状态与配置

常用查询命令：

```sh
sidraviactl daemon status
sidraviactl auth list
sidraviactl config list
sidraviactl profile list
sidraviactl network interfaces
```

查看指定配置和会话：

```sh
sidraviactl config show campus
sidraviactl auth status <session-id>
```

`daemon status` 用于查看后台进程状态，不代表网络认证成功。

`profile list` 可查看可用机构 Profile；`network interfaces` 可查看后台已观察到的网卡及 IPv4 候选。

这些只读查询连接已有后台，不会为了查询而自动启动后台。后台未运行时，请根据需要明确启动。

## 断开与重新连接

停止指定认证会话：

```sh
sidraviactl auth stop <session-id>
```

停止会话不会删除会话记录，也不会删除保存的账号配置。

重新启动该会话：

```sh
sidraviactl auth restart <session-id>
```

如果需要彻底移除会话记录：

```sh
sidraviactl auth remove <session-id>
```

`auth remove` 只删除 Session，不删除持久认证配置。

如果需要停止整个后台：

```sh
sidraviactl daemon stop
```

停止后台会结束其认证会话，但保留持久配置。

后台重启后，旧 Session ID 不再代表原有连接。需要重新查询会话，或通过配置 ID 发起新的认证。

## 修改连接配置

查看可用机构和网卡：

```sh
sidraviactl profile list
sidraviactl network interfaces
```

修改配置：

```sh
sidraviactl config update campus --profile <profile-id> --username <username>
```

指定网卡时，必须同时提供网卡 ID 和对应的 IPv4 地址：

```sh
sidraviactl config update campus --interface-id <interface-id> --local-ipv4 <IPv4>
```

恢复自动选择：

```sh
sidraviactl config update campus --automatic-binding
```

更新密码：

```sh
sidraviactl config set-password campus
```

程序会在终端中隐藏输入新密码。非交互场景可使用 `--password-stdin`。

修改认证身份、网卡绑定或协议覆写可能结束当前会话。保存配置不会自动使用新配置重新连接，需要重新发起认证。

修改自动重连策略不会影响当前会话及其正在进行的重试，新设置将在下次使用该配置发起连接时生效。

## 管理多份配置

可以保存多份认证配置，但同一时间只允许一个活动认证会话。

创建另一份配置：

```sh
sidraviactl config create
```

先查看当前会话：

```sh
sidraviactl auth list
```

停止原会话后，使用另一份配置连接：

```sh
sidraviactl auth stop <session-id>
sidraviactl auth start --config campus2
```

配置 ID 是持久标识，可以在后台重启后继续使用。Session ID 则属于当前后台进程，不能当作长期保存的连接标识。

同一时间也只能有一份配置启用自动登录。启用另一份配置的自动登录前，应先关闭原配置的自动登录。

## 自动登录与系统自启

自动登录与系统登录自启是两个独立设置。

启用保存配置的自动登录与自动重连：

```sh
sidraviactl config update campus --auto-login true --auto-reconnect true
```

其中：

- 自动登录：后台启动时，使用已保存的配置发起认证。
- 自动重连：连接意外中断后，按照配置的重试策略恢复。

要让后台在用户登录系统时自动启动，还需要登记登录自启。

仅启动后台：

```sh
sidraviactl integration autostart set daemon
```

同时启动图形界面：

```sh
sidraviactl integration autostart set gui
```

查看当前用户的系统集成状态：

```sh
sidraviactl integration status
```

按需加入命令入口：

```sh
sidraviactl integration path enable
```

撤销时分别使用：

```sh
sidraviactl integration autostart disable
sidraviactl integration path disable
```

系统自启登记不会立即发起认证。要实现登录后自动联网，必须同时启用适当的登录自启和配置自动登录。

Linux 还支持使用 systemd 用户服务管理后台，完整操作见[命令行参考](reference/cli.md#integration系统集成)。

## 诊断与状态观察

持续观察认证会话及网络状态：

```sh
sidraviactl auth watch
```

按 `Ctrl+C` 停止观察，不会因此断开认证连接。

导出诊断摘要：

```sh
sidraviactl diagnostics export --output diagnostics.json
```

目标文件必须尚不存在。默认导出脱敏诊断摘要。反馈问题时请参阅[故障排查](troubleshooting.md#提交问题反馈)。

需要完整运行状态时，可以使用：

```sh
sidraviactl diagnostics export --full --output diagnostics-full.json
```

完整诊断可能包含账号、网卡和网络地址。分享前请检查文件内容，避免公开不希望披露的信息。

查询服务器账户统计及最近文字通知：

```sh
sidraviactl auth business <session-id>
```

该命令只读，输出 JSON。统计内容取决于认证服务器；没有统计信息不能据此判断认证失败。

## 软件更新

查看已安装版本：

```sh
sidraviactl update version
```

检查可用更新：

```sh
sidraviactl update check
```

对于支持应用内安装的 Windows MSI 安装版，可以使用检查结果中的候选 ID 下载并应用更新：

```sh
sidraviactl update download --candidate <candidate-id>
sidraviactl update apply --candidate <candidate-id> --confirm
```

执行后还应通过更新状态和版本信息确认最终结果。

RPM 和 DEB 由系统包管理器更新。便携版需要从发行页面下载新归档并手动替换，不能通过上述命令原位升级。

不同安装形态的更新限制和操作方式见[安装、更新与卸载](installation.md#更新)。

## 进一步参考

- [完整命令语法与参数](reference/cli.md)
- [安装、更新与卸载](installation.md)
- [图形界面使用手册](guide.md)
- [故障排查](troubleshooting.md)
- [数据与隐私](privacy.md)
