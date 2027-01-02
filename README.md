![RinSort · 凛序，Windows 影视文件重命名与目录整理工具](docs/images/cover.png)

<p align="center">
  <strong><a href="https://github.com/Lindasama/RinSort/releases/download/v1.8.5/RinSort-v1.8.5-windows-amd64.zip">下载 v1.8.5 · Windows x64 便携版</a></strong>
 　·　<a href="https://github.com/Lindasama/RinSort/releases/tag/v1.8.5">更新说明</a>
 　·　<a href="#第一次整理">快速开始</a>
 　·　<a href="docs/windows.md#从-mediaflow-win-更名升级">从旧版升级</a>
 　·　<a href="docs/guide.md">使用指南</a>
 　·　<a href="https://github.com/Lindasama/RinSort/issues">反馈问题</a>
</p>

**RinSort · 凛序**（原 MediaFlow-Win）把下载目录里的电影、电视剧和动画，按作品、年份和季集整理到本地磁盘或 NAS。它只读取下载源，在媒体库里创建规范命名的副本，原文件可以继续做种。

## 整理一集动画

假设 qBittorrent 刚下完 `[Aster] 银河列车 S01E09 [1080p][BDRip][HEVC].mkv`，旁边还有同名字幕。匹配到作品和集名后，媒体库里会得到这样的目录。

```text
D:\Media\Anime\BDrip\
└── 银河列车 (2025)\
    ├── poster.jpg
    ├── fanart.jpg
    ├── tvshow.nfo
    └── Season 01\
        ├── 银河列车 - S01E09 - 漫长的黎明.mkv
        ├── 银河列车 - S01E09 - 漫长的黎明.ass
        └── 银河列车 - S01E09.nfo
```

在「详细预演」里能先看到匹配依据、目标路径、字幕数量和预计写入量。遇到同名冲突、集数歧义或无法确认的特别篇，可以先核对，再决定是否入库。

如果 Emby 已写入或更新了作品元数据，新增视频时 RinSort 会核对作品 NFO 中的来源和 ID。核对通过后，预演会列出将保留的外部文件。新下载的海报保留原图比例，网页显示时等比铺满卡片。

![仪表盘展示文件复制进度、任务队列和当前整理路径](docs/images/dashboard.png)

## 第一次整理

