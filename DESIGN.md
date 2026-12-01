# Pxeboot — 设计文档 v1.0

> 一款自托管、跨平台的现代 PXE 引导控制平面。定位不是 "netboot.xyz 的克隆"，而是把 **DHCP / TFTP / HTTP / 镜像库 / 客户端可观测性** 收进一个二进制里的 PXE Server。

---

## 1. 产品定义

### 1.1 一句话

在 Windows、Linux、macOS 上跑起一个 `pxeboot` 进程，插上网线，任何 x86 机器按 F12 就能进到一个现代化的引导菜单——Linux 全发行版、Windows PE / 安装、诊断工具都在里面。

### 1.2 与 netboot.xyz 的差异

| 维度 | netboot.xyz | Pxeboot |
|---|---|---|
| 形态 | 公共镜像站 + 客户端 iPXE 脚本 | 完整自托管服务端（DHCP + TFTP + HTTP 一体） |
| 接入方式 | 需自备 DHCP/TFTP 并配置 `dhcp-boot` | 内置 **ProxyDHCP**，与现有 DHCP 共存，零改造接入 |
| Windows | 文档级 wimboot + 手工 SMB 共享 | 一等公民：ISO 导入即自动拆出 `boot.wim/bcd/boot.sdi`，可视化 WinPE 项目 |
| 管理 | 改 YAML 脚本 | Web 控制台 + REST API + CLI |
| 可观测性 | 无 | 实时 boot session 时间线、每阶段耗时、吞吐、失败原因 |
| 镜像 | 依赖公网 | 本地缓存 / 离线镜像包 / 公网回源三种模式 |
| 部署 | Docker 为主 | 单二进制（三平台）+ Docker + systemd + Homebrew |

### 1.3 非目标（v1 明确不做）

- 不做 iPXE 固件编译，只分发官方构建产物。
- 不做 IPv6 PXE（路线图 v2）。
- 不做企业级 DHCP 地址池管理（v1 的 full-DHCP 模式仅面向隔离实验网）。
- 不做 UEFI 固件刷写 / BMC 集成。

---

## 2. 系统架构

```mermaid
flowchart LR
  subgraph Client["目标机器"]
    FW["UEFI / BIOS 固件"] --> ROM["网卡 PXE ROM"]
    ROM --> IPXE["iPXE（我们下发的）"]
    IPXE --> PAYLOAD["内核 / initrd / ISO / WIM"]
  end

  subgraph Server["pxeboot 单进程"]
    direction TB
    DHCP["DHCP / ProxyDHCP :67 :4011"]
    TFTP["TFTP :69"]
    HTTP["HTTP :8080"]
    MENU["菜单渲染器<br/>iPXE script"]
    LIB["Entry 领域模型<br/>+ Catalog"]
    ASSET["资产与缓存<br/>Range / 校验 / 回源"]
    STORE[("SQLite")]
    BUS["事件总线<br/>SSE"]
    UI["Web 控制台<br/>go:embed"]
  end

  ROM -- "DHCPDISCOVER (opt60=PXEClient)" --> DHCP
  DHCP -- "OFFER: siaddr + bootfile" --> ROM
  ROM -- "TFTP RRQ ipxe-x64.efi" --> TFTP
  IPXE -- "GET /boot/menu.ipxe?mac=&arch=" --> HTTP
  HTTP --> MENU
  MENU --> LIB
  LIB --> STORE
  IPXE -- "GET /assets/..." --> ASSET
  ASSET --> STORE
  ASSET -- "cache miss 回源" --> Internet[("上游镜像站")]
  DHCP --> BUS
  TFTP --> BUS
  ASSET --> BUS
  BUS --> UI
```

### 2.1 引导链（三跳）

```
① 固件 PXE ROM  ──DHCP──▶ 拿 bootfile ──TFTP──▶ 下载 iPXE（~1MB）
② iPXE          ──DHCP──▶ 拿 menu 地址 ──HTTP──▶ 拉取动态菜单（几百字节）
③ 用户选项       ──HTTP──▶ 直接流式下载内核 / initrd / ISO / WIM
```

