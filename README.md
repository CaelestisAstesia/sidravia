# Sidravia

**网络接入认证客户端**

Sidravia 是一款开源的网络接入认证客户端，提供图形界面与命令行工具，支持 Windows 和 Linux。

[公开发行版本](https://github.com/CaelestisAstesia/sidravia/releases) · [安装说明](docs/installation.md) · [变更日志](CHANGELOG.md)

## 功能

- 自动认证与断线重连
- 登录自启与独立后台运行
- 多配置管理与命令行操作
- 连接诊断与日志记录

## 平台支持

| 平台         | 主要支持目标 | 实验性支持        |
| ---------- | ------ | ------------ |
| Windows 11 | x86-64 | ARM64        |
| Fedora 45  | x86-64 | ARM64        |
| Debian 13  | —      | x86-64、ARM64 |
| Linux 便携版  | x86-64 | ARM64        |

提供 Windows MSI 安装包、Linux RPM 和 DEB 软件包，以及两端的便携版。各版本的下载与支持范围以相应发行说明为准。

## 认证网络支持

| 机构与网络 | Profile ID | 实现分类 | 认证协议 |
|---|---|---|---|
| 吉林大学校园网 | `jlu` | 标准实现 | `drcom-5.2.0-d` |
| 吉林大学校园网 | `jlu-experimental` | 实验性实现 | `drcom-5.2.0-d` |

实验性实现使用独立的协议行为，目前尚未完成充分的实际校园网络验证。

## 文档

- [安装、更新与卸载](docs/installation.md)
- [图形界面使用手册](docs/guide.md)
- [命令行使用手册](docs/cli.md)
- [命令行参考](docs/reference/cli.md)
- [系统维护工具参考](docs/reference/manager.md)
- [协议上报覆写](docs/reference/protocol-override.md)
- [故障排查](docs/troubleshooting.md)
- [数据与隐私](docs/privacy.md)

## 贡献

欢迎通过 [Issues](https://github.com/CaelestisAstesia/sidravia/issues) 反馈问题、提出建议，或通过 Pull Request 贡献代码与文档。

欢迎贡献其他网络认证协议及机构的适配。

开发环境、系统架构及协议适配见[参与开发](docs/development/README.md)。

## 许可证

Sidravia 采用 [GNU Affero General Public License v3](LICENSE) 开源许可证。

[第三方许可证与致谢](docs/acknowledgements.md)
