# Pxeboot 设计系统

三层 token：**primitive → semantic → component**。组件只允许引用 semantic / component 层，原始值只出现在 `tokens.css` 的第 1 层。

| 文件 | 作用 |
|---|---|
| `design/tokens.json` | W3C DTCG 格式的 token 源文件（设计稿 / 代码生成共用） |
| `design/tokens.css` | 三层 CSS 变量，深色为默认，`[data-theme="light"]` 覆盖语义层 |
| `design/tailwind.css` | Tailwind v4 `@theme inline` 映射 + 基础样式 + `glass` / `is-active` 工具类 |

命名：所有变量统一 `--bb-` 前缀，避免与 Tailwind 命名空间冲突。

---

## 1. 色彩

### 1.1 语义层（Dark 默认 / Light 覆盖）

| Token | Dark | Light | 用途 |
|---|---|---|---|
| `--bb-bg` | `#0A0B0D` | `#F7F8FA` | 页面底色（不用纯黑） |
| `--bb-surface` | `#111317` | `#FFFFFF` | 一级容器 |
| `--bb-surface-raised` | `#16191F` | `#FBFCFD` | 弹层、输入框 |
| `--bb-surface-hover` | `#1E2229` | `#E5E7EB` | 行 / 项 hover |
| `--bb-border` | `rgba(255,255,255,.07)` | `rgba(10,11,13,.09)` | 默认描边（永远半透明，不写死灰） |
| `--bb-border-strong` | `rgba(255,255,255,.12)` | `rgba(10,11,13,.16)` | 强调分隔、选中外框 |
| `--bb-fg` | `#E8EAED` | `#0F1419` | 正文 |
| `--bb-fg-muted` | `#9AA3AD` | `#5A6472` | 次要说明 |
| `--bb-fg-subtle` | `#6B7480` | `#8A929C` | 占位符、时间戳、禁用 |
| `--bb-primary` | `#22D3EE` | `#0891B2` | 主操作、选中、进度 |
| `--bb-accent` | `#A78BFA` | `#8B5CF6` | 次级高亮，仅用于分类/图表 |
| `--bb-success` | `#34D399` | `#059669` | 服务健康、完成 |
| `--bb-warning` | `#FBBF24` | `#F59E0B` | 降级、待处理 |
| `--bb-danger` | `#F87171` | `#EF4444` | 失败、删除 |
| `--bb-ring` | `rgba(34,211,238,.5)` | `rgba(8,145,178,.45)` | focus 外环 |

### 1.2 使用规则

- **一张卡片里最多两种强调色**：主色表达"可操作/活跃"，辅色表达"分类"。
- 发光 `--bb-shadow-glow` 只用于**当前选中/正在运行**的元素，静态卡片不加发光，否则整页失去层次。
- 状态色不做文字大标题；文字用 `--bb-fg`，状态色只出现在圆点、进度条、图标和徽标底色。
- 图表色阶固定 `chart-1..5`（青 → 紫 → 绿 → 琥珀 → 玫红），按顺序取用，不临时选色。
- 深色底上的文字对比度 ≥ 4.5:1；`--bb-fg-subtle` 仅用于 ≥12px 的非关键信息。

---

## 2. 字体

| Token | 字号 / 行高 | 用途 |
|---|---|---|
| `text-4xl` | 44 / 48 | 营销页主标题（控制台不用） |
| `text-3xl` | 34 / 40 | 页面主标题 |
| `text-2xl` | 28 / 34 | 指标数字 |
| `text-xl` | 22 / 30 | 区块标题 |
| `text-lg` | 18 / 26 | 卡片标题 |
| `text-md` | 16 / 24 | 表头、重要正文 |
| `text-base` | 14 / 22 | 正文默认 |
| `text-sm` | 13 / 20 | 表格单元格、表单标签 |
| `text-xs` | 12 / 18 | 辅助说明、时间戳 |
| `text-2xs` | 11 / 16 | 徽标、架构标签（全大写 + 0.04em 字距） |

