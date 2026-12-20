# 许可证与致谢

Sidravia 采用 [GNU Affero General Public License v3](../LICENSE)。使用、修改和分发时请遵守许可证要求。

## 协议参考

感谢 [drcom-generic](https://github.com/drcoms/drcom-generic) 项目及其贡献者公开的 Dr.Com 协议研究与适配资料，为本项目理解和核对协议行为提供了参考。

## 字体

普通 GUI 使用平台默认字体与系统回退字体。文档截图使用 HarmonyOS Sans SC，程序不随包提供该字体。界面图标使用 Material Icons，许可见[随包声明](../gui/assets/fonts/MaterialIcons-LICENSE.txt)。

运行状态快照使用 Source Code Pro Regular（SIL Open Font License 1.1），许可证见
[SourceCodePro-LICENSE.md](../gui/assets/fonts/SourceCodePro-LICENSE.md)。随包文件保留原始字体，
来自 Fedora 官方 `adobe-source-code-pro-fonts` 2.042.1.062.1.026-10.fc45 包；程序许可页也可查看。

## 第三方依赖

Go 依赖见 [go.mod](../go.mod)，Flutter 依赖见 [gui/pubspec.yaml](../gui/pubspec.yaml)。随包分发的依赖和许可见[第三方声明](../THIRD-PARTY-NOTICES.txt)。发行包和程序中的许可材料应随相应组件保留。Linux 使用系统 libsecret。Windows 的 MSI 使用固定的 [msitools／Wixl 构建工具](../packaging/windows/msi/build-toolchain.sh) 生成。

返回[项目首页](../README.md)。
