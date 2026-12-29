![MediaFlow-Win · Windows 影视与番剧自动整理工具](docs/images/cover.svg)

<p align="center">
  <strong><a href="https://github.com/Lindasama/MediaFlow-Win/releases/download/v1.6.4/MediaFlow-Win-v1.6.4-windows-amd64.zip">下载 Windows x64 便携版</a></strong>
 　·　<a href="https://github.com/Lindasama/MediaFlow-Win/releases/tag/v1.6.4">v1.6.4 更新说明</a>
 　·　<a href="docs/guide.md">使用指南</a>
 　·　<a href="https://github.com/Lindasama/MediaFlow-Win/issues">反馈问题</a>
</p>

**MediaFlow-Win** 把 qBittorrent 已完成的下载或指定目录里的视频整理到本地磁盘或 NAS。程序识别片名和季集，生成 Emby 可读取的 NFO、海报和背景图，再把视频和外挂字幕一起复制到媒体库。**下载源保持只读，可以继续做种。**

![传输监控，展示入库统计、传输进度、速度和任务队列](docs/images/dashboard.png)

*截图来自 v1.6.4 控制台，片名、任务、传输速度和诊断耗时均为演示数据。*

## 快速开始

1. **解压运行**　下载 [Windows x64 压缩包](https://github.com/Lindasama/MediaFlow-Win/releases/download/v1.6.4/MediaFlow-Win-v1.6.4-windows-amd64.zip)，解压到下载源以外的可写目录，双击 `MediaFlow.exe`。无需另装 Go、数据库或 Web 服务。
2. **打开控制台**　在运行程序的电脑上访问 [http://127.0.0.1:8080/](http://127.0.0.1:8080/)。在「系统设置 → 目录与扫描」填写下载源和媒体库目录。
3. **选择数据源**　在「元数据与解析」设置首选和备用来源。TMDB 需要 API Key，动画也可使用 Bangumi 或 AniList。
4. **先预演一集**　在「传输监控 → 扫描预览」勾选文件，点击「详细预演」，核对匹配结果、目标路径和预计写入量，再点「所选入队」。

> **升级已有版本**　先关闭旧服务并备份整个程序目录。保留 `config.json`、`data` 目录和原数据库，替换 `MediaFlow.exe` 后启动。较早版本用户请先阅读[存储迁移说明](docs/guide.md#升级到混合存储)。

## v1.6.4 · 刮削网络

当片名能搜到、海报却下载失败时，打开「系统设置 → 刮削网络」，可以分别查看接口请求和海报下载的结果与耗时。

- TMDB、Bangumi、AniList 可各自选择跟随默认、直连或独立代理，支持 HTTP、HTTPS 和 SOCKS5。
- 「诊断全部」使用尚未保存的设置。「对比直连」只用于本次测试，不会更改日常刮削线路。
- 超时或连接中断默认最多重试 2 次，可设为 0 至 3 次。预演的单次请求总限时仍为 8 秒。

![刮削网络，展示三个来源的代理选择、接口与海报耗时，以及直连对照](docs/images/network.png)

## 追番与媒体库管理

追番页面按季展示收集进度、缺集和多版本。开启完结归档后，连载动画先进入 `Anime\Serial`，确认完结且正片收齐后转入 `Anime\WEBrip`。蓝光版独立存放在 `Anime\BDrip`，可按需开启自动洗版。

![追番管理，展示连载番剧、完结缺集和已归档版本](docs/images/seasons.png)

| 想做什么 | 去哪里操作 |
| --- | --- |
| 下载器和媒体库不在同一台电脑 | [连接 qBittorrent WebUI](docs/guide.md#用-webui-跨电脑自动整理)，把远端路径映射到部署机可读的目录 |
| 番剧有简繁体、别名或特殊集数 | [动漫识别与系列记忆](docs/guide.md#动漫识别与系列记忆)，核对条目、季号和集号偏移 |
| 误删媒体库中的视频或字幕 | [媒体库体检与修复](docs/guide.md#媒体库文件被删除后怎么办)，按原入库清单补回缺失文件 |
| 撤回整季，或重新整理已回滚文件 | [整理历史与回滚](docs/guide.md#控制台与回滚) · [排除管理与重新入队](docs/guide.md#排除管理与重新入队) |
| 让 Emby 及时看到新文件 | [配置 Emby 局部刷新](docs/guide.md#调度与-emby-刷新)，合并短时间内的多次入库通知 |
| 用其他设备访问控制台 | [启用局域网访问](docs/guide.md#局域网和跨电脑部署)并设置管理员密码，仅限可信内网 |

## 构建与集成

使用 Go 1.22 或以上版本。Web 控制台随程序编译，SQLite 使用纯 Go 驱动。在项目根目录打开 PowerShell 运行以下命令。

```powershell
$env:GOOS = "windows"
$env:GOARCH = "amd64"
$env:CGO_ENABLED = "0"
go build -trimpath -ldflags="-s -w -H windowsgui" -o MediaFlow.exe ./cmd
```

[构建与测试](docs/guide.md#windows-构建) · [HTTP 接口](docs/guide.md#http-接口) · [传输与文件校验](docs/guide.md#本地与-smb-传输) · [SHA-256 校验文件](https://github.com/Lindasama/MediaFlow-Win/releases/download/v1.6.4/MediaFlow-Win-v1.6.4-windows-amd64.zip.sha256)