关键设计取舍：**第二阶段之后全部走 HTTP**。TFTP 只承担 1MB 的 iPXE 二进制，避免 TFTP 的慢速、无 Range、UDP 丢包放大问题。Windows 的 `boot.wim`（200MB+）和 ISO（数 GB）走 HTTP Range 直读，速度快一个数量级。

### 2.2 ProxyDHCP 时序（默认模式，与现有 DHCP 共存）

```mermaid
sequenceDiagram
  participant C as Client
  participant S as pxeboot :67
  participant D as 现有 DHCP

  C->>D: DISCOVER
  D->>C: OFFER (IP)
  C->>S: DISCOVER (opt60=PXEClient)
  S->>C: OFFER (yiaddr=0.0.0.0, siaddr=本机IP, opt43)
  C->>D: REQUEST (IP)
  C->>S: REQUEST (opt60=PXEClient)
  S->>C: ACK (bootfile=ipxe-x64.efi)
```

要点：
- `yiaddr` 必须为 `0.0.0.0`，不分配地址、不碰地址池，因此**不会和现有 DHCP 打架**。
- 只对 `option 60` 含 `PXEClient` 或携带 `option 93`（Client System Architecture）的包响应，其余包静默丢弃。
- 按架构下发不同 bootfile：

| Arch (opt93) | 固件 | Bootfile |
|---|---|---|
| 0 | BIOS x86 | `undionly.kpxe`（或 `ipxe.pxe`） |
| 7 / 9 | UEFI x64 | `ipxe.efi` |
| 7 + SecureBoot | UEFI x64 SB | `ipxe-shimx64.efi`（shim → 签名 iPXE → `autoexec.ipxe`） |
| 10 / 11 | ARM64 UEFI | `ipxe-arm64.efi`（实验） |

- 额外监听 **:4011**，兼容老式 PXE Boot Server Discovery。
- 可选 **HTTP Boot** 模式：UEFI 2.5+ 固件可直接 `GET http://host/boot/ipxe.efi`，完全绕开 TFTP（`option 60=HTTPClient` → `option 67=URL`）。

### 2.3 Windows 引导链

```mermaid
flowchart LR
  A["选中 Windows 条目"] --> B["kernel wimboot"]
  B --> C["initrd bootmgr → bootmgr"]
  C --> D["initrd boot/bcd → BCD"]
  D --> E["initrd boot/boot.sdi → boot.sdi"]
  E --> F["initrd sources/boot.wim → boot.wim"]
  F --> G["WinPE 启动"]
  G --> H["startnet.cmd 注入的安装脚本"]
  H --> I["setup.exe /install.wim<br/>（SMB 或 HTTP 拉取）"]
```

`wimboot` 单套文件同时兼容 BIOS 与 UEFI，这是 Windows 侧唯一优雅的做法。ISO 导入流水线：

1. 上传 / 挂载 ISO → 解析 `sources/boot.wim`、`sources/install.wim`、`boot/bcd`、`boot/boot.sdi`。
2. 校验 install.wim 的 index 与版本号（`Windows 11 Pro 24H2` 之类），写进条目元数据。
3. **默认全自动**：用 `wimlib` 向 `boot.wim` 注入 `startnet.cmd` + `unattend.xml`，开机即执行 `diskpart` 分区、`dism /apply-image` 写入 `install.wim`、注入驱动、写引导，选完菜单无需人工干预。`wimlib` 只在 Windows 条目导入时调用（Linux/macOS 走 `wimlib-imagex` 静态包），不进入引导时路径。
4. install.wim 通过 HTTP Range 暴露给 WinPE，无需 SMB 服务，跨平台零额外依赖。

---

## 3. 技术选型

