# 把小幕装到 iPhone 或 iPad 上

小幕不在 App Store。未签名的安装包不能点开就装上，要用你自己的免费 Apple 账号签名。普通用户不用编译，也不用把账号、密码、验证码交给任何人。

装到手机上只有两种办法。两种挑一种，从头到尾只做这一种。不要两种一起做，也不要把下面提到的软件全装上。

**第一种：电脑上用 Sideloadly。** 手机上还没有 AltStore，也没有 SideStore，就走这种。Mac 只装 Sideloadly。Windows 还要先装桌面版 iTunes 和桌面版 iCloud，这两个是给 Sideloadly 连手机用的，不是另外的装法。装好之后，只用 Sideloadly 把小幕装进手机，不要再装 AltStore 或 SideStore。

电脑上会依次看到下面这些画面。点哪里、装完怎么打开，写在[用 Sideloadly 安装](ios-install-sideloadly.md)。

从发布页只下载 `xiaomu-0.1.17.ipa`。`.apk` 是安卓包，Source code 是源代码，都不要下。

![发布页 Assets，只点 xiaomu-0.1.17.ipa](screenshots/ios-install/sideloadly/github-assets.webp)

到 Sideloadly 官网下载安装包。Mac 点左边紫色按钮。64 位 Windows 点 Windows。只有系统类型写着 32 位才点 32-bit。

![官网的三个下载按钮](screenshots/ios-install/sideloadly/download-buttons.webp)

Mac 打开下载的 `SideloadlySetup.dmg` 之后，把左边的 `Sideloadly.app` 拖到右边的 Applications。

![Mac 安装盘：Sideloadly.app 拖进 Applications](screenshots/ios-install/sideloadly/mac-setup.webp)

Windows 点了 Windows 之后，先不要装 Sideloadly。按这个窗口先装网页版 iTunes，再装网页版 iCloud，两样都装完再点下面的紫色按钮。不要用 Microsoft Store 里的 iTunes 或 iCloud。iTunes 和 iCloud 自己的安装向导没有实拍。

![Windows 上先看到的安装前提示](screenshots/ios-install/sideloadly/windows-before-install.webp)

Sideloadly 打开后，把 IPA 放进去。左边文件名会被挤成两行，看起来像 `xiaomu-0.1.1` 和 `7.ipa`，实际文件是 `xiaomu-0.1.17.ipa`。设备名这张图里遮住了，你那里应显示自己的 iPhone。Apple ID 填你自己的账号，再点 Start。登录和验证码只在这台电脑上输入，那两步没有实拍。

![Sideloadly 0.80 已放入 IPA，账号还没填，设备名已遮住](screenshots/ios-install/sideloadly/window.webp)

**第二种：用手机上已经有的 AltStore 或 SideStore。** 只打开你已经有的那一个，把小幕的源加进去。不要再装 Sideloadly。两个都有的话，只用你平时用来刷新的那一个，不要各装一遍小幕。手机上如果还没有这两个 App，不要为了走第二种去新装，改走第一种。步骤在[添加小幕的源](ios-install-altstore.md)。

选定之后只看对应的那一篇。另一篇不用打开。

## 装之前先知道的事

这次公开的 `xiaomu-0.1.17.ipa` 声明最低系统是 iOS 17.0。低于这个版本装不上。手机画面截自一台 iPhone 15 Pro Max，系统 iOS 27.2，简体中文，上面已经装着小幕 0.1.17。电脑画面是 Mac 上的 Sideloadly 0.80。账号、设备名已经从画面里去掉。

免费账号签的包大约 7 天有效，每台设备最多 3 个这样的 App。到期前续签。续签时不要先删掉小幕，也不要改应用标识。删掉之后，配置和播放记录可能一起没了，小幕没有备份恢复界面。

看到撤销证书的提示就停下来，不要马上换一个签名工具。

密码、双重认证码和锁屏密码只在你自己的电脑或手机弹窗里输入。不要截图发给别人。

播放、到期后续签、覆盖升级，这次都没有实拍。装好的标准是能打开到首页。
