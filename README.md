![MediaFlow-Win · Windows 影视与番剧自动整理工具](docs/images/cover.svg)

<p align="center">
  <strong><a href="https://github.com/Lindasama/MediaFlow-Win/releases/download/v1.8.1/MediaFlow-Win-v1.8.1-windows-amd64.zip">下载 v1.8.1 · Windows x64 便携版</a></strong>
 　·　<a href="https://github.com/Lindasama/MediaFlow-Win/releases/tag/v1.8.1">更新说明</a>
 　·　<a href="docs/guide.md">使用指南</a>
 　·　<a href="https://github.com/Lindasama/MediaFlow-Win/issues">反馈问题</a>
</p>

**MediaFlow-Win** 将 qBittorrent 已完成的下载或指定目录里的视频整理到本地磁盘和 NAS。它识别片名、季集与特别篇，复制视频和外挂字幕，生成 Emby 可读取的 NFO、海报和背景图。**下载源保持只读，可以继续做种。**

**v1.8.1** 新增[追番海报墙](#追番海报墙)和 [Emby 路径检查与补发](#emby-路径检查与补发)。登录页、控制台标签页和 Windows 托盘使用同一枚项目图标。

![追番管理中的海报墙、放送日历和收集进度](docs/images/seasons.png)

*截图来自 v1.8.1 控制台。片名、封面、路径、任务和诊断结果均为演示数据。*

## 快速开始

1. **解压运行**　下载 [Windows x64 压缩包](https://github.com/Lindasama/MediaFlow-Win/releases/download/v1.8.1/MediaFlow-Win-v1.8.1-windows-amd64.zip)，解压到下载源和媒体库以外的可写目录，双击 `MediaFlow.exe`。无需另装 Go、数据库或 Web 服务。
2. **打开控制台**　在运行程序的电脑上访问 [http://127.0.0.1:8080/](http://127.0.0.1:8080/)。在「系统设置 → 基础设置 → 目录与扫描」填写下载源和媒体库目录。
3. **选择数据源**　在「元数据与解析」设置首选来源。可切换到「高级设置」调整备用来源。TMDB 需要 API Key，动画也可使用 Bangumi 或 AniList。
4. **先预演一集**　在「仪表盘 → 扫描预览」勾选文件，点击「详细预演」，核对匹配结果、目标路径和预计写入量，再点「所选入队」。

> **升级已有版本**　先关闭旧服务并备份整个程序目录。保留 `config.json`、`data` 目录和原数据库，替换 `MediaFlow.exe` 后启动。较早版本用户请先阅读[存储迁移说明](docs/guide.md#升级到混合存储)。

## 追番海报墙

打开「媒体库 → 追番管理」，按连载目录、缺集、多版本或待处理状态筛选。每张海报都显示收集进度和当前版本。点击海报查看分集路径、复查本季、修复缺失文件或修正绑定。习惯展开查看多季时可切换到列表，浏览器会记住选择。

海报直接读取整理目录中的 `poster.jpg`。缺图时显示片名，打开页面无需连接刮削服务。

## Emby 路径检查与补发

1. 在「系统设置 → Emby」填写服务地址和 API Key，点击「检查连接与路径」。检查不会保存设置或触发扫描。
2. 确认使用的分类显示「可读取」后保存。「未匹配」时核对媒体库路径和映射，「无法读取」时检查 NAS 在线状态和 Emby 运行账户的访问权限。
3. 整理完成后，MediaFlow 会合并同一作品的刷新请求。Emby 接受请求后还需建立索引。几分钟后仍未看到视频，可在「整理历史」对该文件点击「刷新 Emby」，再到「通知中心」查看提交结果。

![Emby 路径检查，展示各个分类的路径和读取状态](docs/images/emby.png)

## 控制台

从仪表盘可以查看传输进度，点击「失败」只看失败任务。「整理任务」集中处理队列、人工确认和排除记录。「媒体库」集中查看追番、版本和体检结果。原有页面书签仍可使用。

![v1.8.1 仪表盘中的入库统计、实时传输、任务概览与整理路径](docs/images/dashboard.png)

![整理任务中的队列、筛选与人工确认入口](docs/images/queue.png)

**核对文件去向**　在「资源中心」查看下载目录、qBittorrent 路径映射和各分类的媒体库根目录。这里读取已保存的设置，打开页面不会触发 NAS 扫描。需要核对具体文件时再运行「扫描预览」。

![资源中心中的目录、获取方式和分类目标](docs/images/sources.png)

**简化日常配置**　首次打开「系统设置」显示基础选项，切换到高级设置可调整自动归档、网络、备份和部署。切换模式保留当前草稿，未修改设置时点击保存不会重载服务。

![基础设置界面的下载目录与本地或 NAS 目标](docs/images/settings.png)

## 常见整理场景

| 使用场景 | 可以怎么做 |
| --- | --- |
| 连载放本地，完结后收进 NAS | 为六个分类单独设置根目录，开启完结归档，先用一集预演目标路径 |
| 不希望特别篇混入正片 | 用文件名正则匹配 OVA、OAD 或 SP，转人工确认，保存前先试算 |
| 同一作品有多个译名或集号错位 | 关联 TMDB、Bangumi 和 AniList 条目，选择标题、简介和图片来源，预演整季重新绑定 |
| 想知道缺集是否正在下载 | 看放送日历和已播集数，按需对照 qBittorrent 当前进度 |
| 传输中途断网，或海报下载失败 | 开启视频断点续传、预留磁盘空间，按需允许先入库再补图 |
| 希望程序长期运行 | 设置定时备份和保留策略，按需要选择 Windows 桌面托盘或服务模式 |

### 分类与规则

在「系统设置 → 高级设置 → 分类与规则」中填入**媒体库根目录**。例如，`Serial` 填 `D:\Media`，连载动画会进入 `D:\Media\Anime\Serial`。将 `WEBrip` 设为 `\\NAS\Video` 后，满足归档条件的番剧会转入 `\\NAS\Video\Anime\WEBrip`。留空的分类沿用默认目标，修改路径不会自动搬迁旧库。

规则按顺序匹配，第一条命中的规则生效。下图中，`夏日航线 OVA.mkv` 会转入人工确认。「试算，不入队」只检查规则，实际文件路径和冲突请在「扫描预览」中核对。

![六个分类的独立根目录，以及将特别篇转入人工确认的规则试算](docs/images/rules.png)

### 追番与下载进度

在「追番管理」复查本季，区分待播集、已播缺集和多版本。点击「对照 qBittorrent」可查看已匹配单集的下载进度与做种状态。此操作只读查询，保留原有下载分类。

完结归档与蓝光洗版可分别开启。完结且正片收齐后，连载版本从 `Serial` 归档到 `WEBrip`。蓝光版存入 `BDrip`，开启洗版后可在「版本管理」查看或恢复暂存的旧版。

![分季详情中的缺集、版本与复查操作](docs/images/season-detail.png)

### Windows 托盘与维护

在部署机打开「系统设置 → 高级设置 → 部署维护」，开启托盘并保存。看到「托盘状态 · 已注册」后，在任务栏或隐藏图标区找到 <img src="internal/deploy/mediaflow.png" width="18" height="18" alt="MediaFlow 青绿色双箭头">，**左键打开控制台，右键打开设置**。需要无人登录运行时可改用 Windows 服务，服务模式没有桌面图标。

![部署与维护中的托盘状态、登录启动、更新检查和偏好迁移](docs/images/deployment.png)

[Windows 部署、旧版升级与恢复](docs/windows.md) · [数据管理白名单](docs/guide.md#数据管理白名单) · [应用备份与还原](docs/guide.md#体检通知和本机备份)

<details>
<summary><strong>排查刮削和图片下载问题</strong></summary>

打开「系统设置 → 高级设置 → 刮削网络」，分别检查接口与海报下载。TMDB、Bangumi 和 AniList 可独立选择默认代理、直连或指定代理。「诊断全部」会使用尚未保存的设置，「对比直连」只影响这次测试。

![三个数据源的代理配置、接口和图片耗时、直连对照](docs/images/network.png)

[分来源代理与连接诊断](docs/guide.md#分来源代理与连接诊断)

</details>

## 常用操作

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

[构建与测试](docs/guide.md#windows-构建) · [HTTP 接口](docs/guide.md#http-接口) · [传输与文件校验](docs/guide.md#本地与-smb-传输) · [SHA-256 校验文件](https://github.com/Lindasama/MediaFlow-Win/releases/download/v1.8.1/MediaFlow-Win-v1.8.1-windows-amd64.zip.sha256)