| 层 | 选择 | 理由 |
|---|---|---|
| 后端 | **Go 1.24**，`CGO_ENABLED=0` | 三平台交叉编译出单文件；网络栈成熟；`go:embed` 打包前端 |
| DHCP | `insomniacslk/dhcp` | 纯 Go，支持逐字段构造 ProxyDHCP 响应、opt43 子选项 |
| TFTP | `pin/tftp/v3` | 支持 RFC 2347 blksize/tsize，Windows/macOS 行为一致 |
| HTTP | `chi` + 标准库 | 路由轻、无框架负担，Range 由 `http.ServeContent` 保证 |
| 存储 | **SQLite**（`modernc.org/sqlite`，纯 Go） | 零 CGO、单文件、便于备份；比 JSON 文件更适合会话/事件查询 |
| 迁移 | `golang-migrate` 嵌入 SQL | 版本化 schema |
| CLI | `cobra` | `serve / doctor / iso import / catalog sync / ipxe build` |
| 前端 | **React 19 + TypeScript + Vite** | 生态与组件质量 |
| 样式 | **Tailwind CSS v4** + shadcn/ui（Radix） | 设计 token 可精确落地，无障碍与可访问性由 Radix 兜底 |
| 数据层 | TanStack Query + Zustand | 服务端状态 / 本地 UI 状态分离 |
| 动效 | Motion（Framer） | 克制的过渡，不做弹跳 |
| 图表 | 轻量自绘 sparkline + Recharts（仅统计页） | 避免大依赖 |
| 实时 | **SSE**（`text/event-stream`） | 单向推送足够，比 WS 少一层心跳与重连逻辑 |
| 认证 | argon2id + HttpOnly session cookie + API Token | 无第三方依赖 |
| 打包 | GoReleaser + Docker Buildx（amd64/arm64） | 一次 tag 出全平台产物 |

---

## 4. 后端模块

```
internal/
├── app/        装配：依赖注入、启动顺序、优雅退出（DHCP→TFTP→HTTP 反向关闭）
├── config/     YAML + 环境变量 + flag 三级覆盖；热重载仅限菜单相关字段
├── dhcp/       ProxyDHCP、full-DHCP、HTTP Boot 三种 responder；opt43 构造
├── tftp/       虚拟根：按 arch 与文件名解析到内嵌 iPXE / wimboot
├── httpsrv/    路由分组：/boot（无认证）、/assets（无认证）、/api（需会话）
├── menu/       iPXE 脚本渲染（text/template），分页、默认项、超时、配色
├── entry/      BootEntry 领域模型、类型校验、脚本生成策略
├── catalog/    内嵌 catalog.json（200+ 发行版/工具），一键导入
├── assets/     分片上传、sha256、Range 服务、回源缓存、磁盘配额
├── store/      SQLite 连接、迁移、各 repository
├── events/     会话状态机 + 环形缓冲 + SSE 广播
├── auth/       登录、会话、token、CSRF
├── netprobe/   网卡枚举、广播地址、67/69 端口占用、DHCP 冲突探测（doctor）
└── bootfiles/  go:embed iPXE/wimboot/shim 二进制
```

### 4.1 会话状态机

```
discovered → ipxe_loaded → menu_shown → entry_selected → payload_download → booted
                                                              ↘ failed(reason)
```

每次状态迁移写 `events` 表并广播。失败原因枚举：`no_bootfile` / `tftp_timeout` / `dhcp_conflict` / `payload_404` / `checksum_mismatch` / `client_abort`。这是 UI 上"为什么这台机器没起来"的唯一答案来源。

### 4.2 菜单渲染

`GET /boot/menu.ipxe` 返回一段动态生成的 iPXE 脚本，而不是静态文件：

```ipxe
#!ipxe
set server http://10.0.0.5:8080
set sid ${mac:hexhyp}
echo Pxeboot 10.0.0.5 — 6 entries
menu Pxeboot
item --gap -- ——— Linux ———
item ubuntu2404    Ubuntu 24.04 LTS        (UEFI x64)
item debian12      Debian 12               (UEFI x64)
item --gap -- ——— Windows ———
item win11         Windows 11 24H2          (WinPE)
item --gap -- ——— Tools ———
item memtest       Memtest86+ 7.20
item shell         iPXE Shell
item local         Boot from local disk
choose --timeout 10 --default ubuntu2404 target || goto local
goto ${target}
:ubuntu2404
kernel ${server}/assets/ubuntu/vmlinuz initrd=initrd root=/dev/ram0 ...
initrd ${server}/assets/ubuntu/initrd
boot
```