> 已在使用 MediaFlow-Win 的用户请手动下载这次更新，先阅读[更名升级说明](docs/windows.md#从-mediaflow-win-更名升级)。[下载 SHA-256 校验文件](https://github.com/Lindasama/RinSort/releases/download/v1.8.5/RinSort-v1.8.5-windows-amd64.zip.sha256)

1. 下载 Releases 中的 Windows x64 便携包，解压到下载源和媒体库以外的可写文件夹。双击 `RinSort.exe`，打开 [本机控制台](http://127.0.0.1:8080/)。无需另装数据库或 Web 服务。
2. 打开「系统设置 → 目录与扫描」，设置下载源和整理目标。建议先用只放一集视频的测试目录。NAS 请填 `\\NAS\Media` 这样的共享路径。
3. 在「元数据与解析」选择 TMDB、Bangumi 或 AniList。使用 TMDB 需要 API Key。保存设置后，在「仪表盘 → 扫描预览」勾选视频，点击「详细预演」，核对后点「所选入队」。
4. 如果连接了 Emby，先到「系统设置 → Emby」检查连接与路径。入库后程序合并短时间内的局部刷新请求。漏刷的文件可在「整理历史」里单独补发。

> **只想手动选片？** 目录模式会定时扫描，未勾选的文件也可能被自动发现。使用 qBittorrent 时，选择「WebUI · 手动预览后入队」可以只提交选中的视频。

### 下载器在另一台电脑

RinSort 可以直接向 qBittorrent WebUI 查询已完成且勾选的文件。WebUI 提供任务清单，运行 RinSort 的账户还需要能读取这些文件。

例如下载器把文件保存到 `/downloads/Anime`，Windows 通过 `\\NAS\Downloads\Anime` 访问同一个目录。将 `\\NAS\Downloads` 加到下载源，再把远端的 `/downloads` 映射到该共享目录。先试算映射并手动预演，确认无误后再启用自动获取。ani-rss 下发的无分类任务也可以接收。

[跨电脑配置步骤](docs/guide.md#用-webui-跨电脑自动整理) · [本机下载完成通知](docs/guide.md#启动与接入) · [多路径映射](docs/guide.md#多路径映射和增量同步)

## 媒体库放在哪里

默认按以下结构分类。六类目标可以分别指定根目录，例如连载写入本地 SSD，完结后归档到 NAS。更改目标不会自动搬迁已经入库的文件。

| 内容 | 默认目录 | 整理条件 |
| --- | --- | --- |
| 连载动画 | `Anime\Serial` | 非蓝光连载正片优先放在这里 |
| 完结动画 | `Anime\WEBrip` | 开启自动归档后，确认本季完结并收齐正片才从 Serial 转入 |
| 蓝光动画 | `Anime\BDrip` | 蓝光片源优先，可单独开启自动洗版 |
| 动画电影 | `AMovies` | 可与普通电影合并到 Movies |
| 电影 | `Movies` | 按片名、年份和分辨率命名 |
| 电视剧 | `Episodes` | 按剧名、年份和季号分目录 |

**完结自动归档和蓝光自动洗版默认关闭。** 可以在「分类与规则」里按文件名、qB 分类和大小设置例外。自动洗版暂存旧版，能在「版本管理」里恢复或选择双版共存。

## 追番与维护

### 首页放送日历

仪表盘按北京时间展示未来七天的放送计划。日历只列出已有正片入库到 `Anime\Serial`、仍在连载或暂时休播的番剧。点击倒计时可跳到下一集，点击番剧卡片可查看分集排期、来源和下载进度。

![首页放送日历展示下一集倒计时、下载进度与预计到达时间](docs/images/calendar.png)

**什么时候能看到资源？** 开启 qBittorrent WebUI 后，同一季、同一发布组有至少 3 集有效记录时，RinSort 会根据以往的放送时间和任务加入下载器的时间估算资源何时到达。批量补番中延迟超过 36 小时的记录会被排除。样本不足时，仍可查看放送排期。

[手机版日历](docs/images/calendar-mobile.png) · [排期来源与预测条件](docs/guide.md#追番管理)

### 追番管理

「媒体库 → 追番管理」把已入库的动画按季展示。海报来自本地媒体库，点开可以看缺集、重复版本和归档条件。点击「对照 qBittorrent」可以区分正在下载的集数和需要补找的集数。

![追番管理中的放送日历、海报与收集进度](docs/images/seasons.png)

### 图片质量与旧库升级

打开「系统设置 → 元数据与解析」，可以选择 TMDB 的海报和背景图质量。下表是请求的宽度，实际尺寸取决于来源。Bangumi、AniList 使用各自提供的图片。

| 画质 | 海报宽度 | 背景图宽度 |
| --- | --- | --- |
| 节省空间 | 342 px | 780 px |
| 标准 | 500 px | 1280 px |
| 高清 | 780 px | 1280 px |
| 原画（默认） | 原始宽度 | 原始宽度 |

海报优先选中文，其次是日文和英文。同语言优先选分辨率较高的图。背景优先选无字图。原画超出单张 16 MiB、单边 8192 像素或总计 1600 万像素的限制，或服务器返回 404 时，主图和季度海报会尝试较小尺寸。保留原图比例，网页显示时才铺满卡片。

默认同时尝试下载 PNG 徽标、季度海报和分集剧照，可关闭。缺少附图不妨碍入库。新生成的 NFO 会按来源提供的信息补充评分、票数、制作公司和国家或地区。分集使用自己的评分和票数。

修改设置不会立即重写旧库。打开「媒体库 → 媒体库体检 → 开始体检」，在「图片清晰度」中逐条预览，再确认升级。原画档以海报 1000 px、背景图 1920 px、分集剧照 1280 px 为参考宽度。低于参考宽度的图片也可能已经是来源能提供的最大版本。

升级只替换清单可核验、宽高均不缩小且至少一边增加的图片。共享图片只列一次。此操作保留视频、NFO 和外部图片，也不会为旧库补建从未登记过的附图。

### 常见问题

| 遇到的问题 | 处理方式 |
| --- | --- |
| 同一部番有多个译名，或整季集号错位 | [关联不同来源的条目、记录别名、预演整季重新绑定](docs/guide.md#动漫识别与系列记忆) |
| NAS 连接中断 | [启用断点续传，重试时核对已写入的内容](docs/guide.md#本地与-smb-传输) |
| 入库后误删了视频或字幕 | [运行媒体库体检，按原入库清单补回缺失文件](docs/guide.md#媒体库文件被删除后怎么办) |
| 想撤回整理结果，再重新入库 | [核对回滚范围](docs/guide.md#控制台与回滚)，再到[排除管理](docs/guide.md#排除管理与重新入队)取消排除 |
| 其他设备需要访问控制台 | [设置管理员密码和局域网访问](docs/guide.md#局域网和跨电脑部署)，按需配置数据管理白名单 |
| Emby 里找不到新视频 | [检查媒体库路径、查看刷新结果、补发请求](docs/guide.md#调度与-emby-刷新) |

<details>
<summary>展开查看更多控制台截图</summary>

### 登录页

![深夜工作室登录页](docs/images/login.png)

[手机登录页](docs/images/login-mobile.png) · [手机仪表盘](docs/images/mobile.png)

### 下载源与目标目录

![资源中心中的下载源、远端映射和分类目标](docs/images/sources.png)

### 整理任务

![任务队列和筛选条件](docs/images/queue.png)

### 更多页面

[基础设置](docs/images/settings.png) · [单季详情](docs/images/season-detail.png) · [规则试算](docs/images/rules.png) · [Emby 路径检查](docs/images/emby.png) · [网络诊断](docs/images/network.png) · [部署维护](docs/images/deployment.png)

</details>

*截图中的片名、海报、路径、任务和诊断结果均为演示数据。*

## 升级与备份

从 MediaFlow-Win 升级时，请先停服并备份整个程序目录，保留 `config.json`、`data` 和原数据库。已有 qBittorrent 通知、Windows 服务或登录启动项的用户可以继续使用 `MediaFlow.exe` 文件名，详见[更名升级步骤](docs/windows.md#从-mediaflow-win-更名升级)。

程序配置和数据库保存在 EXE 旁。应用备份包含连接凭据与入库记录，媒体文件需要单独备份。不要将配置、数据库、备份或包含密钥的截图上传到公开仓库。

## 从源码构建

在项目根目录使用 PowerShell 和 Go 1.22 或更高版本。控制台、图片及 SQLite 驱动随程序一起编译，构建不依赖 Node.js。

```powershell
$env:GOOS = "windows"
$env:GOARCH = "amd64"
$env:CGO_ENABLED = "0"
go vet ./...
go test ./...
go build -trimpath -ldflags="-s -w -H windowsgui" -o RinSort.exe ./cmd
```

[Windows 部署](docs/windows.md) · [前端测试与打包](docs/guide.md#windows-构建) · [HTTP 接口](docs/guide.md#http-接口) · [第三方声明](docs/THIRD-PARTY-NOTICES.txt)
