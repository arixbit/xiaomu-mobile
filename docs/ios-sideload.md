# iOS 安装（自签）

小幕移动版不走 App Store。iOS 需要把未签名的 IPA 用你自己的免费 Apple ID 签名后安装，签名 7 天过期，过期重签一次（数据不丢）。

## 方法一：SideStore（推荐，手机上就能续签）

1. 电脑上按 SideStore 官网教程装好 SideStore（需要一次电脑配合配对）。
2. 下载小幕的 IPA，用 SideStore 打开安装。
3. 7 天到期前在 SideStore 里点 Refresh 续签，不用再连电脑。

## 方法二：AltStore

1. 电脑装 AltServer，手机装 AltStore（官网教程）。
2. 用 AltStore 打开 IPA 安装。
3. 续签：手机和电脑同一 WiFi 时在 AltStore 里 Refresh；免费账号最多同时装 3 个自签 App。

## 方法三：Sideloadly（电脑直装）

电脑装 Sideloadly，连手机，拖入 IPA，输 Apple ID 签名安装。续签要再连一次电脑。

## FAQ

- **7 天后打不开 / 闪退**：签名过期了，重新签一次即可，数据还在。
- **提示"不受信任的开发者"**：设置 → 通用 → VPN 与设备管理 → 信任你的 Apple ID。
- **装不上，提示 App 数量超限**：免费账号最多 3 个自签 App，删掉一个不用的。
- **TrollStore**：只支持 iOS 14.0–17.0 的部分版本，能用就不用续签；新系统别指望。
- **自签问题先查这里**：签名、过期、信任这类问题不是小幕的 bug，issue 里问也只能指回这页。

安卓不需要这些：直接装 APK（安装时允许未知来源）。