设计约束：单页最多 12 项（iPXE 菜单在 80×25 终端下的可读上限），超出按分类分页；`--timeout` 与默认项可配；配色跟随 UI 主题生成 ANSI 色号，保证"控制台和 Web 是同一个品牌"。

### 4.3 目录发现（catalog discovery）

菜单内容不再是静态清单，而是"家族 + 发现器"模型：

| 概念 | 职责 |
|---|---|
| `Family` | 一个发行版家族：Slug、显示名、排序基数、`Discover`、`Build` |
| `Discover` | 从官方目录页解析版本号（Apache index / Debian `Release` 文件 / 候选集合探测） |
| `Build` | 把版本号展开成条目（kernel+initrd+cmdline，或 ISO） |
| 校验 | 每个生成条目做一次 `Range: bytes=0-0` 请求，非 2xx/206 即丢弃并记入 `skipped` |
| `Snapshot` | 一次完整探测的结果：条目、每家报告、耗时，落盘 `data/catalog.json` |

调度：启动时读缓存（`Age > catalog_refresh` 才后台重新探测），探测失败保留旧快照；菜单渲染始终读快照，不阻塞引导。并发 6 个家族、单次 HTTP 20s 超时、每家族 3 个版本上限（可配）。

排序约定：组内按 `Sort`，组间按组内最小 `Sort`；Ubuntu 家族内部 LTS 优先于 interim，避免回车默认项落在只支持 9 个月的临时版本。

---

## 5. 数据模型

```sql
settings(key TEXT PRIMARY KEY, value TEXT NOT NULL);

users(id INTEGER PRIMARY KEY, username TEXT UNIQUE, password_hash TEXT,
      api_token_hash TEXT, created_at);

categories(id INTEGER PRIMARY KEY, name TEXT, slug TEXT UNIQUE,
           icon TEXT, sort INTEGER);

entries(id INTEGER PRIMARY KEY, slug TEXT UNIQUE, name TEXT, description TEXT,
        category_id INTEGER, os_family TEXT,           -- linux | windows | tool
        boot_type TEXT,                                 -- kernel | iso | wim | chain | disk | script
        arch TEXT,                                      -- x64 | arm64 | bios | any
        icon TEXT, accent TEXT,
        kernel_url TEXT, initrd_urls TEXT, cmdline TEXT, -- json array
        iso_url TEXT, iso_mode TEXT,                    -- sanboot | memdisk | loopback
        wim_files TEXT,                                 -- json: bcd/sdi/wim/install 映射
        chain_url TEXT, script TEXT,
        source TEXT,                                    -- local | catalog | custom
        enabled INTEGER DEFAULT 1, auto_boot INTEGER DEFAULT 0,
        sort INTEGER, created_at, updated_at);

assets(id INTEGER PRIMARY KEY, path TEXT UNIQUE, kind TEXT,  -- iso | wim | kernel | initrd | firmware
       size INTEGER, sha256 TEXT, ref_count INTEGER, mtime, created_at);

sessions(id TEXT PRIMARY KEY, mac TEXT, ip TEXT, arch TEXT,
         firmware TEXT, vendor TEXT, model TEXT,
         entry_id INTEGER, stage TEXT, progress INTEGER,
         bytes_dl INTEGER, started_at, last_seen, finished_at, error TEXT);

events(id INTEGER PRIMARY KEY, ts, level TEXT, kind TEXT,
       session_id TEXT, payload TEXT);

catalog_items(id INTEGER PRIMARY KEY, slug TEXT UNIQUE, name TEXT,
              os_family TEXT, boot_type TEXT, payload TEXT, imported INTEGER);
```

---

## 6. HTTP API（`/api/v1`）