- 正文 `Geist` / `Inter`，中文回落 `PingFang SC` / `Microsoft YaHei`。
- **所有数字、MAC、端口、IP、脚本片段**用 `.tabular`（JetBrains Mono + tabular-nums），保证列对齐和等宽感。
- 标题字距 `-0.02em`；全大写小标签 `+0.04em`。
- 一屏最多 3 级字号跳变，不要同时出现 11/13/14/16 混排。

---

## 3. 间距、圆角、密度

**4px 基准**：4 / 8 / 12 / 16 / 20 / 24 / 32 / 40 / 48 / 64 / 80。

| 场景 | 值 |
|---|---|
| 卡片内边距 | 20px（紧凑表格卡 16px） |
| 卡片间距 | 12px（同组）/ 20px（跨组） |
| 表单行间距 | 16px |
| 区块间距 | 32–40px |
| 页面左右留白 | 桌面 24–32px，窄屏 16px |

**圆角**：控件 10px，卡片 / 弹层 16px，徽标 6px，头像 / 圆点 pill。

**控件高度**：sm 32 / md 36 / lg 44。表格行 52px，表头 40px，导航栏 64px。

---

## 4. 组件规格

### Button

| Property | Default | Hover | Active | Disabled |
|---|---|---|---|---|
| Background | `--bb-primary` | `--bb-primary-hover` | `--bb-cyan-500` | `--bb-surface-hover` |
| Text | `--bb-primary-fg` | 同左 | 同左 | `--bb-fg-subtle` |
| Border | none | none | none | 1px `--bb-border` |
| Shadow | none | `--bb-shadow-sm` | none | none |
| Transform | none | none | `translateY(1px)` | none |

变体：`primary`（每屏最多 1 个）/ `secondary`（surface-raised 底 + border）/ `ghost`（透明，hover 时 `ghost-bg-hover`）/ `danger`（danger 底，仅用于确认删除）。

### Input / Select

| Property | Default | Focus | Error | Disabled |
|---|---|---|---|---|
| Background | `--bb-input-bg` | 同左 | 同左 | `--bb-surface` |
| Border | `--bb-input-border` | `--bb-input-border-focus` | `--bb-danger` | `--bb-border` |
| Ring | none | `0 0 0 3px var(--bb-ring)` | `0 0 0 3px rgb(248 113 113 / .25)` | none |
| Text | `--bb-fg` | `--bb-fg` | `--bb-fg` | `--bb-fg-subtle` |
| Height | 36px | 36px | 36px | 36px |

占位符 `--bb-input-placeholder`；错误文案 12px 放在控件下方 6px 处，颜色 `--bb-danger`。

### Switch

| State | Track | Thumb | 说明 |
|---|---|---|---|
| Off | `rgba(255,255,255,.10)` | `--bb-fg-muted` | 关闭 |
| On | `--bb-primary` | `#042027` | 开启，胶囊 36×20 |
| Disabled | 降低 40% 不透明度 | — | 不可交互 |

切换动效 120ms，只动 thumb 位移，不做缩放。

### Badge

高度 20px，padding 0 8px，圆角 6px，字号 11px 全大写，`letter-spacing: .04em`。
语义：`arch`（surface-raised 底 + fg-muted）、`live`（success 10% 底 + success 字）、`fail`（danger 10% + danger 字）、`source`（accent 10% + accent 字）。

### Card

- 结构：`glass` + 20px 内边距 + 16px 圆角。
- 卡片内标题 18px/600，说明 13px/`fg-muted`，两者间距 6px。
- 可点击卡片 hover 抬升 `translateY(-1px)` + 边框转 `--bb-border-strong`；选中加 `is-active`。
- 禁止在卡片内部再套 glass 卡片（用 `surface-raised` 分区代替）。

### Table

