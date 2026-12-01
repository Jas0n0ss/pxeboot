# Pxeboot

[![ci](https://github.com/jas0n0ss/pxeboot/actions/workflows/ci.yml/badge.svg)](https://github.com/jas0n0ss/pxeboot/actions/workflows/ci.yml)
[![release](https://github.com/jas0n0ss/pxeboot/actions/workflows/release.yml/badge.svg)](https://github.com/jas0n0ss/pxeboot/releases)
[![docker](https://github.com/jas0n0ss/pxeboot/actions/workflows/docker.yml/badge.svg)](https://github.com/jas0n0ss/pxeboot/pkgs/container/pxeboot)
[![license](https://img.shields.io/badge/license-MIT-22d3ee.svg)](LICENSE)

自托管、跨平台的现代 PXE 引导控制平面。一个二进制里包含 **ProxyDHCP + TFTP + HTTP 菜单 + 资产服务 + 实时控制台**，不用改现有网络的 DHCP，插上网线按 F12 就能进菜单。

- 三个平台的原生二进制：Linux / macOS / Windows
- Docker（Linux host network）
- 内置 iPXE 引导文件与 8 个开箱条目（Ubuntu / Debian / Alpine / Rocky / Fedora / Windows / 本地磁盘 / iPXE shell）
- 实时会话追踪（SSE 推送到控制台）

> 控制台支持 **English / 中文** 实时切换（顶栏 EN / 中文，记住选择，也支持 `?lang=zh` 直达）。

> 当前状态：M0 可运行版本。完整设计见 [DESIGN.md](DESIGN.md)，架构图见 [docs/pxeboot-architecture.html](docs/pxeboot-architecture.html)，视觉规范见 [docs/design-system.md](docs/design-system.md)，交给新 agent 继续开发的上下文见 [docs/PROJECT-PROMPT.md](docs/PROJECT-PROMPT.md)。

## 安装

**下载二进制（推荐）**：到 [Releases](https://github.com/jas0n0ss/pxeboot/releases) 取对应平台归档（`linux/amd64`、`linux/arm64`、`darwin/arm64`、`darwin/amd64`、`windows/amd64`、`windows/arm64`），解压即用，归档里带 `pxeboot.yaml` 示例、systemd unit 与 launchd plist。

```bash
curl -fsSL https://github.com/jas0n0ss/pxeboot/releases/latest/download/pxeboot_$(curl -s https://api.github.com/repos/jas0n0ss/pxeboot/releases/latest | grep -o '"tag_name": "v[^"]*"' | cut -d'"' -f4 | tr -d v)_linux_amd64.tar.gz | tar xz
sudo ./pxeboot serve
```

**容器（Linux）**：镜像同时提供 `linux/amd64` 与 `linux/arm64`，发布到 GitHub Packages（GHCR）。

```bash
docker pull ghcr.io/jas0n0ss/pxeboot:latest
docker run --rm --network host -v $PWD/data:/data/data -v $PWD/assets:/data/assets ghcr.io/jas0n0ss/pxeboot:latest   serve --http :8080 --tftp-port 69 --dhcp-mode proxy
```

DHCP 广播过不了 Docker bridge，必须是 `--network host`；macOS / Windows 上的 Docker Desktop 没有 host broadcast，请直接用原生二进制。

**源码**：`make fetch && make build`（见下文）。

## 60 秒跑起来

```bash
# 1. 编译（首次需要下载 3MB 的 iPXE 引导文件）
make fetch
make build

# 2. 以 root 启动，绑定 67/69（DHCP / TFTP 是特权端口）
sudo ./bin/pxeboot serve

# macOS 上如果只想先看界面（不接管 DHCP）
./bin/pxeboot serve --dhcp-mode off --http :8080
```

打开 <http://localhost:8080> 就是控制台，`/api/status` 是状态接口。首次启动会顺手探测各大镜像站，几秒后菜单里就有最新版本。

首次启动时它会：

1. 选中第一块活跃的 IPv4 网卡，打印 `http://<ip>:8080`；
2. 监听 `:67`（ProxyDHCP）、`:69`（TFTP）、`:8080`（HTTP）；
3. 生成 iPXE 菜单，等待客户端。

## 客户端怎么引导

1. 目标机器 BIOS/UEFI 里开启网卡 PXE；
2. 与 Pxeboot 同一二层网络，选择 "Network Boot / PXE IPv4"；
3. 固件 DHCP → 我们只回 `siaddr + bootfile`，不动地址池；
4. 下载 `ipxe.efi`（UEFI）或 `undionly.kpxe`（BIOS）；
5. iPXE 拉取 `autoexec.ipxe` → `http://<ip>:8080/boot/menu.ipxe`；
6. 选条目，内核 / initrd / ISO / WIM 全部走 HTTP。

Secure Boot 打开时，固件会拒绝未签名的 iPXE。两种解法：固件里临时关掉 Secure Boot；或在配置里打开 `secure_boot: true`，此时会先下发签名过的 `shimx64.efi`，shim 再通过 TFTP 里的 `grubx64.efi`（实际指向内置的 `ipxe-sb.efi`）拉起 iPXE。ARM64 走 `ipxe-arm64-sb.efi`。

## 引导目录（自动联网发现）

菜单里的 Linux 条目不是写死的清单，而是启动时向各大发行版官方镜像站探测出来的：

| 发行版 | 覆盖通道 | 引导方式 |
|---|---|---|
| Ubuntu | LTS 优先（26.04 / 24.04 / 26.10 …） | netboot 内核 + initrd |
| Debian | stable / oldstable（Trixie / Bookworm） | netboot installer |
| Fedora | 45 / 44 / 43 | Anaconda pxeboot + `inst.repo` |
| Rocky Linux | 10 / 9 / 8 | BaseOS + AppStream |
| AlmaLinux | 10 / 9 / 8 | BaseOS + AppStream |
| CentOS Stream | 10 / 9 | BaseOS + AppStream |
| openSUSE Leap | 16.1 / 16.0 / 15.6 | `loader/linux` + `install=` |
| Alpine | 3.25 / 3.24 / 3.23 | netboot + `modloop` |
| Kali | Rolling | Debian installer netboot |

每次探测都做两件事：解析官方目录拿到版本号，再对生成的 kernel/ISO 地址发一次 `Range: bytes=0-0` 请求，**只有真的能下载才进菜单**。所以镜像站改路径、版本归档，都不会让菜单出现死条目——探测失败的版本会被记进 `skipped`。

```bash
./bin/pxeboot catalog refresh     # 立即探测，写 data/catalog.json
./bin/pxeboot catalog list        # 查看上次结果（含失败/跳过原因）
curl -X POST localhost:8080/api/catalog/refresh   # 控制台里点 "refresh catalog" 走的是同一个端点
```

刷新策略在配置里：

```yaml
catalog_versions: 3    # 每个发行版保留几个版本
catalog_refresh: 6h    # 后台重新探测的间隔
catalog_offline: false # true = 完全不联网，只用内置回退条目
```

`data/catalog.json` 是缓存，菜单每次请求都读它——探测过程不阻塞引导。没有网络时自动退回 5 条内置条目（Ubuntu 24.04、Debian 12、Fedora 43、Rocky 9、Alpine 3.20）。

### Windows：唯一需要本地 ISO 的系统

微软不发布可直接 PXE 引导的 WinPE 文件，任何"一键联网引导 Windows 11"的说法都是把 ISO 下载藏起来了而已。所以 Windows 走导入：

```bash
./bin/pxeboot import windows --iso ~/Downloads/Win11_24H2.iso --slug windows-11
```

它用系统自带的 `bsdtar`（macOS 的 `tar` 就是；Linux 装 `libarchive-tools`；Windows 10+ 的 `tar.exe` 就是 bsdtar）从 ISO 里切出 `bootmgr`、`boot/bcd`、`boot/boot.sdi`、`sources/boot.wim` 四个文件，落到 `assets/windows/windows-11/`，确认大小无误后把条目标为 enabled 就能 wimboot 引导。ISO 只需下载一次，之后不依赖网络。

`windows-10`、`windows-server-2025` 两条模板同理，换 `--slug` 即可。

ISO 从哪来？`pxeboot source windows` 会按你配置的源顺序列出候选，不用自己去翻页面：

```
== massgrave.dev (363 links, download opens in a browser)
OS           VERSION   EDITION          LANG   SIZE
Windows 11   26H2      Consumer         en-us
Windows 11   26H2      Business         en-us
Windows 11   26H1      Consumer         en-us
Windows LTSC 2024      Enterprise LTSC  en-us
Windows Server 2025    Server           en-us
...

== uupdump.net (needs ISO assembly)
2026-11-20  28000.3620  Windows 11, version 26H1 (28000.3620), 95 files
```

#### 开机前的媒体检查：本地上传 或 联网获取

控制台不再假设 ISO 已经就位。`GET /api/windows` 对每条 Windows 条目逐个 `stat` 四个 wimboot 文件，缺哪个就列出来，`ready=false`：

- **Upload from this machine**（默认路径）：选本地 ISO，浏览器 `POST /api/windows/upload?slug=windows-11` 流式落盘到 `data/uploads/`，后台 goroutine 调 `winimport.Run` 切出四个文件，界面显示上传进度与切片状态；成功后条目自动 enabled 并立即出现在 iPXE 菜单。
- **Get from the internet**：按你配置的 Windows 源链顺序，逐源给出可做的事——`direct` 的源由服务器直接下载（`POST /api/windows/fetch`），`metadata` 的源跳到 Image sources 浏览候选，`manual` / `assemble` 的源给外链，不假装能代下。

两条路径都写同一个 `winimport.Run`，CLI 与控制台不会出现两套切片逻辑。菜单侧还有一层兜底：`availableEntries()` 会把媒体缺失的 `wim` 条目过滤掉，客户端不会在菜单里选到一个必然失败的项。

两个源各自的限制是硬的，不是实现偷懒：massgrave 的短链落在 `zerofs.link`，下载前有 Cloudflare Turnstile 人机验证，没有浏览器就过不去；uupdump 给的是微软 CDN 上的 95 个 UUP 分片，得先组装成 ISO 才能 wimboot。所以两者都标注为**非直连**能力，控制台里显示为 `manual` / `assemble`，不会伪装成一条能直接 `sanboot` 的条目。

### 一次性引导：给一台机器排队，装完自动回硬盘

普通 PXE 菜单是"谁点谁走"，机房装机要的是"这一台下次必须进安装器，之后别再进"。做法是把意图钉在 MAC 上：

```bash
curl -X POST http://SERVER:8080/api/hosts \
  -H 'Content-Type: application/json' \
  -d '{"mac":"aa:bb:cc:00:00:02","slug":"windows-11","note":"reinstall","ttl_seconds":0}'
```

菜单脚本的第一跳是 `chain .../boot/host.ipxe?mac=${mac:hexhyp}`。命中钉子的机器被直接 chain 到目标条目，钉子随即销毁；没命中的客户端 `exit 1`，回到正常菜单。`ttl_seconds: 0` 表示"用到为止"，也可以设成 60 / 1440 / 10080 分钟自动过期。队列写在 `data/hosts.json`，服务重启不丢。

控制台上 Sessions 每行有 `pin next boot`，Operations 页有队列和移除入口。

### 维护模式与安装进度

维护模式只影响"新来的"客户端：菜单返回 `echo maintenance` + `exit`，固件顺着启动顺序落到本地盘，已经在传的内核/ISO 不受影响。Operations 页的开关写入审计。

装 Windows 时最想知道的是"到底装到哪一步了"。WinPE 里带 PowerShell，一行就能上报：

```powershell
Invoke-RestMethod -Method Post -Uri 'http://SERVER:8080/api/progress' -ContentType 'application/json' `
  -Body (@{mac=$env:PXE_MAC; stage='imaging'; percent=40; detail='applying image'} | ConvertTo-Json)
```

这个端点不需要登录（WinPE 没有凭据），只写会话与事件，不触发任何动作。

### 没有 netboot 内核的发行版：走 ISO 直映（sanboot）

上表只覆盖了提供 PXE 内核树的发行版。Arch、Mint、Manjaro、Deepin、UOS、openEuler、TrueNAS、Proxmox、ShredOS 这些只发布整盘 ISO，没有 `vmlinuz + initrd`。它们由第二个发现源补上：`https://os.404x.io/data/iso.json`（站点自己的目录数据，163KB，字段含产品、版本、文件、校验和、多镜像地址）。

接入方式不改菜单协议——直接把 `sanboot <iso url>` 交给 iPXE，固件用 HTTP range 流式读盘，不需要先把 5GB 落到本地：

```yaml
iso_catalog: true          # 关掉就只保留 kernel 类条目
iso_mirror: official       # 也可写 tuna / ustc / aliyun，官方不通时自动降级
iso_index_url: "https://os.404x.io/data/iso.json"
```

生成规则（`internal/osindex`）：

- URL = `sources[mirror][file.tree]` + `file.path`，镜像不可用就按 `official → 版本自带 mirrors` 顺序降级，并把实际用的镜像记进描述。
- 只收 `x86_64` 且文件名真的以 `.iso` 结尾的产物——`.img`、`.exe`、被 zip 包住的 ISO（如 memtest86+）无法被 `sanboot` 直接引导，宁可不出条目。
- 同一产品优先 `Server` 版，其次第一个桌面/安装版；每个产品只出一条（`catalog_versions` 不作用于 ISO）。
- 已有内核条目的 9 家（Ubuntu、Debian、Fedora、openSUSE、Alpine、Rocky、Alma、CentOS Stream、Kali）**不再生成 ISO 副本**，内核路径启动更快、参数更全。
- 每条同样跑 `Range: bytes=0-0` 探测，失败就换下一个版本（所以 UOS 25 的直链 302 到内网 CDN 时会自动回退到 20）。

实测一次刷新产出 11 条 ISO 条目（`pxeboot catalog list` 里显示为 `iso-index` 家族）：

| 分类 | 条目 |
|---|---|
| ISO · Linux | Arch 2026.11.01、Linux Mint 22.3 Cinnamon、Manjaro 26.1.0 KDE、Deepin 25.3、UOS V20 Pro 1070、openEuler 26.09 DVD、TrueNAS 25.10.8 |
| ISO · Tools | Proxmox VE 9.3 Installer、ShredOS 0.43.1、SystemRescue 13.03、Hiren's BootCD PE 1.0.8 |

索引里剩下这些**故意不收**：RHEL（`files` 为空，需 Red Hat 账号）、fnOS / GParted / Clonezilla（索引里没有直链）、Windows 与 SQL Server（需厂商登录，见下一节）、Rufus / Etcher / Ventoy / rpi-imager（宿主侧 `.exe`，不是镜像）、virtio-win / iPXE / netboot.xyz（驱动或引导器，不是可引导 OS）。菜单总条目从 23 条增加到 34 条，仍然一屏内可翻完。

## 镜像源：Windows 与 Linux 分开选

同一个"下载源"对两类镜像的能力完全不同，所以链是分开的，默认值不对称：

```yaml
image_sources:
  linux:   [official, os-index]              # 先发行版官方内核，再 404x ISO
  windows: [os-index, massgrave, uupdump]    # 先索引，再人工目录，最后组装
```

| 源 | 能力 | 对 Linux | 对 Windows |
|---|---|---|---|
| `official` | direct | 9 个家族的 netboot 内核 + initrd | — |
| `os-index` | direct | 整盘 ISO，sanboot 直连 | 只有产品与版本元数据，无下载地址 |
| `massgrave` | manual | — | 363 条官方 ISO 链接，下载需浏览器过 Turnstile |
| `uupdump` | assemble | — | 零售版 build 与微软 CDN 分片，需组装 ISO |

"能力"决定控制台怎么显示：`direct` 的源可以立刻进菜单，`manual` / `assemble` 只能给你候选清单和下一步动作。混在一起假装都能自动，只会让人踩空。

切换方式是运行时保存，不改 YAML、不用重启：

```bash
./bin/pxeboot source list                       # 当前链 + 每个源能干什么
./bin/pxeboot source test                       # 联网探测四个源
./bin/pxeboot source set windows massgrave os-index uupdump   # 把 massgrave 提到首选
./bin/pxeboot source set linux os-index official               # 反过来优先整盘 ISO
./bin/pxeboot source windows                    # 按当前链列 Windows 候选
```

控制台的左栏按用途分组，不再是四个只有图标的窄列：**Monitor**（Dashboard / Sessions）、**Content**（Boot library / Image sources）、**System**（Alerts / Setup），每项都有文字标签，当前项高亮左侧竖条，Alerts 带 blocking 计数徽章，窗口窄于 1000px 时收成图标列——不再有悬浮 tooltip 压在内容区上。

控制台的 **Image sources** 是一个独立视图，内容按「源 → 平台 → 版本」逐层展开，不平铺：

1. 顶部两条链一眼看完当前顺序；
2. 四个源各占一行：能力标签、探测结果、`linux #1` / `windows #2` 位置按钮；
3. 点某一行进入该源的镜像清单——第一层按平台分（`Linux 49` / `Tools 27` / `Windows 6`），第二层按产品、语言或版本分支分（massgrave 是语言，os-index 是产品），第三层才是具体条目，带 `download` / `open source` 或 `metadata only`。

网络请求也是分级的：首屏只读选择（不联网），点 `probe sources` 才探测四个上游；候选清单按源单独拉取并缓存两分钟。所以打开控制台是毫秒级，只有你真的要看某个源时才付探测成本。

深链可以直接跳到某一层：`#images=massgrave`、`#images=os-index`、`#library=kernel/Ubuntu`、`#library=windows`，以及直接打开某条 Windows 媒体面板的 `#win=windows-11`。同一套层级也用在 **Boot library**：先选 `Linux netboot` / `ISO netboot` / `Windows` / `Tools`，再选家族，最后才是条目卡片——39 条条目不会一次性糊满屏幕。

保存位置是 `data/sources.json`，读取顺序为：该文件 → `pxeboot.yaml` 的 `image_sources` → 内置默认。所以删掉这个文件就回到默认链；也意味着 CLI、控制台、配置文件三处不会互相打架。

降级是自动的：某个源探测失败只会在面板上变红（`down`），不会让整条链失效。Linux 侧如果 `official` 拿不到内核，`os-index` 的 ISO 条目照样可用；Windows 侧如果索引仍只有元数据，就继续往下问 massgrave 和 uupdump。

`massgrave` 抓的是 4 个目录页（`windows_11_links`、`windows_10_links`、`windows_ltsc_links`、`windows-server-links`），页面里的 `href` 没有引号，解析器按 `Language | Arch | Link` 三列取值，再从文件名反推版本与版本分支——`26H2` 认 `version_`，`LTSC 2024` 认 `_ltsc_`，`Server 2025` 认 `_server_`。只留 `x64` 且以 `.iso` 结尾的行，`.iso.zip` 之类进不来。

## 平台部署矩阵

| 平台 | 形态 | 二层广播可用 | 注意 |
|---|---|---|---|
| Linux (x86-64 / arm64) | 原生二进制、systemd、Docker | 有线网卡可用 | `host` 网络、`cap_net_bind_service` 或 root |
| macOS (Apple Silicon / Intel) | 原生二进制、launchd | **仅 USB / Thunderbolt 有线网卡** | Wi-Fi 一般收不到 PXE 广播；需放行本地网络权限 |
| Windows (x86-64) | 原生 exe、NSSM / 计划任务 | 有线网卡可用 | 管理员运行；防火墙需放行 67/69/8080 |
| 任何平台 + 独立路由器 | 不接管 DHCP，只做菜单 | 不适用 | `dhcp_mode: off`，路由器 PXE 指向本机 |

开源版本的 netboot.xyz 依赖 Docker + 主机网络，没有 Windows 原生形态；Pxeboot 的差别在于三平台都是同一个单二进制，Docker 只是其中一种分发方式。

## 权限

| 平台 | 命令 | 说明 |
|---|---|---|
| Linux | `sudo ./pxeboot serve` | 或 `sudo setcap 'cap_net_bind_service=+ep' ./pxeboot` |
| macOS | `sudo ./pxeboot serve` | 首次需在防火墙弹窗里允许；无线网卡不承载 PXE |
| Windows | 管理员 PowerShell 运行 `pxeboot.exe serve` | 自动放行入站规则待 M1 |

macOS 常驻（LaunchDaemon，需 root 才能绑 67/69）：

```bash
sudo mkdir -p /usr/local/var/pxeboot /usr/local/etc/pxeboot /usr/local/var/log
sudo cp bin/pxeboot /usr/local/bin/
sudo cp configs/pxeboot.yaml /usr/local/etc/pxeboot/
sudo cp deploy/launchd/com.pxeboot.server.plist /Library/LaunchDaemons/
sudo launchctl load -w /Library/LaunchDaemons/com.pxeboot.server.plist
```

Linux 常驻：

```bash
sudo cp bin/pxeboot /usr/local/bin/
sudo cp deploy/systemd/pxeboot.service /etc/systemd/system/
sudo systemctl enable --now pxeboot
```

开发时不想用 root：`--dhcp-mode off --http :8080 --tftp-port 1069`。

## Docker（仅 Linux）

```bash
docker compose up -d --build
```

**必须 `network_mode: host`**：DHCP 是二层广播，bridge 网络收不到。Docker Desktop（macOS / Windows）不提供 host 广播，这两个平台请用原生二进制。

## 配置

`configs/pxeboot.yaml`，所有键都可省略：

```yaml
title: Pxeboot
http_addr: ":8080"
dhcp_mode: proxy      # proxy | off
dhcp_port: 67
tftp_port: 69
server_ip: ""         # 留空自动探测
assets_dir: assets
menu_timeout: 10
default_entry: ubuntu-24.04
entries: []           # 自定义条目，按 slug 覆盖内置
```

自定义条目示例（本地镜像，适合离线环境）：

```yaml
entries:
  - slug: debian-local
    name: Debian 12 (local mirror)
    description: 内网镜像，不依赖公网
    category: Linux
    os_family: linux
    boot_type: kernel
    arch: x64
    kernel: /assets/debian/linux
    initrd: ["/assets/debian/initrd.gz"]
    cmdline: ""
    sort: 25
```

`/assets/...` 会被展开成 `http://<server>/assets/...`，文件放在 `assets/` 目录即可。

支持的 `boot_type`：

| 类型 | 字段 | 用途 |
|---|---|---|
| `kernel` | `kernel` / `initrd` / `cmdline` | Linux 安装器、Live 镜像 |
| `iso` | `iso` / `iso_mode`（`sanboot` 或 `memdisk`） | 完整 ISO |
| `wim` | `wim.bootmgr` / `bcd` / `boot_sdi` / `boot_wim` | Windows WinPE |
| `chain` | `chain` | 链式加载其它 iPXE / EFI |
| `disk` | — | 交还本机磁盘 |
| `script` | `script` | 原始 iPXE 脚本 |

## 已实现 / 未实现

已实现：

- ProxyDHCP（按 opt93 分架构下发 bootfile，option 43 子选项）
- 四类固件全覆盖：BIOS（`undionly.kpxe`）、UEFI IA32、UEFI x64、UEFI ARM64
- Secure Boot：`secure_boot: true` 时下发 `shimx64.efi` / `ipxe-arm64-sb.efi`，TFTP 自动把 shim 要找的 `grubx64.efi` 映射到内置 iPXE
- TFTP 只服务引导文件，其余全走 HTTP
- 动态 iPXE 菜单（分类分组、超时默认项、失败回退）
- 资产目录 HTTP 分发（Range 由 `http.FileServer` 保证）
- 内嵌控制台：五个视图（Dashboard / Sessions / Boot library / Image sources / Operations），分 Monitor / Content / System 三组导航，SSE 事件流，层级化浏览（源 → 平台 → 版本，库 → 平台 → 家族 → 条目）；Sessions 支持过滤 / CSV / 行内置顶，Boot library 支持全局搜索与 iPXE 脚本预览，Image sources 每源可测时延，`⌘K` 直达任意视图或条目
- 一次性引导（one-shot）：按 MAC 把"下次启动进哪个条目"排队，菜单首跳 `/boot/host.ipxe` 命中即消费，装完自动回到硬盘；队列落盘，重启不丢
- 维护模式：一键让菜单回 "fall back to next boot device"，不打断正在传输的会话，进程继续监听
- 安装进度回传：`POST /api/progress` 无需凭据，WinPE 里一行 PowerShell 上报 stage / percent，Sessions 行内直接显示
- 审计与控制台鉴权：可选账号登录（HMAC 签名 cookie、SameSite、写操作校验 Origin），所有重启 / 置顶 / 上传 / 维护动作落到 `data/audit.jsonl` 并在 Operations 页可见
- 控制台内的服务控制：Restart / Stop 由页面直接下达，restart 会拉起同参数的新进程并让页面自行重连，Stop 二次确认后优雅退出；页面会标出进程是否被 systemd / launchd / Docker 托管
- Windows 安装媒体检查：逐条 stat 四个 wimboot 文件，缺失时提供「本地上传 ISO」与「按源链联网获取」两条路径；缺失条目不会下发到 iPXE 菜单
- 引导目录自动发现：9 个 netboot 家族 + os.404x.io ISO 索引（11 条 sanboot 条目）、版本与可下载性双重校验、6 小时后台刷新、离线回退
- 镜像源链：Linux（official → os-index）与 Windows（os-index → massgrave → uupdump）分开排序，能力分级 direct/manual/assemble，CLI 与控制台可随时切换并持久化
- `pxeboot import windows`：从 Windows ISO 切出 wimboot 所需的四个文件
- `pxeboot doctor`：网卡、权限、端口占用体检
- `pxeboot dhcp-probe`：广播 DISCOVER，报告这个网段上到底有几个 DHCP 服务器（proxy 模式的前置检查）
- `pxeboot test-boot`：检查 QEMU / OVMF 是否就位，并打印带桥接的真实 PXE 测试命令（不假装 user-mode 能测通）
- 五目标交叉编译（linux/darwin × amd64/arm64、windows/amd64）、Dockerfile、systemd、launchd、Makefile
- 单元测试覆盖菜单渲染、DHCP 引导文件决策、版本排序、索引解析、ISO 文件挑选

未实现（M1+）：

- 条目 CRUD 表单与登录 / CSRF（当前为 YAML 配置 + 目录刷新按钮 + 只读控制台）
- Windows 无人值守应答文件（`autounattend.xml` 注入），目前是 WinPE 起手后手动安装
- Windows 防火墙规则自动创建、多网卡绑定、资产限速与断点续传

## 目录

```
cmd/pxeboot/           CLI 入口（serve / doctor / catalog / import / version）
internal/dhcp/          ProxyDHCP
internal/tftp/          TFTP（只服务引导文件）
internal/catalog/       发行版家族、版本发现、URL 校验、缓存
internal/menu/          iPXE 菜单渲染
internal/httpsrv/       HTTP、API、SSE
internal/webui/         内嵌控制台
internal/bootfiles/     内嵌 iPXE / wimboot
internal/config/        YAML 配置
internal/store/         会话与事件
configs/                配置示例
deploy/                 systemd / launchd
design/                 Design tokens
docs/                   设计文档与架构图
```

## 许可证

代码 MIT。内置的 iPXE / wimboot 二进制为 GPLv2，来源 <https://boot.ipxe.org> 与 <https://github.com/ipxe/wimboot>，源码可自行构建替换（`scripts/fetch-artifacts.sh`）。