| Method | Path | 说明 |
|---|---|---|
| GET | `/status` | 版本、监听地址、网卡、各服务健康 |
| GET | `/stats/overview` | 今日引导数、活跃会话、吞吐、缓存占用 |
| GET | `/sessions` | 支持 `active=true` / `q=` / 分页 |
| GET | `/sessions/{id}` | 单个会话 + 事件时间线 |
| GET | `/sessions/{id}/events` | SSE |
| GET/POST | `/entries` | 列表 / 新建 |
| PATCH/DELETE | `/entries/{id}` | 编辑 / 删除 |
| POST | `/entries/{id}/preview` | 返回生成的 iPXE 脚本（UI 内高亮展示） |
| GET | `/catalog` | 内置条目库；`POST /catalog/{slug}/import` 一键导入 |
| POST | `/assets/upload` | 分片上传（`Content-Range`），返回 asset id |
| GET/DELETE | `/assets` | 列表 / 删除（有引用时拒绝） |
| POST | `/assets/{id}/verify` | 重新计算 sha256 |
| GET/PATCH | `/settings` | 运行时配置 |
| POST | `/network/probe` | 网卡探测 + 端口占用 + DHCP 冲突（doctor） |
| POST | `/ipxe/build` | 生成内置菜单的 iPXE / ISO / USB 镜像 |
| POST | `/auth/login` `/auth/logout`；GET `/auth/me` | 认证 |
| GET | `/events/stream` | 全局 SSE（控制台用） |

非 API 路径：

- `/boot/menu.ipxe`、`/boot/entry/{slug}.ipxe` — 无认证，供客户端拉取
- `/assets/**` — 无认证 + Range，供客户端下载
- `/` — 内嵌 Web 控制台

---

## 7. 前端设计

### 7.1 视觉语言

| Token | 值 |
|---|---|
| 背景 | `#0A0B0D`，叠加 24px 网格与左上角径向光晕 |
| 卡片 | `#111317` @ 70% + `backdrop-blur(20px)` |
| 描边 | `1px rgba(255,255,255,.06)`；激活 `rgba(34,211,238,.28)` |
| 主色 | 电光青 `#22D3EE` |
| 辅色 | 紫 `#A78BFA` |
| 语义色 | 成功 `#34D399` / 警告 `#FBBF24` / 危险 `#F87171` |
| 字体 | 正文 Geist / Inter；数字与 MAC 用 JetBrains Mono `tnum` |
| 圆角 | 卡片 16px，控件 10px |
| 阴影 | `0 0 0 1px border, 0 8px 40px rgba(0,0,0,.5)`，激活加 `0 0 24px rgba(34,211,238,.15)` |
| 动效 | 150–250ms，`cubic-bezier(.2,.8,.2,1)`，只有透明度与位移，不做弹跳 |

浅色主题作为 v1.1 的可选项，token 结构一致、只换值。

### 7.2 信息架构

1. **Dashboard** — 四个指标卡（Active / Boots Today / Throughput / Cache）、实时会话表、服务健康、事件流。
2. **Boot Library** — 分类筛选 + 卡片网格 + 拖拽排序 + 开关；条目详情抽屉里直接预览生成的 iPXE 脚本。
3. **Sessions** — 全量会话历史，按时间/MAC/条目筛选，点开是完整阶段时间线。
4. **Images** — 资产表格：大小、引用数、校验状态、来源；上传走拖拽 + 分片进度。
5. **Network** — DHCP 模式切换向导（ProxyDHCP / Full / Disabled / HTTP Boot）、网卡选择、doctor 一键体检。
6. **iPXE Builder** — 生成带内置菜单的 USB / ISO / `.efi`，用于没有 PXE 网卡的老机器。
7. **Settings** — 端口、菜单超时与配色、认证、日志级别、备份导出。

### 7.3 关键交互细节

- 首次启动是 4 步 setup wizard：选网卡 → 检测端口占用 → 设置密码 → 选择要启用的默认条目（5 个预设包）。
- 会话表行内显示阶段进度（0–100%），阶段切换时行内文案渐变，不刷新整表。
- 任何"客户端没起来"的场景，UI 给一条可复制的诊断结论，而不是只丢日志。
- 危险操作（删除被引用资产、清空会话）走二次确认 + 影响面提示。