| 区域 | 规格 |
|---|---|
| 表头 | 40px，12px 全大写 `fg-subtle`，无背景，底部 1px divider |
| 行 | 52px，13px，hover `--bb-table-row-hover` |
| 数字列 | `.tabular`，右对齐 |
| 状态列 | 6px 圆点 + 文案，颜色随语义 |
| 空态 | 居中图标 + 一句说明 + 一个主操作，纵向 64px 留白 |

### Nav rail

宽 64px，图标 20px，选中项：左侧 2px 青色竖条 + `nav-item-active-bg` 圆角 10px 背景。折叠态只留图标，hover 出 200ms 的 tooltip。

### Dialog

宽度 480（表单）/ 640（详情），`dialog-bg` + 16px 圆角 + `shadow-lg`，遮罩 `overlay` + 8px 模糊。进入 180ms `ease-enter`，只做透明度 + 4px 上移。

### Toast

右上角，宽 360px，`surface-raised` 底，左侧 3px 语义色条，4s 自动消失，hover 暂停。

---

## 5. 动效

| Token | 值 | 用途 |
|---|---|---|
| `duration-fast` | 120ms | hover、开关、按钮按压 |
| `duration-base` | 180ms | 展开、tooltip、弹层 |
| `duration-slow` | 260ms | 页面切换、图表进入 |
| `ease-standard` | `cubic-bezier(.2,.8,.2,1)` | 绝大多数 |
| `ease-enter` | `cubic-bezier(.16,1,.3,1)` | 弹层进入 |

规则：

- 只动 `opacity` 和 `transform`，不动宽高与 `top/left`。
- 不做弹跳（no spring overshoot）、不做循环呼吸光效。
- 尊重 `prefers-reduced-motion`，全部降为 0ms。
- 进度条数值变化用 120ms 线性插值，不用数字滚动动画。

---

## 6. 图标

- 统一 `lucide-react`，尺寸 16（行内）/ 20（导航、按钮）/ 24（空态、页面标题）。
- 描边 1.5px；不用彩色图标，颜色跟随所在语义（默认 `fg-muted`，激活 `primary`）。
- 品牌图标（Ubuntu / Debian / Windows）单独放在卡片左上 40px 圆形底，底色为品牌色 12% 透明度。

---

## 7. 无障碍

- 键盘焦点必须可见：`outline: 2px solid var(--bb-ring)`，offset 2px，不依赖颜色变化。
- 图标按钮必须有 `aria-label`；状态不能只靠颜色（圆点 + 文案）。
- 正文对比度 ≥ 4.5:1，大字 ≥ 3:1；浅色主题单独校验。
- 对话框焦点锁定 + Esc 关闭；表格支持方向键行导航。
- 触控目标 ≥ 36px（移动只读视图 ≥ 44px）。

---

## 8. Do / Don't

| Do | Don't |
|---|---|
| 组件里写 `var(--bb-primary)` 或 `bg-primary` | 写 `#22D3EE` |
| 用 `--bb-border` 半透明描边 | 写死 `#2A2F38`，浅色主题下失效 |
| 用发光表达"正在运行" | 给所有卡片加 glow |
| 一屏一个主按钮 | 两个青色实心按钮并排 |
| 表格数字用 `.tabular` | 用比例字体排 MAC 地址 |
| 空态给下一步操作 | 只显示 "No data" |

---

## 9. 使用示例

```tsx
// 指标卡
<div className="glass p-5">
  <p className="text-xs uppercase tracking-wider text-fg-subtle">Boots today</p>
  <p className="tabular mt-2 text-2xl font-semibold text-primary">48</p>
  <p className="mt-1 text-xs text-fg-muted">+12% vs yesterday</p>
</div>

// 会话行状态
<span className="flex items-center gap-2 text-sm">
  <span className="dot bg-success" />
  <span>Booted</span>
  <span className="tabular text-xs text-fg-subtle">00:00:24</span>
</span>
```

```css
/* 自定义组件只用三层里的变量 */
.session-row {
  height: var(--bb-table-row-height);
  border-bottom: 1px solid var(--bb-table-divider);
}
.session-row:hover {
  background: var(--bb-table-row-hover);
}
```
