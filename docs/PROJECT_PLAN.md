# octobackup 项目规划文档（v1.0 定稿）

> 文档状态：v1.0 定稿（已完成双模型起草与两轮交叉 Review 共识确认）
> 定稿日期：2026-12-20
> 协作记录：Claude Opus 5.5 起草 v1 → Gemini 4 Neon 审阅修订 v2 → Claude Opus 5.5 二轮严格复核 → 双方共识定稿 v1.0

---

## 目录

1. [项目定位与目标](#1-项目定位与目标)
2. [工具调研与 GitHub 合规性分析](#2-工具调研与-github-合规性分析)
3. [功能规划与版本演进](#3-功能规划与版本演进)
4. [系统架构与核心设计](#4-系统架构与核心设计)
5. [技术选型](#5-技术选型)
6. [Docker 部署与配置设计](#6-docker-部署与配置设计)
7. [项目目录结构与开发路线图](#7-项目目录结构与开发路线图)
8. [双模型交叉 Review 关键共识记录](#8-双模型交叉-review-关键共识记录)

---

## 1. 项目定位与目标

### 1.1 核心定位

**octobackup** 是一个**轻量级、自托管、面向开源发布的 Git 仓库全量/增量备份与跨平台同步服务（Server）**，一期优先聚焦 **GitHub 稳健自动化灾备**，架构上原生支持演进为**多 Git 平台互备**（GitHub ↔ Gitea / Forgejo ↔ GitLab ↔ 网盘/对象存储）。

针对「账号访问异常、仓库误删或平台服务不可用」的灾备场景，它采用 **Source → 本地标准裸仓库 → 多 Target 分发** 的中心化架构：通过后台常驻服务（及单次 CLI）定时 + 按需拉取源平台仓库，安全持久化到本地，并可同步至 `rclone` 多云/网盘或其他 Git 平台，确保代码资产始终掌握在自己手中。

### 1.2 设计原则

- **数据安全高于一切（Safety First）**：绝不因上游访问异常、空响应、限流或挂载异常而反向误删已有备份；绝不在磁盘、命令行参数、日志或远程存储中泄露 Token；保留被 force-push 覆盖的历史提交对象。
- **最小依赖与工程克制**：单静态二进制 + 系统 `git`（后续按需集成 `rclone`），不引入重型数据库或微服务组件。
- **渐进演进**：MVP（v0.1）先稳定跑通「发现 → 全量/增量拉取 → 定时/手动触发 → 跨进程安全护栏 → Docker 部署」核心链路，后续版本再扩展多目标同步与非 Git 元数据备份。
- **无 UI 亦可清晰运维**：提供简洁安全的 HTTP API、单次运行 CLI、结构化日志与人类可读状态文件。
- **GitHub 友好**：低并发、请求节流、尊重 `Retry-After`、遇异常及时熔断，最大程度降低触发 GitHub 二级限流（Secondary Rate Limit）的风险。

### 1.3 一期 MVP（v0.1）范围

| 功能 | 说明 |
|------|------|
| 认证账号仓库发现 | 通过 `GET /user/repos` 枚举当前 PAT 所属账号的全部公开 + 私有仓库（含 Fork 与 Archived） |
| 仓库代码 + 基础元数据备份 | 首次克隆至同文件系统 `.tmp` 目录后原子替换；配置显式 refspec 与 `gc.pruneExpire=never`，后续执行增量 `git remote update`（含 `.github/workflows` 等 Actions 定义）；顺带落盘仓库基础元数据 `repo_meta.json` |
| 定时调度 + 手动触发 | 内置 Cron 调度（支持启动即运行一次以快速验证链路）；支持异步 HTTP `/trigger`（增量 / 强制全量）与 CLI `octobackup run --once` |
| 跨进程安全护栏 | `/data` 文件锁（`flock`）防跨进程并发冲突、磁盘剩余空间预检、单仓库超时、账号 401/403 与限流熔断、启动清扫遗留 `.tmp`、优雅退出 |
| 凭据零落盘 | 通过 `GIT_CONFIG_COUNT` 环境变量注入 `http.<host>.extraHeader`，支持 `*_TOKEN` 与 `*_TOKEN_FILE`（Docker Secrets），`.git/config`、`ps aux` 与日志中绝不泄露明文 Token |
| 基础 API、心跳与可观测性 | `/healthz`（健康检查）、`/status`（未鉴权仅返回汇总摘要）、`/trigger`（Bearer Token 鉴权）、心跳探活（Dead-Man's Switch，对接 Uptime Kuma / Healthchecks.io）、`slog` 日志、每仓原子落盘 `backup_state.json` |
| 多平台演进底座 | 代码层抽象 `Source` 与 `SyncTarget` 接口，本地按 `{host}/{owner}/{repo}.git` 组织、状态以 `{source_id}:{repo_id}` 为主键（v0.1 仅实现 GitHub 源，零负担支持未来多平台互备） |
| Docker 一键部署 | 非 root 多阶段构建镜像 + `docker-compose.yml`（含宿主机卷属主与内存建议） |

### 1.4 Non-Goals（一期明确不做）

- WebUI 管理面板（初期纯 Server + HTTP API + CLI）
- 多用户 SaaS / 多租户权限体系
- 非主仓库 Git 资产（如 Issues、PRs、Releases 附件、Wiki、Gists、Discussions、Actions Variables 等，详见 [3.1 备份内容全景清单](#31-备份内容全景清单具体备份什么) 的分期安排）
- GitHub 平台本身限制或瞬态产物：Actions Secrets 明文值（API 不可读）、Actions 构建日志/缓存、GitHub Packages/GHCR 镜像
- Webhook 实时事件驱动同步
- 自动一键回滚/恢复到新 GitHub 账号（文档提供标准 `git clone` / `git push` 恢复命令即可）

---

## 2. 工具调研与 GitHub 合规性分析

### 2.1 `ghorg` 合规性分析与选型结论

[ghorg](https://github.com/gabrie30/ghorg) 是常用的批量克隆工具，底层逻辑为「GitHub REST API 枚举仓库 + 并发调用 `git clone/fetch`」。

- **是否违反 GitHub 规则？—— 不会。**
  - GitHub 服务条款允许用户备份自己拥有或有权访问的仓库内容；使用官方 PAT 走标准 REST API 与 HTTPS Git 协议属于合法正常使用。
  - **真正触发平台限流的不是工具本身，而是请求模式**：短时间高并发拉取大量仓库触发 Secondary Rate Limit（HTTP 403/429）、反复使用失效 Token 重试、或频繁全量重拉大仓库。
  - 只要控制并发度（推荐 1~2）、增加仓库间抖动间隔、遵守 `Retry-After`、默认走增量更新并在异常时熔断，对平台非常友好且稳定。

- **为什么不封装 `ghorg`，而选择自研 `go-github` + `git`？**

| 维度 | 封装 `ghorg` | 自研 `go-github` + `os/exec git` |
|------|-------------|----------------------------------|
| 架构控制力 | 受限于外部 CLI 参数、输出格式与退出码 | 完全可控（细粒度错误隔离、按 `repo_id` 追踪改名、异常熔断、单仓状态落盘） |
| 凭据安全 | 需适配外部工具认证传参，难以保证零落盘 | 统一用 `GIT_CONFIG_COUNT` 环境变量注入，彻底杜绝 Token 落盘 |
| 数据保全 | 难以精细控制 refspec 与 `gc.pruneExpire` | 精确控制分支/标签拉取与历史对象保留 |
| 扩展能力 | 仅限 Git 仓库拉取 | 后续可平滑扩展 Wiki、Issues/PRs、Releases 与 Gitea Mirror |
| 实现成本 | 极低 | 低（核心发现 + clone/update 仅数百行 Go 代码） |

**结论**：直接基于 `google/go-github` + 系统 `git` 实现，不引入 `ghorg` 依赖层。

### 2.2 `rclone` 集成评估（网盘 / 对象存储同步）

`rclone` 支持 S3、Cloudflare R2、Backblaze B2、阿里云 OSS、腾讯云 COS、Google Drive、OneDrive、WebDAV 等数十种后端，适合作为异地备份通道（v0.2 交付）。

- **集成方式**：在本地 Git 备份完成后，通过统一的 `SyncTarget` 接口调用 `rclone` 子进程推送本地备份目录。
- **防反向清空与损坏覆盖设计**：
  1. **禁止无保护的裸 `rclone sync`**：若宿主机 Docker 卷挂载错误导致本地 `/data/repos` 为空，裸 `rclone sync` 会清空云端全部历史备份。
  2. **默认 `copy` 模式**：默认执行 `rclone copy`（只增/更新，绝不删除远端文件；注：仓库改名或本地移除后，远端会保留旧目录，属于只增模式的可预期行为，由用户按需手动整理）。
  3. **可选 `sync` 模式硬性护栏**：用户显式开启 `sync` 时，必须同时经过：
     - **前置熔断校验**：若本次本地有效仓库数为 0，或较上次成功备份骤降超过阈值（如 >50%），中止同步并告警；
     - **软删除归档**：自动附加 `--backup-dir <remote>/_archive/<timestamp>`，被覆盖或移除的旧文件进入时间戳归档目录而非直接销毁。
  4. **凭据隔离**：`rclone.conf` 只读挂载；因本地 `.git/config` 绝不含 GitHub Token，不会发生把 GitHub Token 二次同步泄露到网盘的风险。
  5. **网盘小文件限流说明**：`git fetch` 默认以 packfile 落盘，且为防篡改不执行破坏性 `git gc` 清理；对于对文件数或 API 频率敏感的网盘，v0.3 可提供 `git bundle` 单文件打包上传模式作为更优解。

### 2.3 多 Git 平台互相备份与镜像同步（GitHub ↔ Gitea / Forgejo ↔ GitLab）

通过 **「源平台（`Source`）→ 本地标准裸库（Canonical Store）→ 目标平台（`SyncTarget`）」** 的中心化中转架构，天然支持多种 Git 系统之间互相备份（例如 GitHub → 本地 + Gitea，以及自建 Gitea → 本地 + GitLab / 备用 GitHub）：

- **为什么走本地裸库中转，而不是源到目标直连？**
  1. **防级联失效**：源平台出现访问异常或宕机时，本地始终保留完整资产，随时可切换或重推至任意新平台；
  2. **一次拉取、多处分发**：1 次拉取同时分发至本地、`rclone` 网盘与多个 Git 镜像站，不重复消耗源站配额；
  3. **复杂度 $O(M+N)$ 而非 $O(M \times N)$**：新增一个 Git 平台只需分别实现其 `Source`（枚举 + 拉取认证）与 `SyncTarget`（建库 + 推送认证），不产生组合爆炸。
- **目标 Git 平台推送规范（v0.2 交付 Gitea / Forgejo，v0.3+ 扩展 GitLab / 备用 GitHub）**：
  1. 通过目标平台 API 检查仓库是否存在，不存在则自动创建，**强制保持私有属性一致（严禁将私有库创建为公开库）**；
  2. 由 `octobackup` 本地拉取后主动执行 `git push --all <target>` + `git push --tags <target>`（显式排除 `refs/pull/*`，且不依赖目标平台的 Pull Mirror，避免源站被封时镜像站异常）；
  3. 默认不加 `--prune`，避免上游异常删分支传导至镜像站。
- **多平台互备的防循环保护（Anti-Loop）**：
  - 严禁无边界的「双向自动同步」；每个同步任务显式声明 `source -> targets` 路由，并建议为推送目标配置**命名空间/组织隔离**（如推送到目标平台的 `backup-github/` 组织，或源端排除备份专用组织），彻底避免 A → B → A 的死循环与互相覆盖。

---

## 3. 功能规划与版本演进

### 3.1 备份内容全景清单（具体备份什么）

GitHub 账号被封后，除了代码本身，Wiki、Gists、Issues、Releases、Star 收藏等也会一并丢失。下表按资产类型明确 **哪些会被备份、以什么格式保存、分别在哪个版本落地、以及 GitHub 平台的硬限制**：

| 分类 | 资产项 | 具体内容 | 存储形式 | 规划版本 | 技术说明 / 平台限制 |
|------|--------|---------|---------|---------|---------------------|
| **Git 代码层** | **仓库主代码** | 全部分支（`refs/heads/*`）、全部标签（`refs/tags/*`）、完整 commit 历史（含私有、Fork、Archived） | 裸仓库 `repos/{host}/{owner}/{repo}.git/` | **v0.1** | 核心资产；含 `gc.pruneExpire=never`，防 force-push 抹除历史对象 |
| **Git 代码层** | **GitHub Actions 工作流定义** | 仓库内的 `.github/workflows/*.yml` 与自定义 Action 代码 | 随主仓库 Git 自动保存 | **v0.1** | 位于 Git 仓库内，主仓库备份即自动完整覆盖 |
| **Git 代码层** | **Git LFS 大文件** | 仓库引用的 LFS 真实二进制对象 | 裸仓库 `lfs/objects`（`git lfs fetch --all`） | **v0.2（可选）** | 单纯 `git clone` 仅含指针文件，需显式开启 LFS 开关（消耗额外带宽/空间） |
| **Git 代码层** | **仓库 Wiki** | 启用且非空的独立 Wiki 仓库 | 裸仓库 `repos/{host}/{owner}/{repo}.wiki.git/` | **v0.2** | 本质是独立 Git 仓库，实现成本极低 |
| **Git 代码层** | **个人 Gists** | 账号下公开 + 私有 Gist 代码片段 | 裸仓库 + 元数据 `gists/{gist_id}.git/` | **v0.2** | 很多开发者存脚本/笔记在 Gist，跨平台迁移时易遗漏；`GET /gists` + git clone 成本低 |
| **仓库元数据** | **仓库基础信息** | 名称、描述、Topics、Homepage、默认分支、私有属性、License、Fork 来源 | `metadata/{host}/{owner}/{repo}/repo_meta.json` | **v0.1** | **零额外 API 开销**（`GET /user/repos` 已返回），方便恢复与重建私有库 |
| **协作与发布** | **Issues** | 全部 Open/Closed Issues、评论、Labels、Milestones | `metadata/{host}/{owner}/{repo}/issues.json` | **v0.3** | 通过 REST API 分页增量拉取（`since` 参数）；正文内嵌图片附件按需下载 |
| **协作与发布** | **Pull Requests** | PR 标题/正文、评论、Review 记录、状态 | `metadata/{host}/{owner}/{repo}/pulls.json` | **v0.3** | 可选补充拉取未合并 PR 的 commits |
| **协作与发布** | **Releases 与附件** | Release 说明文字 + 上传的二进制包（Assets） | `metadata/{host}/{owner}/{repo}/releases/{tag}/` | **v0.3** | 附件体积可能很大，需提供 `latest_releases: N` 数量开关与体积上限控制 |
| **协作与发布** | **Discussions** | 社区讨论主题与回复 | `metadata/{host}/{owner}/{repo}/discussions.json` | **v0.3+（可选）** | 需走 GitHub GraphQL API，仅对启用 Discussions 的仓库生效 |
| **配置与 CI** | **Actions Variables / Secret 名称** | 仓库/环境级明文 Variables、Secret **名称清单**、分支保护规则 | `metadata/{host}/{owner}/{repo}/settings.json` | **v0.3+（可选）** | ⚠️ **GitHub API 永远不提供读取 Actions Secrets 明文值的接口**，仅能导出名称清单提醒用户自行保管 |
| **账号级资产** | **Starred 收藏列表** | 你 Star 过的所有仓库 URL、描述、时间 | `account/starred.json` | **v0.2** | 个人开发者高价值知识收藏清单，单一接口 `GET /user/starred` 即可导出 |
| **明确不备份** | **Actions 运行日志与缓存** | Workflow run logs、临时 Artifacts、Build Caches | — | **不做** | 属于瞬态构建产物（GitHub 默认 90 天自动过期），体积大且无长期归档价值 |
| **明确不备份** | **GitHub Packages / GHCR** | Docker 镜像、npm/Maven 包等 | — | **不做** | 属于 OCI/包仓库范畴，体量巨大，应由 `skopeo` 等专用工具同步 |

> **关键提示**：
> - 如果你最关心 **「仓库代码 + Actions 工作流脚本」**，**v0.1 已经 100% 覆盖**；
> - 如果你在意 **「Wiki / Gists / Star 列表 / LFS」**，这些都在 **v0.2**（成本很低，也可按你的优先级提前到 v0.1）；
> - 如果你在意 **「Issues / PRs / Releases 附件 / Actions Variables」**，涉及大量额外分页 API、附件体积控制与额外 PAT 只读权限，规划在 **v0.3** 按开关启用，避免拖慢 MVP 落地。

### 3.2 版本功能矩阵

| 功能模块 | v0.1（MVP） | v0.2（多目标与轻量资产） | v0.3+（完整协作资产与生态） |
|---------|-------------|------------------------|---------------------------|
| 个人账号仓库主代码（含 Actions `.github/workflows`）+ `repo_meta.json` | ✅ | | |
| 首次原子全量克隆 + 增量 `remote update` | ✅ | | |
| 显式 refspec + `gc.pruneExpire=never`（防篡改对象保留） | ✅ | | |
| 仓库改名追踪（按 `repo_id` 更新 remote URL，本地路径稳定） | ✅ | | |
| 跨进程 `flock` + 磁盘预检 + 启动 `.tmp` 清扫 + 熔断器 | ✅ | | |
| Cron 调度（默认启动首跑）+ 异步 HTTP `/trigger` + CLI `--once` | ✅ | | |
| HTTP `/healthz` + `/status`（按鉴权分级）+ Bearer Token | ✅ | | |
| `GIT_CONFIG_COUNT` 凭据零落盘（含 `*_TOKEN_FILE` Docker Secrets）+ 日志脱敏 | ✅ | | |
| 心跳探活 URL（Dead-Man's Switch，对接 Uptime Kuma / Healthchecks.io） | ✅ | | |
| `Source` / `SyncTarget` 抽象 + `{host}/{owner}/{repo}.git` + YAML Schema | ✅ | | |
| 非 root Docker 镜像 + Compose + 权限指引 | ✅ | | |
| `pushed_at` 智能跳过（v0.1 代码预留且默认关闭，带 7 天强制刷新兜底） | 预留（默认关） | 默认开 | |
| 指定 Organization 仓库发现（`orgs` 配置，含 404 熔断） | 配置预留 | ✅ | |
| 仓库 Wiki + 个人 Gists + Starred 列表导出 | | ✅ | |
| 仓库白名单 / 黑名单 / Fork / Archived 精细过滤 | | ✅ | |
| `orphan_repos: archive` 孤儿仓库归档模式 | | ✅ | |
| `rclone` 异地备份（默认 `copy` + 护栏 `sync`） | | ✅ | |
| Gitea / Forgejo 双向支持（同时作为 `Source` 与 `SyncTarget`，实现与 GitHub 互备） | | ✅ | |
| Webhook 通知（失败告警 / 备份摘要） | | ✅ | |
| 定期 `git fsck` 校验与临时目录安全自愈 | | ✅ | |
| Git LFS 对象备份（可选） | | ✅ | |
| GitLab / 备用 GitHub / Bitbucket 等多 Git 平台 `Source` & `SyncTarget` | | | ✅ |
| Issues / PRs / Releases（含 `latest_releases` 数量与体积上限）/ Discussions / Actions Variables | | | ✅ |
| 高阶认证（GitHub App）与可选 GitHub User Migration API 月度整包冷归档 | | | ✅ |
| `git bundle` 单文件归档模式（适配网盘） | | | ✅ |
| 多账号编排与轻量只读状态页（可选 WebUI） | | | ✅ |

### 3.3 仓库发现与 PAT 权限要求

- **正确端点**：个人仓库必须调用 **`GET /user/repos`**（默认 `affiliation=owner`，支持自动分页），绝不使用 `/users/{username}/repos`（后者即便携带 PAT 也仅返回公开仓库）。
- **最小权限 PAT 指引**：
  - **v0.1 首选 Fine-grained PAT**：选择 `All repositories`，仅授予只读权限 `Contents: Read-only` 与 `Metadata: Read-only`，即使泄露也无法修改或删除仓库。
  - **后续扩展权限按需叠加**（均为 `Read-only`）：备份 Issues/PRs 需加 `Issues: Read` / `Pull requests: Read`；备份 Actions Variables 需加 `Variables: Read` / `Actions: Read`；备份 Gists 需 Classic PAT `gist` 权限或账号级对应权限。
  - **注意（v0.2 Organization 场景）**：Fine-grained PAT 访问组织仓库需对应 Organization 管理员开启并审批 PAT 策略；如组织未开放，可使用 Classic PAT（`repo` 权限，文档中明确提示其包含写权限风险）。

### 3.4 增量备份、防篡改与一致性机制

1. **裸仓库初始化与防篡改对象保留**：
   - 首次克隆先拉取至同文件系统兄弟目录 `<dest>.tmp`（确保 `os.Rename` 原子性，不跨文件系统），成功后写入配置再原子重命名：
     ```bash
     git clone --bare <clean-url> <dest>.tmp
     git -C <dest>.tmp config --replace-all remote.origin.fetch '+refs/heads/*:refs/heads/*'
     git -C <dest>.tmp config --add remote.origin.fetch '+refs/tags/*:refs/tags/*'
     git -C <dest>.tmp config fetch.pruneTags false
     git -C <dest>.tmp config gc.pruneExpire never
     ```
   - **增量更新**：执行 `git -C <dest> remote update`（**默认不加 `--prune`**）。
   - **Force-Push 与删除分支语义（显式设计取舍）**：
     - `+refs/heads/*:refs/heads/*` 表示**本地分支指针跟随上游更新**，但配合 `gc.pruneExpire=never` 且不主动执行破坏性 `git gc`，**被上游 force-push 覆盖或被删除分支对应的历史提交对象均会完整保留在本地对象库中**（即「指针镜像、对象保全」）。
     - 代价是本地仓库体积只增不减，这与个人冷备防误删/防篡改的核心诉求完全一致；用户如有回收空间需求可手动清理。
   - **空仓库处理**：不依赖 GitHub API 的 `size == 0` 判空（KB 取整存在误判小仓库风险）；一律正常尝试 `git clone --bare`，若远端无 refs 则标记状态为 `empty` 并视作成功。
2. **`pushed_at` 智能跳过与周期性全量刷新兜底**：
   - **v0.1 默认 `skip_unchanged: false`**：定时增量每次均执行轻量级 `git remote update`（无变更时仅一次极低开销的协议协商），保证零漏同步。
   - **当开启 `skip_unchanged: true` 时（推荐大仓库数量场景及 v0.2 默认）**：
     - 仅在同时满足以下 3 个条件时跳过该仓库的 `remote update`：
       1. 本轮枚举读到的 `pushed_at` 与 `backup_state.json` 中**上次 fetch 成功后**记录的 `pushed_at` 一致；
       2. 本地 bare 目录存在且包含有效 `HEAD`/refs；
       3. 距上次真实 fetch 时间 `last_full_fetch_at` 未超过 `force_refresh_every`（默认 `168h` / 7 天）。
     - 每仓库只有在**本次 fetch 成功后**才回写新的 `pushed_at` 与 `last_full_fetch_at`，杜绝中途崩溃导致状态与磁盘不一致。
   - **按需强制全量**：通过 `POST /trigger`（`{"mode":"full"}`）或 `octobackup run --once --full`，忽略跳过缓存对全部仓库执行真实拉取；v0.2 起叠加 `git fsck --no-dangling` 完整性校验。
3. **损坏自愈（绝不先删后拉，v0.2）**：
   - 当某仓库校验失败或连续失败达阈值时，先克隆到同文件系统 `<dest>.repair.tmp`，**确认新克隆完整成功后**，将旧目录移入 `/data/corrupted/{repo_id}-{timestamp}/`（按仓库最多保留最近 3 份，超限清理最早受损副本）再原子替换新目录。
4. **仓库改名与跨平台主键设计**：
   - `backup_state.json` 以 **`{source_id}:{repo_id}`**（如 `github-main:123456789`）为复合主键，既防止跨平台数字 ID 冲突，又解耦 `full_name` 与 `local_path`。
   - v0.1 检测到同一主键的 `full_name` 变更时：自动更新该裸仓库的 `remote.origin.url` 并刷新状态中的 `full_name`，**保持本地目录路径 `local_path` 不变**，零风险避免移动目录引发的并发与远端重复问题。

---

## 4. 系统架构与核心设计

### 4.1 整体模块划分

```
┌─────────────────────────────────────────────────────────────────────────┐
│                         octobackup (serve / cli)                        │
│                                                                         │
│  ┌───────────┐   ┌──────────────────┐   ┌─────────────────────────────┐ │
│  │ Scheduler │──▶│                  │   │        GitSource Pool       │ │
│  │  (cron)   │   │   BackupRunner   │──▶│  (Source iface:             │ │
│  └───────────┘   │  (flock + Disk   │   │   v0.1 github;              │ │
│                  │   Precheck +     │   │   v0.2 gitea/forgejo;       │ │
│  ┌───────────┐   │  CircuitBreaker  │   │   v0.3 gitlab/...)          │ │
│  │ HTTP API  │──▶│  + Heartbeat)    │   └──────────────┬──────────────┘ │
│  │ /healthz  │   └────────┬─────────┘                  ▼                │
│  │ /status   │            │             ┌─────────────────────────────┐ │
│  │ /trigger  │            │             │      PostSync Pipeline      │ │
│  └───────────┘            │             │  (SyncTarget iface:         │ │
│                           ▼             │   v0.2 rclone / gitea;      │ │
│                  ┌────────────────┐     │   v0.3 gitlab / github...)  │ │
│                  │   StateStore   │     └─────────────────────────────┘ │
│                  │ (per-repo JSON │                                     │
│                  │  atomic write) │                                     │
│                  └────────────────┘                                     │
└─────────────────────────────────────────────────────────────────────────┘
         │                                               │
  Git Platform APIs                             Local Canonical Store
 (GitHub / Gitea / ...)                     /data/repos/{host}/{owner}/
```

**关键运行护栏：**
- **跨进程 Single-Flight 文件锁**：在 `/data/.octobackup.lock` 上使用 OS 级 `flock`，由常驻 `serve` 与 `docker exec octobackup run --once` 共享，彻底杜绝跨进程并发写同一目录；进程内状态标记作为快速路径：
  - Cron 撞锁时跳过本次执行并记录日志；
  - HTTP `POST /trigger` 撞锁时立即返回 `409 Conflict`（响应体含当前 `run_id` 与 `retry_after` 建议）；
  - CLI `run --once` 撞锁时明确输出提示并以非零码退出。
- **启动/运行前清扫与磁盘预检**：
  - 成功获取 `flock` 后，首先扫描清理 `/data/repos` 下因上次 `SIGKILL`/断电遗留的 `*.tmp` 与 `*.repair.tmp` 目录；
  - 检查 `/data` 所在分区剩余可用空间，低于 `min_free_disk_mb`（默认 `1024` MB）时中止本轮并输出 `ERROR` 日志，避免写到一半 `ENOSPC`。
- **异常熔断器（Circuit Breaker）**：
  - 枚举阶段遇 `401 Unauthorized` / `403 Forbidden`（Token 失效或账号异常），立即熔断；
  - 本次枚举返回 `0` 个仓库但历史状态曾有仓库，立即熔断；
  - 连续 `N` 个仓库（默认 3 个）因 `429` / `Retry-After` 限流耗尽重试预算，立即熔断本轮，避免持续撞限流；
  - （v0.2）`GET /orgs/{org}/repos` 返回 `404` 视为配置错误，立即中止并报清晰诊断信息；
  - 任意熔断触发后，**严禁执行下游 `SyncTarget`（如 `rclone`）或清理动作**，完整保留现有备份。
- **优雅退出（Graceful Shutdown）**：监听 `SIGINT` / `SIGTERM`，通过 `context.Context` 取消子进程、清理当前 `.tmp`、等待正在写入的 state 完成原子落盘并释放 `flock` 后退出。

### 4.2 无 WebUI 时的交互与运维方式

| 场景 | 方式 | 说明 |
|------|------|------|
| 健康检查 | `GET /healthz` | 无鉴权，仅返回 `{"status":"ok"}`，供 Docker `HEALTHCHECK` 使用 |
| 查询状态 | `GET /status` | **已配 `API_TOKEN`**：需 Bearer 鉴权，返回运行态、汇总摘要及各仓库状态；**未配 `API_TOKEN`**：仅返回运行态与数量汇总，**隐藏仓库名与错误详情**防止信息泄露 |
| 手动触发备份 | `POST /trigger` | 异步返回 `202 Accepted` + `{"run_id":"..."}`；Body 可选 `{"mode":"incremental"\|"full"}`；运行中返回 `409 Conflict` |
| 单次 CLI 执行 | `octobackup run --once [--full]` | 与 `serve` 共用核心引擎与 `flock`，适合按需手动全量或配合宿主机 cron |
| 查看实时日志 | `docker logs -f octobackup` | `slog` 结构化输出，自动脱敏敏感信息 |
| 恢复单个仓库 | `git clone /data/repos/github.com/{owner}/{repo}.git ./restored` | 标准 Git 命令即可完整还原全部分支与标签 |
| 静默失效监控 | 配置 `heartbeat.url` / `failure_url` | 每次运行结束向 Uptime Kuma / Healthchecks.io 发心跳，防容器挂死漏备份 |

### 4.3 本地目录与状态文件结构

```
/data/
├── .octobackup.lock                ← 跨进程 flock 互斥锁文件
├── repos/
│   └── {host}/                     ← 按平台域名隔离（如 github.com / git.example.com），支持多平台互备
│       └── {owner}/
│           ├── repo-a.git/         ← 主仓库裸库（含全部分支/标签与 .github/workflows）
│           ├── repo-a.wiki.git/    ← v0.2：Wiki 裸库（启用且非空时存在）
│           └── repo-b.git/
├── metadata/
│   └── {host}/
│       └── {owner}/
│           └── repo-a/
│               ├── repo_meta.json  ← v0.1：仓库基础元数据（描述/Topics/私有属性等）
│               ├── issues.json     ← v0.3：Issues & Comments（按需开启）
│               ├── pulls.json      ← v0.3：Pull Requests & Reviews（按需开启）
│               └── releases/       ← v0.3：Releases 说明与附件（按需开启）
├── gists/                          ← v0.2：个人 Gists 裸库与元数据
├── account/
│   └── starred.json                ← v0.2：Star 收藏列表
├── backup_state.json               ← 每仓库完成即原子写入的状态文件
└── corrupted/                      ← v0.2 自愈时保留的旧受损副本（/data/corrupted/{source_id}-{repo_id}-{ts}/，上限 3 份）
```

- **状态落盘策略**：**每完成一个仓库（成功/跳过/失败）即原子更新一次 `backup_state.json`**（临时文件 → `fsync` → `os.Rename`），而非仅在整轮结束时写入，确保容器 OOM 或意外中止时仍保留精确进度与失败现场；同时保留最近 20 次 `recent_runs` 汇总。

```json
{
  "schema_version": 1,
  "last_run": {
    "run_id": "20261220-030000-a1b2",
    "mode": "incremental",
    "status": "partial_success",
    "started_at": "2026-12-20T03:00:00+08:00",
    "finished_at": "2026-12-20T03:02:14+08:00",
    "summary": { "total": 42, "updated": 3, "skipped": 38, "empty": 0, "failed": 1 }
  },
  "recent_runs": [],
  "repos": {
    "github-main:123456789": {
      "source_id": "github-main",
      "host": "github.com",
      "repo_id": "123456789",
      "full_name": "alice/my-project",
      "private": true,
      "local_path": "github.com/alice/my-project.git",
      "pushed_at": "2026-12-19T18:20:00Z",
      "last_full_fetch_at": "2026-12-20T03:00:12+08:00",
      "last_success_at": "2026-12-20T03:00:12+08:00",
      "consecutive_failures": 0,
      "last_error": ""
    }
  }
}
```

### 4.4 凭据安全与 HTTP 硬化

- **凭据加载方式（兼容 Docker Secrets）**：所有 Token 均支持**环境变量**（如 `GITHUB_TOKEN`、`API_TOKEN`）与**凭据文件环境变量**（如 `GITHUB_TOKEN_FILE=/run/secrets/github_token`、`API_TOKEN_FILE`），禁止写入 `config.yaml`。
- **Git 认证主方案（`GIT_CONFIG_COUNT` 环境变量注入）**：
  - 仓库 remote URL 始终保持纯净无凭据格式（如 `https://github.com/owner/repo.git` 或 `https://git.example.com/owner/repo.git`）。
  - 执行 `git` 子进程时，按对应 `Source` / `Target` 的主机域名与凭据在内存中即时计算 `base64(username + ":" + token)`，仅通过子进程环境变量注入（**要求 Git ≥ 2.31**）：
    ```text
    GIT_TERMINAL_PROMPT=0
    GIT_CONFIG_COUNT=1
    GIT_CONFIG_KEY_0=http.https://github.com/.extraHeader
    GIT_CONFIG_VALUE_0=AUTHORIZATION: basic <base64>
    ```
  - **关键安全约束**：
    1. `GIT_CONFIG_KEY_0` 中的 URL 前缀须精确匹配 remote URL（含尾部 `/`）；
    2. 启动子进程前**显式移除环境变量** `GIT_TRACE`、`GIT_TRACE_PACKET`、`GIT_TRACE_CURL`、`GIT_CURL_VERBOSE`，防止 Git 将 Authorization Header 打印进 stderr；
    3. 无需创建临时脚本文件，兼容只读容器根文件系统，且 `.git/config` 与 `ps aux` 均零泄露；
    4. 子进程输出写入日志或 `last_error` 前仍统一经过 Token / Base64 字符串脱敏。
  - *(降级备选方案，仅作文档备忘)*：若未来需兼容旧版 Git（< 2.31），可使用 `GIT_ASKPASS` 无状态脚本（权限必须为 `0700`、带 `#!/bin/sh` shebang、脚本内仅引用环境变量不写明文，并正确响应 Git 的 username/password 两次询问）。
- **HTTP 服务安全硬化**：
  - 显式设置 `net/http.Server` 超时（`ReadHeaderTimeout: 5s`、`ReadTimeout: 10s`、`WriteTimeout: 15s`、`IdleTimeout: 60s`）防慢速连接攻击。
  - 通过环境变量 `API_TOKEN` 启用 Bearer Token 认证（`crypto/subtle.ConstantTimeCompare`）；若监听地址非 loopback 且未设置 `API_TOKEN`，启动时打印明显 `WARN` 并自动对 `/status` 启用摘要脱敏模式。

### 4.5 并发、超时与限流策略

- **默认并发度**：`max_concurrency: 2`（推荐 2~3，上限建议不超过 5）。
- **请求节流**：仓库间增加可配置间隔（默认 `request_interval: 500ms` + 少量随机抖动）。
- **超时控制**：单仓库 git 操作默认超时 `repo_timeout: 15m`（可配），与大仓库内存规划联动。
- **退避重试**：遇临时网络错误或 `429` / `403` 二级限流，优先尊重 `Retry-After` / `X-RateLimit-Reset` 头，否则指数退避（最多 3 次）；遇 `401` 认证失效立即熔断不重试。

---

## 5. 技术选型

### 5.1 编程语言：Go（1.24+）

- 单静态二进制（`CGO_ENABLED=0`），跨平台分发简单（Linux amd64/arm64、macOS）。
- goroutine + `context.Context` + `os/exec` 管控并发子进程、超时与优雅退出简洁可靠。
- `google/go-github` 生态成熟，无运行时版本与依赖冲突。

### 5.2 核心依赖

| 用途 | 选型 | 说明 |
|------|------|------|
| GitHub API | `google/go-github`（最新稳定主版本） | 覆盖 `/user/repos`、分页、限流头解析 |
| HTTP 服务 | 标准库 `net/http`（Go 1.22+ 路由） | 3 个端点，显式配置超时，零框架依赖 |
| Cron 调度 | `robfig/cron/v3` | 标准 5 段 cron 表达式，轻量成熟 |
| 跨进程锁 | `github.com/gofrs/flock`（或 `golang.org/x/sys/unix`） | `/data/.octobackup.lock` 跨进程互斥 |
| 配置解析 | `gopkg.in/yaml.v3` | YAML 配置 + 环境变量注入敏感凭据 |
| 日志 | 标准库 `log/slog` | 结构化 JSON/Text 日志，零外部依赖 |
| Git 执行 | 系统 `git`（≥ 2.31，`os/exec`） | 稳定性、大仓库与 packfile 协商远优于 `go-git` |
| 状态存储 | JSON 文件（抽象 `StateStore` 接口） | MVP 零依赖可读；未来如需复杂查询可无缝切换纯 Go SQLite（`modernc.org/sqlite`，保持 `CGO_ENABLED=0`） |

---

## 6. Docker 部署与配置设计

### 6.1 容器镜像设计

采用多阶段构建，以**非 root 用户（UID 1000）**运行，内置健康检查与 `safe.directory`：

```dockerfile
# Stage 1: Build
FROM golang:1.24-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /octobackup ./cmd/octobackup

# Stage 2: Runtime
# 体积预计约 45~60MB（MVP 含 git ≥ 2.31）；v0.2 集成 rclone 后约 90~120MB
FROM alpine:3.21
RUN apk add --no-cache git ca-certificates tzdata \
    && adduser -D -u 1000 octo \
    && mkdir -p /data /config \
    && chown -R octo:octo /data /config
COPY --from=builder /octobackup /usr/local/bin/octobackup
USER octo
RUN git config --global --add safe.directory '*'
VOLUME ["/data", "/config"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["octobackup"]
CMD ["serve", "--config", "/config/config.yaml"]
```

### 6.2 Docker Compose 部署示例与权限指引

> **前置准备（Bind Mount 权限）**：容器默认以 UID `1000`（`octo`）运行。使用宿主机目录挂载前，请先确保目录属主可写：
> ```bash
> mkdir -p ./data ./config && sudo chown -R 1000:1000 ./data ./config
> ```
> 若宿主机当前用户 UID 非 1000，可在 Compose 中取消注释 `user: "${UID:-1000}:${GID:-1000}"`；或直接使用 Docker Named Volume（首次创建会自动继承容器内 `/data` 属主）。
>
> **资源建议**：宿主机环境需 Git ≥ 2.31（镜像已内置）；建议为容器分配 **≥ 512MB 内存**（若存在数百 MB 以上的超大仓库，建议 ≥ 1GB 以避免 `git` pack 阶段 OOM）。

```yaml
services:
  octobackup:
    image: ghcr.io/your-org/octobackup:latest
    container_name: octobackup
    restart: unless-stopped
    # 如宿主机 UID/GID 非 1000，可取消注释覆盖容器运行用户：
    # user: "${UID:-1000}:${GID:-1000}"
    ports:
      # 宿主机侧仅绑定 127.0.0.1；容器内部监听 0.0.0.0:8080 才能正常通过端口映射访问
      - "127.0.0.1:8080:8080"
    volumes:
      - ./config:/config:ro
      - ./data:/data
      # 也可改用 named volume 避免属主配置：
      # - octobackup_data:/data
      # v0.2 启用 rclone 时按需只读挂载：
      # - ./rclone.conf:/home/octo/.config/rclone/rclone.conf:ro
    environment:
      - GITHUB_TOKEN=${GITHUB_TOKEN}
      - API_TOKEN=${API_TOKEN}
      - TZ=Asia/Shanghai
```

### 6.3 配置文件示例（`config.yaml`）

> 将随仓库提供 `docs/config.schema.json`，在 `config.yaml` 首行声明 `# yaml-language-server: $schema=...` 即可在 VS Code 等编辑器中获得自动补全与类型校验。

```yaml
# yaml-language-server: $schema=./config.schema.json

# 源平台列表（v0.1 实现 type: github；v0.2 扩展 gitea/forgejo；v0.3+ 扩展 gitlab 等）
sources:
  - id: "github-main"
    type: "github"
    token_env: "GITHUB_TOKEN"      # 也自动识别 GITHUB_TOKEN_FILE（Docker Secrets）
    affiliation: "owner"           # owner | owner,collaborator | owner,organization_member
    orgs: []                       # v0.2 支持（v0.1 非空时启动校验明确报错提示）
    include_forks: true
    include_archived: true
    targets: []                    # v0.2 填写需要同步的 target id（如 ["oss-rclone", "home-gitea"]）

  # v0.2 多平台互备示例（把自建 Gitea 也作为备份源）：
  # - id: "home-gitea-src"
  #   type: "gitea"
  #   base_url: "https://git.example.com"
  #   token_env: "GITEA_TOKEN"
  #   exclude_orgs: ["backup-github"]  # 防循环：排除专门存放 GitHub 镜像的组织
  #   targets: ["oss-rclone"]

backup:
  data_dir: "/data"                # 仓库保存在 /data/repos/{host}/{owner}/，状态在 /data/backup_state.json
  max_concurrency: 2               # 推荐 2~3
  request_interval: "500ms"        # 仓库间请求节流间隔
  repo_timeout: "15m"              # 单仓库最大执行时间
  min_free_disk_mb: 1024           # 运行前磁盘最小剩余空间预检（MB）
  skip_unchanged: false            # v0.1 默认 false（每次轻量 remote update）；开启后受 force_refresh_every 兜底
  force_refresh_every: "168h"      # 开启 skip_unchanged 时，超过 7 天强制执行一次真实 fetch
  prune_refs: false                # 默认不删除上游已删除的分支/标签
  orphan_repos: "keep"             # v0.1 仅支持 keep（v0.2 扩展 archive）

schedule:
  enabled: true
  cron: "0 3 * * *"                # 每天凌晨 3 点执行增量备份
  run_on_startup: true             # 默认启动后立即执行一次，便于首次部署即刻验证全链路

http:
  enabled: true
  bind_addr: "0.0.0.0:8080"        # 容器内监听 0.0.0.0；非容器本机运行可改为 127.0.0.1:8080
  # API Bearer Token 通过环境变量 API_TOKEN / API_TOKEN_FILE 传入

heartbeat:
  # Dead-Man's Switch 心跳探活（v0.1 即支持，可对接 Uptime Kuma Push / Healthchecks.io）
  url: ""                          # 备份成功时 GET
  failure_url: ""                  # 备份失败或熔断时 GET

log:
  level: "info"                    # debug | info | warn | error
  format: "text"                   # text | json

# v0.2 预留：多目标分发（rclone / Gitea / Forgejo / GitLab / 备用 GitHub）
targets: []
# - id: "oss-rclone"
#   type: "rclone"
#   mode: "copy"                   # copy（推荐默认）| sync（强制附带熔断与 backup_dir）
#   remote: "myoss:bucket/octobackup"
#   backup_dir: "myoss:bucket/octobackup_archive"
#   extra_flags: ["--transfers=4", "--checksum"]
# - id: "home-gitea"
#   type: "gitea"
#   base_url: "https://git.example.com"
#   token_env: "GITEA_TOKEN"
#   target_owner: "backup-github"  # 命名空间隔离，防多平台互备循环
#   visibility: "source"           # source（默认，私有库严禁变公开）| private

notifications:
  webhook:
    enabled: false
    url: ""
    on_failure_only: true
```

---

## 7. 项目目录结构与开发路线图

### 7.1 项目目录结构

```
octobackup/
├── cmd/
│   └── octobackup/
│       └── main.go              # CLI 入口（serve / run --once / version）
├── internal/
│   ├── config/                  # 配置加载、*_FILE Docker Secrets、严格校验
│   ├── source/                  # Source 接口（v0.1: github；v0.2: gitea/forgejo；v0.3: gitlab）
│   ├── gitcmd/                  # git 子进程封装（GIT_CONFIG_COUNT、脱敏、超时、clone/update）
│   ├── backup/                  # BackupRunner（flock、磁盘预检、并发池、熔断器、.tmp 清扫、心跳）
│   ├── state/                   # StateStore 接口与每仓原子 JSON 实现（{source_id}:{repo_id}）
│   ├── target/                  # SyncTarget 接口（v0.2: rclone / gitea；v0.3: gitlab / github）
│   ├── scheduler/               # Cron 调度封装
│   └── api/                     # HTTP 服务（超时硬化、/healthz, /status, /trigger + Bearer）
├── docs/
│   ├── PROJECT_PLAN.md          # 项目规划文档（本文件）
│   ├── config.example.yaml      # 带完整注释的配置示例
│   └── config.schema.json       # YAML Schema（支持 IDE 自动补全与校验）
├── deploy/
│   ├── Dockerfile
│   └── docker-compose.yml
├── .github/
│   ├── workflows/               # CI（test/lint/build）与 Release（amd64/arm64 镜像推送 ghcr.io）
│   └── ISSUE_TEMPLATE/
├── go.mod
├── go.sum
├── README.md
├── SECURITY.md
└── LICENSE                      # MIT
```

### 7.2 分阶段里程碑

#### Phase 1：MVP（v0.1）—— 安全可靠的本地备份服务（预计 1.5 ~ 2 周）
- [ ] **M1 脚手架与配置**：Go module、CLI 子命令（`serve` / `run --once` / `version`）、`sources:` 配置与 `*_FILE` Docker Secrets、JSON Schema、`slog` 初始化
- [ ] **M2 源抽象与核心 Git 引擎**：`source.Source` 接口与 `github` 实现（`GET /user/repos` 分页发现、落盘 `repo_meta.json`）、`gitcmd`（`GIT_CONFIG_COUNT` 零落盘认证、清 `GIT_TRACE*`、输出脱敏、同盘 `.tmp` 原子 clone、显式 refspec + `gc.pruneExpire=never`、空仓库兼容）
- [ ] **M3 护栏、状态与调度**：跨进程 `flock`、启动 `.tmp` 清扫、磁盘空间预检、Worker Pool 限流、账号/限流熔断器、每仓原子写 `backup_state.json`（`{source_id}:{repo_id}` 主键）、改名更新 URL、优雅退出、Cron 调度、心跳探活（`heartbeat.url`）
- [ ] **M4 API、容器化与验证**：超时硬化的 HTTP 服务（`/healthz` `/status` `/trigger` + Bearer 鉴权与摘要脱敏）、非 root Dockerfile + `docker-compose.yml`、单元测试 + 真实 GitHub 账号端到端验证

#### Phase 2：异地多目标、Gitea 互备与轻量资产（v0.2）
- [ ] `rclone` SyncTarget（默认 `copy`；`sync` 带前置数量熔断与 `--backup-dir` 软删归档）
- [ ] Gitea / Forgejo 双向支持（`Target` 自动建私有库 + 命名空间防循环推送 + 排除 `refs/pull/*`；同时作为 `Source` 实现 GitHub ↔ Gitea 互备）
- [ ] 轻量账号/仓库资产扩展：仓库 Wiki（`.wiki.git`）、个人 Gists、Starred 收藏列表导出
- [ ] `orgs` 组织仓库发现（含 404 熔断与 PAT 审批文档）、白名单/黑名单过滤、`orphan_repos: archive`
- [ ] Webhook 通知（失败告警 / 备份报告）、定期 `git fsck` 校验与 `/data/corrupted/` 限量自愈、可选 Git LFS
- [ ] 将带 7 天兜底的 `skip_unchanged` 升级为默认开启

#### Phase 3：多平台生态与完整协作资产（v0.3+）
- [ ] 开源发布基建：中英双语 `README.md`（含 Fine-grained PAT 配置、恢复指引、最低 Git 版本与内存建议）、`CONTRIBUTING.md`、`SECURITY.md`、`CHANGELOG.md`、GitHub Actions 多架构镜像自动发布 `ghcr.io`
- [ ] 更多 Git 平台互备：`GitLab`（Source & Target）、备用 `GitHub` Target、通用 Git URL Source
- [ ] 协作与发布资产导出：Issues（`since` 增量）、Pull Requests、Releases（含 `latest_releases` 数量与大小上限）、可选 Discussions 与 Actions Variables / Secret 名称清单
- [ ] 高阶认证与冷备：GitHub App 认证、可选 GitHub User Migration API 月度整包冷归档、`git bundle` 单文件归档模式、可选轻量只读状态页

---

## 8. 双模型交叉 Review 关键共识记录

本规划历经「Claude 起草 v1 → Gemini 审阅修订 v2 → Claude 二轮严格复核 → 共识定稿 v1.0」，以下为双方交叉检出并达成一致的关键架构决策：

| # | 关键议题 | 演进与最终共识 |
|---|---------|---------------|
| 1 | **私有仓库 API 端点** | v1 误用 `/users/{username}/repos`（仅返公开库）→ 修正为 **`GET /user/repos`** + Fine-grained PAT 最小只读权限指引 |
| 2 | **裸仓库增量更新与防篡改** | v1 `clone --bare` 缺少 fetch refspec 导致增量失效；v2 建议 `git gc --auto` 会误删被 force-push 覆盖的历史对象 → 最终采用**显式 `heads+tags` refspec + 不默认 prune + `gc.pruneExpire=never`**，明示「指针跟随、对象保留」语义 |
| 3 | **Git 凭据零落盘** | v2 `GIT_ASKPASS` 存在 `0600` 不可执行与临时脚本残留隐患 → 最终采用 **`GIT_CONFIG_COUNT` 环境变量注入 `http.https://github.com/.extraHeader`** + 清除 `GIT_TRACE*` + 日志脱敏 |
| 4 | **跨进程防冲突锁** | v2 进程内互斥无法拦截 `docker exec run --once` 与 `serve` 并发冲突 → 升级为 **`/data/.octobackup.lock` 跨进程 `flock`** + 启动时清扫遗留 `.tmp` |
| 5 | **`pushed_at` 跳过兜底** | 纯依赖 `pushed_at` 存在边界漏同步风险 → v0.1 默认 `skip_unchanged: false`，开启时强制叠加 `force_refresh_every: 168h` 周期兜底、本地目录校验及 fetch 成功后落盘 |
| 6 | **异地备份防反向清空与熔断** | 禁用无保护裸 `rclone sync`，默认 `rclone copy`，`sync` 须配仓库骤降熔断 + `--backup-dir`；账号 401/403、0 仓库、连续限流耗尽重试与磁盘不足均触发熔断 |
| 7 | **容器安全与实操体验** | 容器内监听 `0.0.0.0:8080` + 宿主机 `127.0.0.1:8080:8080`；非 root UID 1000 配合宿主机 `chown`/`user:` 覆盖指引；未配 `API_TOKEN` 时 `/status` 仅返回摘要防泄露私库名；`run_on_startup` 默认 `true` 便于首跑验收 |
| 8 | **MVP 范围克制** | 裁剪 `orgs`、`orphan_repos: archive`、本地改名移目录与 `skip_unchanged` 默认开启至 v0.2，使 v0.1 在 1.5~2 周内可高质量落地 |