---

## 8. 目录结构

```
pxe/
├── cmd/pxeboot/main.go
├── internal/            # 见 §4
├── web/                 # React + Vite
│   ├── src/app/         # 路由与布局
│   ├── src/features/    # dashboard / library / sessions / images / network / builder
│   ├── src/components/  # ui/ 与业务组件
│   ├── src/lib/         # api client、sse、query
│   └── src/styles/      # tokens.css
├── migrations/
├── bootfiles/           # 构建期下载的 iPXE / wimboot（不提交二进制）
├── catalog/catalog.json # 内置条目库
├── deploy/
│   ├── Dockerfile
│   ├── docker-compose.yml
│   ├── systemd/pxeboot.service
│   └── launchd/com.pxeboot.plist
├── scripts/fetch-artifacts.sh
├── docs/
├── Makefile
└── DESIGN.md
```

构建：`make web` → Vite build 到 `internal/httpsrv/dist` → `go build -tags embed` 得到三平台单文件。

---

## 9. 部署矩阵

| 平台 | 方式 | 权限 | 说明 |
|---|---|---|---|
| Linux | 单二进制 / systemd | root 或 `setcap cap_net_bind_service` | 推荐；`--net=host` 的 Docker 同等 |
| Linux | Docker | `--network host` | **必须 host 模式**，bridge 收不到 DHCP 广播 |
| macOS | 单二进制 / Homebrew | sudo | 需在"系统设置→网络→防火墙"放行 |
| macOS | Docker Desktop | host 模式受限 | 仅建议用于 UI 调试，完整 PXE 用原生 |
| Windows | 单二进制（`pxeboot.exe`） | 管理员 + 防火墙入站规则 | Docker Desktop 不支持 host 广播，完整 PXE 必须原生 |
| 任意 | 高位端口模式（1067/1069/8080） | 普通用户 | 仅开发调试，或配合路由器端口重定向 |

---

## 10. 安全

- 客户端侧 PXE 本身无认证，这是协议决定的。**默认只在配置的网卡、配置的网段响应**，并对非 PXEClient 包静默，减少暴露面。
- Web 控制台：首启 setup token（控制台打印），设置密码后才能访问；`/boot` 与 `/assets` 是唯一的匿名路径，且限定为 GET。
- 密码 argon2id（m=64MB, t=3）；会话 cookie `HttpOnly; SameSite=Lax; Secure(可配)`；所有写操作校验 CSRF。
- 可选自签 TLS（启动时生成，UI 可下载证书），iPXE 支持 https，混合内容不阻塞。
- 上传资产做 sha256 + 尺寸上限 + 磁盘配额，防止打满磁盘。
- 日志默认脱敏 MAC 后 4 位可配。

---

## 11. 里程碑

| 阶段 | 范围 | 验收 |
|---|---|---|
| **M0 引导链打通** | Go 骨架、ProxyDHCP、TFTP、动态菜单、内嵌 iPXE、1 个 Linux 条目 | 真机 UEFI + BIOS（虚拟机）都能进菜单并启动 Ubuntu |
| **M1 控制台骨架** | 认证、setup wizard、Dashboard、Library CRUD、SSE 会话 | UI 能增删条目并实时看到客户端阶段 |
| **M2 Windows** | ISO 导入流水线、wimboot 条目、WinPE 脚本注入、install.wim HTTP 分发 | 真机装完一台 Windows 11 |
| **M3 体验打磨** | doctor、资产缓存与回源、iPXE Builder、浅色主题、Mobile 只读视图 | 三个平台各跑通一次完整回归 |
| **M4 交付** | GoReleaser 全平台包、Docker 镜像、Homebrew tap、文档站、CI | `brew install` / `docker run` / `pxeboot.exe` 三条路径可用 |

### 11.1 M0 交付状态（代码已落地）

