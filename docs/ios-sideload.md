# iOS 安装与自签

**目前 GitHub Releases 只提供 Android 安装包。** 打开发布页并展开「Assets（附件）」，可以看到 `.apk` 和校验文件。iPhone 和 iPad 需要专门为真机编译的 `.ipa` 文件；CI 里的 iOS 模拟器 `.app` 只能在 Mac 的模拟器中运行。等发布页提供真机 IPA，再按下面的步骤安装。[小幕发布页](https://github.com/arixbit/xiaomu-mobile/releases)

## 第一次安装到 iPhone 或 iPad

下面以 Sideloadly 为例。准备一台 Mac 或 Windows 电脑、一根能传数据的 USB 线，以及你自己的免费 Apple 账号。自签就是用这个账号给安装包签名，让设备允许运行它。小幕的真机安装、播放和续签仍待设备验证。

1. **在电脑上准备两个文件。** 从小幕发布页下载真机 `.ipa`，保留原文件。在电脑上下载并安装对应系统的 Sideloadly。Windows 用户先按官网下载页的提示准备桌面版 iTunes 和 iCloud，再连接设备。[Sideloadly 官网](https://sideloadly.io/)
2. **用线连接设备。** 解锁 iPhone 或 iPad，插上数据线。设备弹出「要信任此电脑吗？」时点「信任」，输入锁屏密码。在电脑上打开 Sideloadly，确认设备列表里出现了这台设备，并选中它。
3. **在电脑上安装小幕。** 将小幕的 `.ipa` 拖进 Sideloadly，填写自己的 Apple 账号，点击「Start」。按提示完成登录及双重认证，保持设备连接，直到工具提示安装完成。此时设备主屏幕或 App 资源库里应出现「小幕」。[Sideloadly 操作说明](https://sideloadly.io/)
4. **在设备上首次打开。** 点「小幕」。如果提示「未受信任的开发者」，到「设置 → 通用 → VPN 与设备管理」，在「开发者 App」里选择刚才签名用的账号，点「信任」并按系统提示确认。[设备信任菜单说明](https://faq.altstore.io/altstore-classic/how-to-install-altstore-macos)
5. **按提示开启开发者模式。** iOS / iPadOS 16 及以上若提示需要开发者模式，到「设置 → 隐私与安全性 → 开发者模式」打开开关，按提示重启。重启解锁后，再点一次「开启」并输入锁屏密码。回到主屏幕打开「小幕」，看到首页即完成首次启动。[Apple 开发者模式说明](https://developer.apple.com/documentation/xcode/enabling-developer-mode-on-a-device)

## 每 7 天续签

免费账号的签名有效期为 7 天。最容易记的办法是设一个每 6 天重复的提醒。到期前把设备接回电脑，保留手机上已有的小幕，用同一 Apple 账号和同一份 IPA 再做一次第 3 步，保持原来的 App 标识设置。若已过期打不开，也先按这个流程重新签名安装。Sideloadly 另外提供自动刷新，可在电脑端配置。[Apple 免费账号说明](https://developer.apple.com/help/account/basics/about-your-developer-account/) · [Sideloadly 续签说明](https://sideloadly.io/)

## 自签工具参考

- [SideStore](https://sidestore.io/)　首次安装需要电脑配对，之后可按工具说明在手机上续签。
- [AltStore Classic](https://faq.altstore.io/altstore-classic)　通过电脑上的 AltServer 安装和续签。
- [Sideloadly](https://sideloadly.io/)　在 macOS 或 Windows 上给 IPA 签名并安装到设备。

小幕的实测步骤将与真机 IPA 一起发布。当前进度见 [移动端验证记录](phase0.md)。
