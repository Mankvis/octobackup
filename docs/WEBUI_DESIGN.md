# WebUI 前端设计方案（v1.0 定稿）— octobackup v0.3

> 文档状态：v1.0 定稿（已完成双模型起草与两轮交叉 Review 共识确认，可直接用于开发实现）
> 定稿日期：2026-12-20
> 协作记录：Claude Opus 5.5 起草 v1 → Gemini 4 Neon 审阅修订 v2 → Claude Opus 5.5 二轮严格复核 → 双方共识定稿 v1.0

---

## 目录

1. [设计定位与视觉技术栈](#1-设计定位与视觉技术栈)
2. [信息架构与页面交互设计](#2-信息架构与页面交互设计)
3. [后端 API 增量与支撑改造](#3-后端-api-增量与支撑改造)
4. [安全设计](#4-安全设计)
5. [工程结构、构建与 go:embed 集成](#5-工程结构构建与-goembed-集成)
6. [开发里程碑与双模型交叉 Review 共识记录](#6-开发里程碑与双模型交叉-review-共识记录)

---

## 1. 设计定位与视觉技术栈

### 1.1 产品定位与安全底线

**octobackup WebUI** 是一个面向个人开发者与自托管运维的**轻量运维仪表盘（Dashboard）**，通过 Go `go:embed` 内嵌于单二进制中，开箱即用。

**不可突破的安全与架构底线：**
- **只读配置模型**：延续 `./config:/config:ro` 与容器 `read_only: true` 约束，WebUI **不提供**修改 `config.yaml` 或写入 Token 的功能。
- **凭据零落盘、前端零持久化**：`GITHUB_TOKEN` / `GITEA_TOKEN` 永远不进入前端；`API_TOKEN` 仅在登录请求体中提交一次，浏览器端不存 `localStorage` / `sessionStorage` / URL。
- **最小信息暴露**：未鉴权状态仅展示计数摘要，私有仓库名、路径、错误详情、日志与源/目标详情严格要求鉴权后可见。
- **零外网依赖**：不加载任何外部字体、图标或 JS CDN，完全适配离线内网与 NAS 环境。

### 1.2 前端技术栈与精简依赖约束

| 维度 | 选型 | 说明 |
|------|------|------|
| 框架与构建 | **React 19 + TypeScript + Vite (`@vitejs/plugin-react`)** | 静态产物构建，最终 Docker 运行镜像不含 Node.js |
| UI 组件库 | **shadcn/ui**（Radix UI + Tailwind CSS v4） | 源码拷贝至 `web/src/components/ui/`，极简现代、可控零黑盒 |
| 路由 | **react-router v7** | 约 11KB gzip，可靠支持前进/后退与受保护路由跳转 |
| 图标 | **Lucide React**（内联 SVG） | 轻量、与 shadcn/ui 原生匹配 |
| 依赖克制 | **不引入** `@tanstack/react-table` 或任何图表库 | 表格直接使用 shadcn `Table` + 服务端分页排序，保持产物体积精简 |
| 色彩与主题 | Zinc 中性色基底 + 语义状态色；亮/暗色双主题 + 简体中文 / English 双语 | 仅在 `localStorage` 记忆 UI 主题与语言偏好 |
| 字体 | 系统无衬线 + 等宽字体栈（`font-sans` / `font-mono`） | 零外部网络请求 |

#### Tailwind CSS v4 + shadcn/ui CSS-First 配置要点（M2 实现强约束）
1. 在 `vite.config.ts` 使用官方 **`@tailwindcss/vite`** 插件，不再维护 v3 PostCSS 配置；
2. 入口样式 `web/src/index.css` 使用 `@import "tailwindcss";` 并以 `@theme inline` 与 `:root` / `.dark` CSS 变量定义 Zinc 语义色；
3. 暗色模式通过 `@custom-variant dark (&:where(.dark, .dark *));` 驱动，不使用 v3 的 `darkMode` JS 配置；
4. `web/components.json` 中 `tailwind.config` 留空字符串 `""`，`tailwind.css` 指向 `src/index.css`；
5. Radix UI 浮层定位依赖 DOM 内联 `style` 属性，配合 §4.2 的 CSP 规则开箱即用。

### 1.3 状态色与语义映射

```text
success / updated       → emerald-600 / emerald-400（暗色）
partial_success         → amber-600   / amber-400
failed                  → red-600     / red-400
running                 → blue-600    / blue-400 + animate-pulse
skipped / empty         → zinc-500    / zinc-400
archived                → slate-500   / slate-400
cancelled / interrupted → orange-600  / orange-400
```

---

## 2. 信息架构与页面交互设计

### 2.1 总体布局（Shell）

```text
┌──────────────────────────────────────────────────────────────────────┐
│ TopBar                                                               │
│ [🐙 octobackup v0.3.0]     [● 运行中/空闲]  [认证 Badge] [🌙] [中/EN] │
├──────────────┬───────────────────────────────────────────────────────┤
│ Sidebar      │ Main Content Area (max-w-6xl mx-auto p-6)             │
│              │                                                       │
│ ◉ Overview   │                                                       │
│ ◫ Repos      │                                                       │
│ ◷ Runs       │                                                       │
│ ▸ Logs       │                                                       │
│ ──────────── │                                                       │
│ ↪ Sign out   │                                                       │
└──────────────┴───────────────────────────────────────────────────────┘
```

- **TopBar**：Logo + 版本 `Badge`（来自 `meta.version`）、运行状态指示灯、认证态 `Badge`、主题切换 `Button`、语言切换 `DropdownMenu`。
- **Sidebar**：桌面端左侧固定（`w-56`），移动端（`< 768px`）折叠为顶栏菜单按钮打开的 `Sheet` 侧边抽屉。
- **路由表**：`/`（Overview）、`/repos`（Repositories）、`/runs`（Runs）、`/logs`（Logs）、`/login`（Login）。

### 2.2 总览（Overview）

```text
┌─── 实时运行横幅（仅 running == true 时显示）──────────────────────────┐
│  🔄 备份进行中 · incremental · 已耗时 01:24    run_id: 20261220-...   │
│  ██████████████░░░░░░  18 / 29 仓库（发现阶段 total==0 显示不定态条）  │
└──────────────────────────────────────────────────────────────────────┘

┌── KPI 卡片（grid-cols-2 lg:grid-cols-5）──────────────────────────────┐
│ ┌────────┐ ┌────────┐ ┌──────────────┐ ┌────────┐ ┌────────────────┐ │
│ │   29   │ │  27 ✓  │ │ 0 ⏭ (含1空仓)│ │  1 ✗   │ │    02:14:32    │ │
│ │ 总仓库  │ │ 已更新  │ │ 已跳过       │ │ 失败    │ │ 下次定时备份    │ │
│ └────────┘ └────────┘ └──────────────┘ └────────┘ └────────────────┘ │
└──────────────────────────────────────────────────────────────────────┘

┌── 源与目标概览（Card）─────────────┐ ┌── 快捷操作（Card）────────────┐
│ Sources                            │ │ [⚡ 立即增量备份]              │
│  • github-main (github) · 29 repos │ │ [🔍 强制全量校验 (--full)]     │
│ Targets (上次成功同步数)            │ │                               │
│  • oss-rclone (rclone) · 27 synced │ │ （运行中禁用并带 Tooltip；     │
│  • home-gitea (gitea)  · 27 synced │ │  全量触发前弹 AlertDialog）    │
└────────────────────────────────────┘ └───────────────────────────────┘
```

- **进度数据口径**：`active_run` 仅提供 `run_id` / `mode` / `started_at`；进度数值一律取自 `last_run.summary`（当 `last_run.status == "running"` 时），`completed = updated + skipped + empty + failed`。当 `total == 0`（枚举发现阶段）渲染不定态进度条，`total > 0` 渲染百分比进度条。
- **KPI 卡片中的 `empty`**：`summary.empty > 0` 时作为副文案并入「已跳过」卡片展示（如 `已跳过 0（含 1 空仓）`），避免 6 卡拥挤。
- **轮询策略**：页面可见时每 5 秒轮询 `GET /api/v1/status`（`running == true` 时提速至 2 秒）；切后台（`document.hidden`）自动暂停，恢复可见时立即刷新。
- **shadcn/ui 组件**：`Alert`、`Progress`、`Card`、`Badge`、`Button`、`AlertDialog`、`Tooltip`、`Skeleton`。

### 2.3 仓库列表（Repositories）

```text
┌── 筛选栏 ────────────────────────────────────────────────────────────┐
│ [🔍 搜索 owner/repo...] [源: All ▼] [状态: All ▼] [可见性: All ▼]     │
│                                                  共 29 条 · 第 1/1 页 │
└──────────────────────────────────────────────────────────────────────┘
┌── 仓库表格（shadcn Table）───────────────────────────────────────────┐
│ 仓库名                  源           状态       资产      最近成功    │
│ 🔒 alice/my-app         github-main  ● updated  Wiki LFS  12-20 03:02 │
│ 🌐 alice/public-tool    github-main  ● skipped  ─         12-19 03:00 │
│ 🌐 alice/broken-repo    github-main  ● failed   连续失败3 ─           │
│ 🌐 alice/old-repo       github-main  ● archived ─         12-10 03:00 │
└──────────────────────────────────────────────────────────────────────┘
```

- **默认排序**：服务端固定按 `(status == "failed" 优先, lower(full_name) 升序, source_id 升序)` 稳定排序，确保异常仓库置顶且跨源翻页不抖动。
- **详情抽屉（`Sheet`）**：点击行从右侧滑出，展示 `source_id`、`host`、`full_name`、`private`、`status`、`pushed_at`、`last_success_at`、`last_full_fetch_at`、`consecutive_failures`、`last_error`、`wiki_path`、`lfs_fetched`、`archive_path`。
- **一键复制恢复指引**（前端拼接 `data_dir` 与仓库路径）：
  - 正常仓库：`git clone <data_dir>/repos/<local_path> ./restored`
  - 归档仓库（`archive_path != ""`）：`git clone <data_dir>/archived/<archive_path> ./restored`

### 2.4 运行历史（Runs）

- 展示 `GET /api/v1/runs` 返回的最近 20 条记录（按 `started_at` 倒序），使用 `Accordion` 展开脱敏 `error` 详情，显示模式 `Badge`、耗时与摘要计数。

### 2.5 实时日志（Logs）

- 顶部工具栏：级别过滤 `Select`（ALL / DEBUG / INFO / WARN / ERROR）、关键词过滤 `Input`、「暂停/恢复」按钮、「清空视图」按钮、「滚到底部」按钮。
- 刷新机制：每 2 秒增量轮询 `GET /api/v1/logs?since=<last_seq>`（暂停或切后台即停）；若 `truncated == true` 显示顶部提示条「部分较早日志已被环形缓冲覆盖」。
- 日志中**保留仓库名**（如 `repository=alice/repo`，用于实际排错），但接口严格要求已鉴权访问，且所有凭据/Token/Base64 均经过脱敏。

### 2.6 未鉴权视图与全局错误/401 拦截规范

- **未鉴权视图**：
  - **已配置 `API_TOKEN`、未登录**：访问 `/repos`、`/runs`、`/logs` 自动跳转 `/login?next=<当前路径>`；访问 `/` 显示公开计数摘要与显著「登录」按钮，触发按钮隐藏。
  - **未配置 `API_TOKEN`（开放模式）**：直接显示 `/` 公开摘要及黄色 `Alert` 提示「未配置 `API_TOKEN`，处于脱敏只读摘要模式，手动触发与明细页已禁用」；`/repos`、`/runs`、`/logs` 显示配置提示卡片。
- **全局 API 拦截（统一封装在 `web/src/lib/api.ts`）**：
  - **Cookie 写请求自动加头**：所有 `POST` 请求自动附带 `X-Octobackup-Requested-With: 1`。
  - **`401 Unauthorized` 去抖跳转**：任何非 `/api/v1/auth/login` 接口收到 `401` 时，立即置全局 `redirecting` 去抖标记（防止并发轮询循环跳转）、停止所有轮询定时器、清空前端状态并 `window.location.replace('/login?next=' + encodeURIComponent(currentPath))`；登录页自身不触发此拦截。
  - **`409 Conflict`**：触发备份撞锁时展示清晰提示「已有备份任务正在运行（`run_id`），请稍后再试」。
  - **`429 Too Many Requests`**：登录或操作触发限流时读取 `Retry-After` 响应头，向用户明确提示剩余等待秒数。

---

## 3. 后端 API 增量与支撑改造

### 3.1 向后兼容既有端点

- `GET /healthz`：保持不变。
- `GET /status`、`POST /trigger`：100% 保持既有行为与 JSON 结构兼容；`authorized(req)` 统一兼容 `Authorization: Bearer <API_TOKEN>` 与 `octobackup_session` Cookie。

### 3.2 新增 `/api/v1/*` 端点

#### 1. `GET /api/v1/meta`（无需鉴权，严格最小暴露）
```json
{
  "version": "0.3.0",
  "auth_required": true,
  "authenticated": false,
  "webui_enabled": true
}
```
- `version` 取自 `internal/version.Number`（禁止硬编码）；
- `webui_enabled` 由服务端实际是否成功挂载 WebUI（`DistFS() != nil` 且存在 `index.html`）决定；
- 未鉴权响应**不暴露** `cron`、`next_run_at`、`data_dir` 或任何源/目标信息。

#### 2. `POST /api/v1/auth/login`（无需鉴权）
- 未配置 `API_TOKEN` 时直接返回 `403 Forbidden`。
- 请求体：`{"token": "<API_TOKEN>"}`（`MaxBytesReader` 限 1KB、`DisallowUnknownFields`）。
- 使用 `sha256 + subtle.ConstantTimeCompare` 校验；成功后颁发 32 字节 `crypto/rand`（base64url）会话 Token，写入内存会话表并返回：
  `Set-Cookie: octobackup_session=<token>; HttpOnly; SameSite=Strict; Path=/; Max-Age=86400`
  （满足 `req.TLS != nil` 或单值 `strings.EqualFold(strings.TrimSpace(req.Header.Get("X-Forwarded-Proto")), "https")` 时自动附加 `; Secure`）。
- 会话策略：**绝对过期 24 小时（不做滑动续期）**，进程重启后清空；活跃会话上限 **64 条**，写入时惰性清理过期项，满额时淘汰 `expiresAt` 最早的条目。

#### 3. `POST /api/v1/auth/logout`（Cookie 鉴权 + 防 CSRF 头）
- 从内存会话表删除当前会话并下发 `Max-Age=-1` 清除 Cookie，返回 `200 OK`。

#### 4. `GET /api/v1/status`（按鉴权分级，独立精简 DTO）
- **明确不内嵌整个 `state.Snapshot`**（避免每 2 秒轮询序列化全量 `repos` map），只返回独立 DTO：
  - **已鉴权**：
    ```json
    {
      "running": false,
      "active_run": null,
      "data_dir": "/data",
      "last_run": { "...state.Run..." },
      "recent_runs": [ "...最多 20 条..." ],
      "summary": { "total": 29, "updated": 27, "skipped": 0, "empty": 1, "failed": 1 },
      "sources": [
        { "id": "github-main", "type": "github", "repo_count": 29 }
      ],
      "targets": [
        { "id": "oss-rclone", "type": "rclone", "last_synced_count": 27 }
      ],
      "schedule": {
        "enabled": true,
        "cron": "0 3 * * *",
        "next_run_at": "2026-12-21T03:00:00+08:00"
      }
    }
    ```
    > 语义说明：`sources[].repo_count` 由遍历 `Snapshot.Repos` 按 `source_id` 聚合；`targets[].last_synced_count` 取自 `Snapshot.TargetCounts[id]`（表示最近一次成功同步计数，运行中不实时刷新）；进度条一律读 `last_run.summary`，**不修改 `backup.ActiveRun`**。
  - **未鉴权**：返回脱敏 allowlist 摘要（仅 `running`、`repo_count`、`last_run` 不含 `error`），不含 `sources`/`targets`/`data_dir`/`schedule`。

#### 5. `GET /api/v1/repos`（仅鉴权，否则 `401` / 未配 Token 返回 `403`）
- 查询参数：`source`、`status`、`private`（`true|false`）、`q`（`strings.Contains(strings.ToLower(full_name), strings.ToLower(q))`）、`page`（默认 `1`）、`page_size`（默认 `50`，最大 `200`）。
- 字段与 `state.Repository` 严格对齐：`key`、`source_id`、`host`、`full_name`、`private`、`status`、`pushed_at`、`last_full_fetch_at`、`last_success_at`、`consecutive_failures`、`last_error`、`local_path`、`wiki_path`、`lfs_fetched`、`archive_path`。
- 固定排序键：`(status == "failed" 优先, strings.ToLower(full_name) 升序, source_id 升序)`。

#### 6. `GET /api/v1/runs`（仅鉴权）
- 返回 `{"runs": [...]}`（`state.Snapshot.RecentRuns`，最多 20 条）。

#### 7. `GET /api/v1/logs`（仅鉴权）
- 查询参数：`since=<uint64>`、`level=<DEBUG|INFO|WARN|ERROR>`、`limit=<int>`（默认 `200`，最大 `500`）。
- 返回：`{"entries": [...], "next_seq": 1043, "truncated": false}`。

#### 8. `POST /api/v1/trigger`（仅鉴权；Cookie 鉴权需防 CSRF 头）
- 复用既有 `trigger` 逻辑，支持 `{"mode":"incremental"|"full"}`，返回 `202` 或 `409`。

#### 9. `/api/` 404 兜底
- 注册 `mux.HandleFunc("/api/", ...)`，任何未匹配的 `/api/*`（全方法）均返回 JSON `404 {"error":"not found"}`。

### 3.3 后端支撑改造（精确接线）

1. **`internal/scheduler/scheduler.go`**：
   - 新增 `*Scheduler`（或 `NextRun() *time.Time`），直接基于已解析的 `cron.Schedule.Next(time.Now())` 计算下次运行时间（`schedule.enabled == false` 时返回 `nil`），无需依赖 `clock.Entries()`；在 `main.go` 中先构造调度器供 `api.New` 读取，再在监听绑定后启动。
2. **`internal/logbuf/`**：
   - 共享结构体 `*Buffer`（`sync.RWMutex` + 容量 500 条循环数组 + 单调 `seq` + `redact *strings.Replacer`），`RingHandler` 持有 `*Buffer` 指针与当前派生 `attrs`/`groups`，完整安全实现 `Enabled`/`Handle`/`WithAttrs`/`WithGroup`。
   - 脱敏 `redact` 复用 `backup.New` 中 `addSecret` 的完整口径（原文 Token、`base64(user:token)`、URL query/path 转义变体），且**严禁在任何日志中记录 `octobackup_session` Cookie 值**。
3. **`cmd/octobackup/main.go` 与 `web.DistFS()` 接线**：
   - `main.go` 无条件导入 `github.com/Mankvis/octobackup/web` 并调用 `fsys := web.DistFS()`；
   - 若 `fsys == nil` 或 `fs.Stat(fsys, "index.html")` 失败，跳过挂载 WebUI 路由、输出一行 `WARN` 日志提示「WebUI 未嵌入或产物为空，仅提供 HTTP API」，并将 `/api/v1/meta` 的 `webui_enabled` 置为 `false`；
   - 不在 `config.yaml` 新增 `http.webui` 运行时开关，以编译 tag + `index.html` 存在性作为单一事实来源。

---

## 4. 安全设计

### 4.1 登录限流口径、Cookie 与 CSRF 防护

- **登录失败限流（明确无歧义口径）**：
  1. **单连接源限流**：限流键固定取 **`net.SplitHostPort(req.RemoteAddr)` 的 host 部分**（每分钟最多 10 次失败，超限返回 `429 Too Many Requests` + `Retry-After`）；
  2. **全局兜底限流**：叠加全局失败桶（每分钟最多 60 次失败），防止分布式或反代聚合下的暴力枚举；
  3. **明确不读取 `X-Forwarded-For` / `X-Real-IP`**（杜绝直连场景被客户端伪造头绕过限流）；在文档中明示「反代部署下失败限流按代理 IP 聚合」这一已知边界，对单管理员自托管场景完全可接受。
- **Cookie 与 CSRF**：
  - WebUI 使用 `HttpOnly; SameSite=Strict; Path=/` Cookie（HTTPS 或单值 `X-Forwarded-Proto: https` 时自动带 `Secure`）；
  - Cookie 鉴权的写端点（`POST /api/v1/trigger`、`POST /api/v1/auth/logout`）强制校验自定义请求头 `X-Octobackup-Requested-With: 1`；Bearer 鉴权请求不受此限制。

### 4.2 HTTP 安全响应头与 CSP

所有页面与静态资源统一设置：

```http
Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'
X-Frame-Options: DENY
X-Content-Type-Options: nosniff
Referrer-Policy: no-referrer
Permissions-Policy: camera=(), microphone=(), geolocation=()
```

- `style-src 'self' 'unsafe-inline'` 为 Radix UI / `@floating-ui` 动态行内 `style` 定位所必需；同时严格锁定 `script-src 'self'`、`object-src 'none'`、`base-uri 'self'`，彻底禁止内联脚本与 `eval`。
- `index.html` 与 `/api/*` 设置 `Cache-Control: no-store`；`/assets/*`（带内容哈希）设置 `Cache-Control: public, max-age=31536000, immutable`。

### 4.3 SPA Fallback 路由规则

- 显式注册所有 `/healthz`、`/status`、`/trigger`、`/api/v1/*` 路由 + `/api/` 全方法 JSON 404 兜底。
- `internal/webui` 挂载于 `/`：
  1. **仅允许 `GET` 与 `HEAD`**，其余方法（如 `POST /repos`）直接返回 `405 Method Not Allowed`（避免误吐 `index.html`）；
  2. 命中 `dist` 中存在的真实静态文件直接由 `http.FileServerFS` 返回；
  3. 含文件扩展名但不存在的路径（如 `/missing.js`）返回 `404 Not Found`；
  4. 其余无扩展名路径返回 `index.html`（`Cache-Control: no-store`）。

---

## 5. 工程结构、构建与 `go:embed` 集成

### 5.1 目录结构与 `web/embed.go`

将 `embed.go` / `stub.go` 置于 `web/` 根目录（与 `web/dist/` 同包，规避 Go `//go:embed` 禁止 `..` 父路径的编译限制）：

```text
octobackup/
├── .dockerignore                 # 排除 web/node_modules, web/dist, .git, data/
├── web/
│   ├── embed.go                  # //go:build webui  — package web; //go:embed all:dist
│   ├── stub.go                   # //go:build !webui — package web; DistFS() 返回 nil
│   ├── package.json
│   ├── package-lock.json
│   ├── vite.config.ts            # @tailwindcss/vite + @vitejs/plugin-react + dev proxy
│   ├── components.json           # shadcn/ui 配置（tailwind.config: "", css: src/index.css）
│   ├── tsconfig.json
│   ├── index.html
│   ├── public/favicon.svg
│   └── src/
│       ├── index.css             # @import "tailwindcss"; @custom-variant dark ...; Zinc 变量
│       ├── main.tsx
│       ├── App.tsx               # react-router v7 路由 + Layout
│       ├── lib/                  # api.ts（统一拦截 401/409/429 + CSRF 头）, i18n.tsx, utils.ts
│       ├── hooks/                # useMeta, useStatus, useRepos, useRuns, useLogs
│       ├── components/
│       │   ├── ui/               # shadcn/ui 组件源码
│       │   ├── layout/           # Shell, Sidebar, TopBar
│       │   └── ...               # StatusBadge, KpiCard, RepoDrawer, TriggerDialog
│       ├── pages/                # Overview, Repositories, Runs, Logs, Login
│       └── locales/              # zh.ts, en.ts
├── internal/
│   ├── api/                      # /api/v1/*、Session Cookie、限流、CSRF、/api/ 404
│   ├── logbuf/                   # Buffer + RingHandler（支持 WithAttrs/WithGroup）
│   ├── scheduler/                # Scheduler struct + NextRun()
│   └── webui/
│       ├── serve.go              # NewHandler(fs.FS) + CSP + 缓存头 + GET/HEAD SPA fallback
│       └── serve_test.go         # fstest.MapFS 单测，无需 npm build
└── deploy/
    └── Dockerfile                # 三阶段构建（node:22-alpine → golang:1.24-alpine -tags webui → alpine:3.21）
```

### 5.2 多阶段 Dockerfile 与 `.dockerignore`

```dockerfile
# Stage 1: Frontend build
FROM node:22-alpine AS frontend
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Stage 2: Go build
FROM golang:1.24-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /web/dist ./web/dist
RUN CGO_ENABLED=0 go build -tags webui -trimpath -ldflags="-s -w" -o /octobackup ./cmd/octobackup

# Stage 3: Runtime (lightweight Alpine, zero Node.js runtime)
FROM alpine:3.21
RUN apk add --no-cache git git-lfs rclone ca-certificates tzdata \
    && adduser -D -u 1000 octo \
    && mkdir -p /data /config \
    && chown -R octo:octo /data /config
COPY --from=builder /octobackup /usr/local/bin/octobackup
USER octo
# Convenience for interactive `docker exec` debugging as octo; runtime git commands pass `-c safe.directory=<dir>` directly.
RUN git config --global --add safe.directory '*'
VOLUME ["/data", "/config"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["octobackup"]
CMD ["serve", "--config", "/config/config.yaml"]
```

- **构建与测试分层**：
  - 默认 `go test -race ./...`（无 tag）：不依赖 Node/npm，极速跑通全部 Go 单测与 `internal/webui` 的 `MapFS` 单测；
  - 完整构建：`cd web && npm ci && npm run build && cd .. && go test -tags webui -race ./... && go build -tags webui ./cmd/octobackup`。

---

## 6. 开发里程碑与双模型交叉 Review 共识记录

### 6.1 开发里程碑（v0.3.0）

| 阶段 | 交付内容 |
|------|---------|
| **M1 后端增量与安全** | `internal/logbuf`（共享 `*Buffer` + `RingHandler` + 完整脱敏）、`scheduler.NextRun()`、`/api/v1/*` 全套端点（独立精简 `/status` DTO、登录双桶限流、64 会话上限、动态 `Secure` Cookie、CSRF 头校验、`/api/` 404）、`internal/webui`（CSP + GET/HEAD SPA fallback + `MapFS` 单测）、`main.go` 接线 |
| **M2 前端工程与核心页面** | `web/` 初始化（Vite + React 19 + TS + `@tailwindcss/vite` + shadcn/ui + Lucide + `react-router` v7）、`web/embed.go` & `stub.go`、统一 `lib/api.ts`（401/409/429 拦截）、Layout Shell（暗/亮色 + 中英双语）、Login、Overview、Repositories（含详情抽屉与一键恢复命令）、Runs、Logs |
| **M3 构建集成与验收** | `.dockerignore`、`deploy/Dockerfile` 三阶段构建、更新 `README.md` / `README_EN.md`、`npm run build` + `go test -tags webui -race ./...` + 端到端冒烟验证 |

### 6.2 双模型两轮交叉 Review 关键共识记录

| # | 议题 | 最终共识 |
|---|------|---------|
| 1 | **`go:embed` 路径与构建分层** | `web/embed.go`（`//go:embed all:dist`）+ `web/stub.go` 置于 `web/` 同包，消除 `..` 编译错误；`main.go` 校验 `DistFS() != nil && index.html 存在` 决定 `meta.webui_enabled`，不额外增加 `config.yaml` 开关 |
| 2 | **认证与防爆破 / CSRF** | WebUI 用 `HttpOnly; SameSite=Strict` Cookie（HTTPS 或单值 `X-Forwarded-Proto: https` 自动 `Secure`，24h 绝对过期，上限 64 会话）+ `X-Octobackup-Requested-With: 1` 防 CSRF；登录限流固定按 `RemoteAddr` host（10 次/分）+ 全局桶（60 次/分），绝不信任可伪造的 `X-Forwarded-For`；Bearer 鉴权保持 100% 向后兼容 |
| 3 | **API 精简与数据口径** | `/api/v1/meta` 未鉴权仅返 `version`/`auth_required`/`authenticated`/`webui_enabled`；`/api/v1/status` 返回独立 DTO 不内嵌全量 `Repos`；进度条读 `last_run.summary` 不改动 `ActiveRun`；`/api/v1/repos` 按 `(failed, lower(full_name), source_id)` 稳定排序分页 |
| 4 | **日志与实时性** | v0.3 用 `GET /api/v1/logs?since=<seq>` 2s 增量轮询（保住 `WriteTimeout: 15s` 与反代零配置）；日志保留仓库名便于排错，严格要求鉴权并复用 `backup` 完整脱敏规则 |
| 5 | **Tailwind v4 + shadcn/ui & 前端精简** | 使用 `@tailwindcss/vite` + CSS-first 配置 + 显式接受 `style-src 'self' 'unsafe-inline'`（锁定 `script-src 'self'`）；用 `react-router` v7 + shadcn `Table`，不引入重型表格/图表库；`lib/api.ts` 统一处理 `401` 去抖跳转、`409` 与 `429` 提示 |