| 项 | 状态 | 证据 |
|---|---|---|
| 单二进制 + 内嵌引导文件 | 完成 | `bin/pxeboot` 12MB；9 个引导文件（BIOS / IA32 / x64 / ARM64 / SB / shim / wimboot） |
| ProxyDHCP 分架构下发 | 完成（逻辑经单测） | `internal/dhcp` 决策表覆盖 arch 0/6/7/9/11 与 iPXE 二次请求；未做真实网卡抓包 |
| TFTP 引导文件服务 | 完成（实测） | `tftp get ipxe.efi` 1.17MB、`grubx64.efi` 425KB（别名到 `ipxe-sb.efi`）、`autoexec.ipxe` 207B |
| 动态菜单 | 完成（实测） | `GET /boot/menu.ipxe` 按 Linux/Tools 分组、8 条目、超时默认项 |
| 控制台 | 完成（只读，6 视图） | `/`、`/api/status`、`/api/sessions`、SSE `/api/events`；左栏 Monitor / Content / System 三组，Boot library 与 Image sources 均为逐层下钻，Windows 卡片带媒体检查 |
| 三平台编译 | 完成 | linux/amd64、linux/arm64、windows/amd64、darwin/arm64、darwin/amd64 全部产出 |
| Docker | 完成（已构建并冒烟） | `pxeboot:0.1.0` 39.5MB，容器内 `/api/status` 正常 |
| 目录自动发现 | 完成（实测 9/9 家族） | `catalog refresh` 2–11s 拿到 23 个版本、23 条可用条目；校验过滤掉 `11-stream`、Ubuntu 22.04 等失效地址 |
| 镜像源链（Windows/Linux 分开） | 完成（4 源实测） | `internal/imagesrc`：能力分级 direct/manual/assemble，massgrave 363 条与 uupdump 零售 build 可列，切换持久化到 `data/sources.json`，控制台带源面板 |
| ISO 目录（os.404x.io） | 完成（实测 11/11 可达） | `internal/osindex` 解析 `data/iso.json`，按 `sources[mirror][tree]+path` 拼 sanboot 地址，镜像降级 + 版本回退 + `.iso` 后缀白名单；与 9 个内核家族去重 |
| Windows ISO 导入 | 完成（未用真 ISO 验证） | `pxeboot import windows` 用 bsdtar 切出四件套；`PickEntries` 覆盖大小写两种 ISO 命名，成功后自动启用条目 |
| 控制台目录状态 | 完成 | `/api/catalog`、`POST /api/catalog/refresh`、健康面板新增 Catalog 行与刷新按钮 |
| 服务控制 | 完成（实测 restart/stop） | `GET /api/service` + `POST /api/service/{restart,stop}`；restart 用同参数拉起分离子进程并让旧进程退出，HTTP 侧带 15 次 bind 重试，页面自行轮询重连；supervisor 识别 systemd / launchd / Docker / k8s |
| Operations 页 | 完成 | 顶部服务控制（Restart / Stop + pid / uptime / 托管方），下方三步接入、端点 KV、五张平台部署卡按本机平台高亮 |
| 真机 PXE 引导 | **未验证** | 本机无 QEMU、无免密 sudo，需真机或 `brew install qemu` 后补测 |

---

## 12. 风险与对策

| 风险 | 影响 | 对策 |
|---|---|---|
| 企业网 DHCP snooping / port security | ProxyDHCP 包被丢弃 | doctor 检测并输出交换机侧配置建议；文档提供 DHCP option 66/67 静态方案 |
| Secure Boot 拒绝未签名 iPXE | 客户端直接跳过网卡启动 | 已内置 `secure_boot: true` shim 链（`shimx64.efi` → `grubx64.efi` 别名到 `ipxe-sb.efi`，ARM64 走 `ipxe-arm64-sb.efi`）；UI 的 SB 失败提示留到 M1 |
| macOS 67/69 端口需 root | 普通用户跑不起来 | 首启检测权限并给出 `sudo` 一键命令；开发模式用高位端口 |
| Windows 防火墙拦截广播 | 客户端收不到 OFFER | 安装时自动写入入站规则（需管理员） |
| 上游镜像站改路径 | 条目 404 | catalog 版本化 + 启动时健康检查 + 一键切换到本地缓存 |
| iPXE / wimboot 为 GPL 分发 | 合规要求 | 二进制单独存放、提供源码链接与构建脚本，不混入自有代码 |
| 大文件传输打满带宽 | 引导变慢 | 资产限速（token bucket）、并发上限、按客户端 IP 的 QoS 提示 |

