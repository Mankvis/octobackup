<div align="center">

<img src="./docs/assets/logo.svg" alt="octobackup logo" width="88" height="88" />

# octobackup

**轻量、自托管、温和限流优先的 Git 仓库自动备份与异地容灾服务 —— 守护你的 GitHub / Gitea / Forgejo 代码资产。**

![Version](https://img.shields.io/badge/version-v0.4.0-10b981)
![Go](https://img.shields.io/badge/Go-1.24+-00ADD8?logo=go&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-GHCR%20Multi--Arch-2496ED?logo=docker&logoColor=white)
![WebUI](https://img.shields.io/badge/WebUI-Embedded%20React%2019-0f172a?logo=react&logoColor=38bdf8)
![License](https://img.shields.io/badge/license-MIT-38bdf8)

**简体中文** &nbsp;|&nbsp; **[English](./README_EN.md)** &nbsp;|&nbsp; **[更新日志](./CHANGELOG.md)**

</div>

---

```text
  源账号 (Source Accounts)           本地母本 (Local Canonical Store)             存储目标 (11 种异地目标)
┌─────────────────────────┐        ┌──────────────────────────────────┐        ┌──────────────────────────────────┐
│  GitHub                 │        │  /data/repos/{host}/{owner}/     │        │  Git 镜像: GitHub/Gitea/Forgejo/GitLab
│  Gitea / Forgejo        │ ─只读─▶│  标准 Git 裸仓库 + Wiki + 元数据  │ ─同步─▶│  网盘 OAuth: Google Drive/OneDrive/Dropbox/阿里云盘
│  (账号与备份任务解耦)     │        │  Gists + Starred + state.json    │        │  对象与协议: S3(R2/MinIO)/WebDAV/rclone
└─────────────────────────┘        └──────────────────────────────────┘        └──────────────────────────────────┘
```

## ✨ 核心特性

- **🛡️ 平台友好、稳健限流**：默认串行低并发（`max_concurrency: 1`）、带抖动节流（`2s`）、智能跳过无变动仓库（`skip_unchanged: true`）；`401` 立即认证熔断，**单仓 `403`（如远端访问受限仓库）自动单仓隔离跳过**，绝不拖垮其余正常仓库与异地同步。
- **🔐 凭据零落盘隔离**：所有访问令牌与 OAuth 密钥仅存放在 `<data_dir>/.secrets/`（`0600` 权限）或通过环境变量 / Docker Secrets（`*_FILE`）注入内存，**永不写入 `config.yaml`、`.git/config`、日志或同步至云盘**。
- **🧱 账号管理与备份任务独立解耦**：一次连接 GitHub / Gitea / Forgejo 账号即可反复复用，支持 1 个账号创建多个不同策略的备份任务；删除备份任务不会误删源账号，删除仍有关联任务的账号自动触发引用拦截保护。
- **☁️ 11 种存储目标开箱即用**：除本地标准 Git 裸仓库（随时 `git clone` 恢复）外，内置 **GitHub / Gitea / Forgejo / GitLab** 镜像同步、**Google Drive / OneDrive / Dropbox / 阿里云盘**（1Panel 风格 3 步 OAuth 引导 + `rclone` 快捷导入）、**S3 / Cloudflare R2 / MinIO**、**WebDAV（AList / 坚果云 / NAS）** 与自定义 `rclone`。
- **📊 现代化单二进制内置 WebUI**：基于 React 19 + Tailwind CSS v4 + shadcn/ui，自带亮/暗主题与中英双语——涵盖全新双栏登录页、系统总览健康看板、4 步备份任务向导、仓库资产一键恢复命令、**中文化友好实时日志（支持一键切回原始日志）** 与在线连接探测。
- **🐳 安全加固容器 & 多架构镜像**：非 root（UID 1000）、`read_only` 根文件系统、`cap_drop: ALL`，通过 GitHub Actions 自动构建发布 `linux/amd64` 与 `linux/arm64` 多架构 GHCR 镜像与跨平台二进制。

---

## 📦 备份范围一览

| 资产类型 | 默认开启 | 存储位置 / 说明 |
|---------|:-------:|----------------|
| **仓库完整代码 + Actions 工作流** | ✅ | `data/repos/{host}/{owner}/{repo}.git`（全部分支、标签、完整提交历史、`.github/workflows`） |
| **仓库元数据** | ✅ | `data/metadata/{host}/{owner}/{repo}/repo_meta.json`（描述、Topics、默认分支、私有属性等） |
| **仓库 Wiki / Git LFS 大文件** | 可选 | 在 WebUI「备份任务」向导或 YAML 中开启 `include_wikis` / `include_lfs` |
| **GitHub 个人 Gists / Star 列表** | 可选 | 在 WebUI 或 YAML 中开启 `include_gists` / `include_starred`（需 Classic PAT `gist` 权限） |

---

## 🚀 快速部署（推荐 Docker Compose）

### 方式 A：直接拉取 GitHub Container Registry (GHCR) 预构建镜像

> 如果你是从自己 Fork 的仓库发布镜像，请将 `.env` 中的 `OCTOBACKUP_REPO` 设为 `<你的github用户名小写>/octobackup`（GHCR 要求镜像名**必须全小写**）。

1. **准备目录与 WebUI 起步配置**：
   ```bash
   mkdir -p octobackup/config octobackup/data
   cd octobackup

   # 下载 WebUI 零配置起步模板、Docker Compose 与环境变量模板
   curl -fsSL https://raw.githubusercontent.com/Mankvis/octobackup/main/docs/config.minimal.yaml -o config/config.yaml
   curl -fsSL https://raw.githubusercontent.com/Mankvis/octobackup/main/docker-compose.yml -o docker-compose.yml
   curl -fsSL https://raw.githubusercontent.com/Mankvis/octobackup/main/.env.example -o .env

   # 容器以非 root UID 1000 运行，赋予挂载目录写权限
   sudo chown -R 1000:1000 config data
   ```

2. **编辑 `.env` 设置 WebUI 登录密钥**：
   ```bash
   API_TOKEN="请替换为一个高强度随机字符串"
   TZ="Asia/Shanghai"
   ```

3. **启动服务并打开 WebUI**：
   ```bash
   docker compose up -d
   ```
   浏览器访问 **`http://127.0.0.1:8080`**，使用 `.env` 中设置的 `API_TOKEN` 登录，按向导 3 步完成配置：
   1. **账号管理**：添加 GitHub / Gitea / Forgejo 账号并点击连接图标测试只读 Token（推荐使用 [Fine-grained PAT](https://github.com/settings/personal-access-tokens/new)，仅勾选 `Contents: Read-only` 与 `Metadata: Read-only`）。
   2. **存储目标**（可选）：添加备用 Git 账号、OneDrive / Google Drive / Dropbox、S3 / R2 或 WebDAV 目标并测试连接。
   3. **备份任务**：点击「创建备份」，选择源账号、仓库范围（全部或自由勾选）、附加资产与存储目标，保存即热生效！

### 方式 B：从源码本地构建 Docker 镜像

```bash
git clone https://github.com/Mankvis/octobackup.git
cd octobackup
mkdir -p config data
cp docs/config.minimal.yaml config/config.yaml
cp .env.example .env
sudo chown -R 1000:1000 config data

# 编辑 .env 填入 API_TOKEN 后本地构建并启动
docker compose up -d --build
```

<details>
<summary><b>💻 不使用 Docker？源码编译或下载 Release 单二进制运行</b></summary>

#### 1. 直接下载 GitHub Releases 预编译二进制
前往本仓库 **Releases** 页面下载对应架构的 `.tar.gz`（内置完整 WebUI，支持 `linux/amd64`、`linux/arm64`、`darwin/amd64`、`darwin/arm64`），解压后配合 `git`（以及可选的 `git-lfs`、`rclone`）即可运行：

```bash
cp config.minimal.yaml config.yaml
# 本地运行建议将 config.yaml 中的 data_dir 改为 "./data"，http.bind_addr 改为 "127.0.0.1:8080"

API_TOKEN="your-strong-secret" ./octobackup serve --config config.yaml
```

#### 2. 本地从源码编译（需 Go 1.24+、Node.js 22+、Git 2.31+）
```bash
make build
# 仅 CLI 无 WebUI 可执行: go build -o octobackup ./cmd/octobackup

# 立即执行一次备份（加 --full 强制全量校验）
GITHUB_TOKEN="github_pat_xxx" ./octobackup run --once --config config.yaml

# 或启动常驻服务（含定时调度 + 嵌入式 WebUI）
API_TOKEN="your-strong-secret" ./octobackup serve --config config.yaml
```

</details>

---

## ☁️ 支持的存储目标一览

| 分类 | 提供商 | 认证方式 | 说明 |
|------|--------|----------|------|
| **本地母本** | Local Canonical Store | 无需 | 必选；标准 Git 裸仓库 + 元数据，支持 `git fsck` 校验与删库归档保护 |
| **代码托管平台** | GitHub / Gitea / Forgejo / GitLab | 独立写权限 Token | 跨平台镜像互备，私有仓库强制校验目标私有可见性，绝不泄露为公开库 |
| **网盘 (OAuth)** | Google Drive / OneDrive / Dropbox / 阿里云盘 | 1Panel 式 3 步 OAuth 引导 / `rclone` 快捷导入 | 支持纯内网 / NAS 无公网域名绑定；阿里云盘同时推荐 AList + WebDAV |
| **对象存储 / 协议** | S3（AWS / Cloudflare R2 / MinIO / OSS） | Access Key + Secret Key | 通过托管 `rclone` 环境变量零落盘运行 |
| **私有协议** | WebDAV（AList / 坚果云 / Nextcloud / NAS） | 用户名 + 密码 / 应用专用密码 | 密码自动 AES-CTR 混淆传入内存，不落盘明文 |
| **自定义进阶** | 自定义 `rclone` | 挂载 `rclone.conf` | 支持任意 `rclone` 远端与白名单加速参数，`sync` 模式自带数量骤降熔断 |

---

## ⚙️ 常用配置与运维参考

<details>
<summary><b>🔑 环境变量说明</b></summary>

| 变量名 | 必填 | 说明 |
|--------|:----:|------|
| `API_TOKEN` | 强烈建议 | WebUI 登录与管理 API 鉴权密钥（支持 `API_TOKEN_FILE` Docker Secret） |
| `GITHUB_TOKEN` | 可选 | 默认 GitHub 账号凭据（也可直接在 WebUI 账号管理中托管保存） |
| `GITEA_TOKEN` | 可选 | 默认 Gitea / Forgejo 凭据（支持 `GITEA_TOKEN_FILE`） |
| `TZ` | 可选 | 容器时区，默认 `Asia/Shanghai` |
| `HTTPS_PROXY` / `HTTP_PROXY` / `NO_PROXY` | 可选 | 网络代理设置（Go 与 `git` 均读取该变量） |
| `OCTOBACKUP_GDRIVE_CLIENT_ID` / `SECRET` | 可选 | 服务端预置 Google Drive OAuth 应用凭据（不设则由用户在 WebUI 按引导填写） |
| `OCTOBACKUP_ONEDRIVE_CLIENT_ID` / `SECRET` | 可选 | 服务端预置 OneDrive OAuth 应用凭据 |
| `OCTOBACKUP_DROPBOX_CLIENT_ID` / `SECRET` | 可选 | 服务端预置 Dropbox OAuth 应用凭据 |

</details>

<details>
<summary><b>🛟 如何从本地备份恢复仓库？</b></summary>

所有备份均为标准 Git 裸仓库，位于 `data/repos/{host}/{owner}/{repo}.git`；也可以直接在 WebUI **「备份仓库」** 页面点击一键复制本机或 SSH 恢复命令：

```bash
# 1. 从本地裸仓库完整还原工作目录（含全部分支、标签与提交历史）
git clone data/repos/github.com/OWNER/REPO.git ./restored-repo

# 2. 或直接推送到任意新 Git 托管平台
git -C data/repos/github.com/OWNER/REPO.git push --all NEW_REMOTE_URL
git -C data/repos/github.com/OWNER/REPO.git push --tags NEW_REMOTE_URL
```

</details>

<details>
<summary><b>🔌 常用 HTTP API</b></summary>

| 接口 | 鉴权 | 说明 |
|------|------|------|
| `GET /healthz` | 无需 | 容器健康检查，返回 `{"status":"ok"}` |
| `GET /api/v1/status` | Bearer / Cookie | 返回实时运行进度、最近运行历史、账号与目标同步状态 |
| `GET /api/v1/config` / `PUT /api/v1/config` | 需鉴权 + CSRF | 读取与热重载配置（托管密钥仅写 `.secrets/`，绝不写入 `config.yaml`） |
| `POST /api/v1/trigger` | 需鉴权 + CSRF | 触发增量或全量校验备份，Body：`{"mode":"incremental"\|"full"}` |
| `GET /api/v1/logs` | 需鉴权 | 增量游标拉取结构化运行日志（`?since=<seq>&level=INFO`） |

</details>

<details>
<summary><b>🚀 自动化构建与版本发布（GitHub Actions）</b></summary>

仓库内置 3 条 GitHub Actions 流水线（位于 `.github/workflows/`）：
- **`ci.yml`**：每次 Push / PR 自动校验前端 TypeScript + Vite 构建、Go `vet`、竞态测试（含 `-tags webui`）以及 Docker 构建干跑。
- **`docker.yml`**：推送至 `main` 自动构建并发布 `linux/amd64` + `linux/arm64` 多架构 `latest` 镜像至 GHCR；推送语义化标签 `v*.*.*` 额外发布版本标签（如 `0.4`、`0.4.0` 与 `latest`），附带 OCI 标签、SBOM 与构建溯源证明。
- **`release.yml`**：推送 `v*.*.*` 标签自动打包 Linux / macOS（amd64 & arm64）内置 WebUI 二进制、生成 `checksums.txt` 并发布 GitHub Release。

发布新版本只需推送 Tag：
```bash
git tag v0.4.0
git push origin v0.4.0
```

> 首次在 GitHub 仓库使用 GHCR 时，请确保仓库 **Settings → Actions → General → Workflow permissions** 允许读写权限（workflow 已声明最小权限 `packages: write`），推送镜像后在 Package Settings 中按需将镜像可见性设为 Public。

</details>

---

## 🛡️ 平台友好与限流最佳实践

- 源账号始终使用 **Fine-grained 只读 PAT**（仅 `Contents: Read-only` + `Metadata: Read-only`），遵循最小权限原则。
- 尽量部署在**干净、稳定的网络出口**（家里 NAS、本机或独享 VPS），减少公网出口波动带来的请求失败与重试。
- 保持默认温和限流配置（`max_concurrency: 1`、`request_interval: "2s"`、`skip_unchanged: true`、`force_refresh_every: "168h"`），每天执行 1 次即可满足日常灾备需求。
- 完整配置项与 IDE 自动补全参考 [`docs/config.example.yaml`](./docs/config.example.yaml) 与 [`docs/config.schema.json`](./docs/config.schema.json)。

---

## 📄 开源协议

[MIT](./LICENSE)