---

## 13. 设计资产

| 资产 | 路径 | 说明 |
|---|---|---|
| 系统架构图 | `docs/pxeboot-architecture.html` | 可交互，深/浅主题，支持 SVG / WebM 导出 |
| 设计系统规范 | `docs/design-system.md` | 色彩、字体、间距、组件状态、动效、无障碍规则 |
| Design Tokens | `design/tokens.json` | W3C DTCG 三层源文件，可直接喂给代码生成 |
| CSS 变量 | `design/tokens.css` | `--bb-` 前缀，深色默认 + `[data-theme="light"]` |
| Tailwind 桥接 | `design/tailwind.css` | v4 `@theme inline` 映射 + `glass` / `is-active` 工具类 |
| UI 概念稿 | `docs/ui/dashboard.png`、`docs/ui/library.png` | 控制台与引导库的视觉基准 |

## 14. 下一步

Windows 档位已定：**全自动安装**，因此 M2 引入 `wimlib-imagex`（仅导入期依赖，构建时以静态包分发到三平台）。

M0 直接可开工：`go mod init` → `internal/dhcp` 的 ProxyDHCP responder → `internal/menu` 模板 → 用 QEMU 跑通第一条链。前端在 M1 起步时直接接入 `design/tailwind.css`，不要另起一套配色。

## 9. 实现进展（2026-12，与上文设计的偏差）

上文是设计期文档，落地时做了几处更务实的取舍，以实际代码为准：

| 设计 | 实际 | 原因 |
|---|---|---|
| React 19 + Vite + Tailwind | 单文件 `internal/webui/index.html`（`go:embed`），原生 HTML/CSS/JS | 零构建、单二进制分发；控制台信息密度用原生样式更可控 |
| SQLite + 迁移 | JSON 落盘（`data/hosts.json`）+ jsonl 追加（`data/audit.jsonl`） | 单机装机场景，几百条数据，避免引入 CGO/迁移链 |
| `chi` 路由 | `net/http` 1.22 模式路由 | 方法级 pattern 已够用 |

本轮新增（均已实测，除标注外）：

- **一次性引导**：`POST /api/hosts` 钉 MAC → 菜单首跳 `chain /boot/host.ipxe?mac=` → 命中即消费 → 二次请求返回 `exit 1`。带 TTL，落盘可跨重启。
- **维护模式**：`POST /api/maintenance`，菜单回 `exit` 让固件落到下一启动项；不中断在传的会话。
- **安装进度**：`POST /api/progress`（免鉴权）→ 更新会话 stage/percent + SSE 广播，Sessions 行内显示。
- **审计**：重启/停止/置顶/上传/维护/one-shot 消费全部落 `data/audit.jsonl`，Operations 页可读。
- **控制台鉴权**：可选单账号，HMAC-SHA256 签名 cookie（HttpOnly、SameSite=Lax、7 天），写操作校验 Origin；`/boot/*`、`/assets/*`、`/wimboot`、`/api/progress` 保持公开。
- **自检 CLI**：`pxeboot dhcp-probe`（广播 DISCOVER 数同网段 DHCP 服务器）、`pxeboot test-boot`（探测 QEMU/OVMF 并打印桥接测试命令）。

仍未实现，明确不做假的：

- `autounattend.xml` 注入与驱动注入（需要 SMB 或 HTTP 挂载 + WinPE 侧脚本，属于 Windows 安装闭环的下一步）。
- uupdump 版本抓取与自动组装 ISO。
- 真机 / QEMU 端到端引导验证（本轮无 qemu、无 sudo、无真实 Windows ISO）。
