<div align="center">

<img src="./docs/assets/logo.svg" alt="OctoBackup Logo" width="88" height="88" />

# OctoBackup

**轻量、自托管、平台友好的 Git 仓库自动备份与异地容灾服务**

守护你的 GitHub、Gitea、Forgejo 代码资产，支持本地标准 Git 裸仓库母本与 11 种异地存储目标。

[![Release](https://img.shields.io/github/v/release/Mankvis/octobackup?style=flat-square&color=10b981&label=version)](https://github.com/Mankvis/octobackup/releases/latest)
![Go](https://img.shields.io/badge/Go-1.24+-00ADD8?style=flat-square&logo=go&logoColor=white)
![React](https://img.shields.io/badge/WebUI-React%2019-0f172a?style=flat-square&logo=react&logoColor=38bdf8)
![Docker](https://img.shields.io/badge/Docker-GHCR%20Multi--Arch-2496ED?style=flat-square&logo=docker&logoColor=white)
![License](https://img.shields.io/badge/License-MIT-38bdf8?style=flat-square)

**简体中文** &nbsp;·&nbsp; [English](./README_EN.md) &nbsp;·&nbsp; [更新日志](./CHANGELOG.md)

[核心亮点](#核心亮点) &nbsp;·&nbsp; [工作架构](#工作架构) &nbsp;·&nbsp; [快速开始](#快速开始) &nbsp;·&nbsp; [支持矩阵](#支持矩阵) &nbsp;·&nbsp; [技术栈](#技术栈) &nbsp;·&nbsp; [运维参考](#运维参考)

</div>

---

## 核心亮点

| 维度 | 核心能力 |
| :--- | :--- |
| **🛡️ 温和限流与容错隔离** | 默认单并发（`max_concurrency: 1`）、`2s` 抖动节流与无变动跳过；`401` 立即认证熔断，单仓 `403` 自动隔离，远端受限仓库支持自动降级为默认分支归档快照并同步至异地目标。 |
| **🔐 凭据零落盘隔离** | 访问令牌与 OAuth 密钥仅存放在 `<data_dir>/.secrets/`（`0600` 权限）或通过环境变量 / Docker Secrets 注入内存，**永不写入 `config.yaml`、`.git/config`、日志或云盘备份**。 |
| **🧱 账号与任务独立解耦** | 源账号与备份任务分离管理：一个账号可关联多个不同策略的任务；删除任务不误删账号，删除仍被任务引用的账号会自动拦截保护。 |
| **☁️ 11 种存储目标开箱即用** | 本地标准 Git 裸仓库（随时 `git clone` 恢复）+ **GitHub / Gitea / Forgejo / GitLab** 镜像 + **Google Drive / OneDrive / Dropbox / 阿里云盘**（3 步引导 OAuth，内网 NAS 可用）+ **S3 / WebDAV / 自定义 rclone**。 |
| **📊 单二进制内置 WebUI** | 嵌入式 React 19 管理台，支持亮/暗主题与中英双语——涵盖双栏登录页、健康总览、4 步备份向导、仓库一键恢复与批量清理、**中文化友好实时日志**与在线连接探测。 |
| **🐳 加固容器与多架构发布** | 非 root（UID 1000）、只读根文件系统、`cap_drop: ALL`；GitHub Actions 自动发布 `linux/amd64` 与 `linux/arm64` 多架构 GHCR 镜像及跨平台单二进制。 |

---

## 工作架构

```mermaid
flowchart LR
    subgraph Sources["1. 源账号 (只读拉取)"]
        direction TB
        S1["GitHub / Gitea / Forgejo"]
        S2["细粒度只读 PAT · 温和节流"]
    end

    subgraph Local["2. 本地母本 (Canonical Store)"]
        direction TB
        L1["标准 Git 裸仓库 (.git)"]
        L2["Wiki · LFS · 元数据 · Gists"]
        L3["git fsck 校验 · 快照降级兜底"]
    end

    subgraph Targets["3. 异地存储目标 (11 种)"]
        direction TB
        T1["Git 镜像: GitHub / Gitea / Forgejo / GitLab"]
        T2["网盘 OAuth: Google Drive / OneDrive / Dropbox / 阿里云盘"]
        T3["对象与协议: S3 (R2/MinIO) / WebDAV / rclone"]
    end

    Sources -- "增量拉取 & 跳过无变动" --> Local
    Local -- "加密凭据 · 零落盘分发" --> Targets
```

---

## 快速开始

推荐使用 **Docker Compose** 直接拉取 GHCR 多架构预构建镜像，3 分钟完成部署。

### 1. 准备目录与起步配置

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

### 2. 配置 WebUI 登录密钥

编辑 `.env`（若是自建 Fork 仓库镜像，可将 `OCTOBACKUP_REPO` 设为 `<小写用户名>/octobackup`）：

```env
API_TOKEN="请替换为一个高强度随机字符串"
TZ="Asia/Shanghai"
```

### 3. 启动并进入 WebUI 完成 3 步配置

```bash
docker compose up -d
```

浏览器打开 **`http://127.0.0.1:8080`**，使用 `API_TOKEN` 登录后按引导操作：

1. **账号管理**：添加 GitHub / Gitea / Forgejo 账号并测试连接（推荐使用 [Fine-grained PAT](https://github.com/settings/personal-access-tokens/new)，仅授予 `Contents: Read-only` 与 `Metadata: Read-only`）。
2. **存储目标** *(可选)*：按需配置备用 Git 平台、OneDrive / Google Drive / Dropbox、S3 / R2 或 WebDAV 目标并验证连接。
3. **备份任务**：点击「创建备份」，选择源账号、仓库范围、附加资产与存储目标，保存即自动热生效。

<details>
<summary><b>🐳 其他部署方式：从源码构建 Docker 镜像</b></summary>

```bash
git clone https://github.com/Mankvis/octobackup.git
cd octobackup
mkdir -p config data
cp docs/config.minimal.yaml config/config.yaml
cp .env.example .env
sudo chown -R 1000:1000 config data

# 编辑 .env 设置 API_TOKEN 后本地构建并启动
docker compose up -d --build
```

</details>

<details>
<summary><b>💻 其他部署方式：下载 Release 单二进制或本地源码编译</b></summary>

#### 方式一：下载预编译 Release 二进制
前往 [GitHub Releases](https://github.com/Mankvis/octobackup/releases) 下载对应架构的 `.tar.gz`（已内置完整 WebUI，支持 `linux/amd64`、`linux/arm64`、`darwin/amd64`、`darwin/arm64`），本机需安装 `git`（可选 `git-lfs`、`rclone`）：

```bash
cp config.minimal.yaml config.yaml
# 本地运行建议将 config.yaml 中 data_dir 改为 "./data"，http.bind_addr 改为 "127.0.0.1:8080"
API_TOKEN="your-strong-secret" ./octobackup serve --config config.yaml
```

#### 方式二：本地从源码编译（需 Go 1.24+、Node.js 22+、Git 2.31+）
```bash
make build
# 仅构建无 WebUI 的 CLI 二进制：go build -o octobackup ./cmd/octobackup

# 启动常驻服务（含定时调度 + 嵌入式 WebUI）
API_TOKEN="your-strong-secret" ./octobackup serve --config config.yaml

# 或执行一次性备份（加 --full 强制全量校验）
GITHUB_TOKEN="github_pat_xxx" ./octobackup run --once --config config.yaml
```

</details>

---

## 支持矩阵

### 备份内容

| 资产类型 | 默认开启 | 存储路径与说明 |
| :--- | :---: | :--- |
| **仓库完整代码与 Actions** | ✅ | `data/repos/{host}/{owner}/{repo}.git`（全部分支、标签、提交历史、`.github/workflows`） |
| **仓库元数据** | ✅ | `data/metadata/{host}/{owner}/{repo}/repo_meta.json`（描述、Topics、默认分支、可见性等） |
| **仓库 Wiki / Git LFS** | 可选 | 在 WebUI「备份任务」向导或 YAML 中开启 `include_wikis` / `include_lfs` |
| **GitHub Gists / Star 列表** | 可选 | 开启 `include_gists` / `include_starred`（Gists 需 Classic PAT `gist` 权限） |

### 存储目标（11 种）

| 分类 | 支持提供商 | 认证方式 | 特性说明 |
| :--- | :--- | :--- | :--- |
| **本地母本** | Local Canonical Store | 无需 | 必选；标准 Git 裸仓库 + 元数据，支持 `git fsck`、历史防清理与一键复制恢复命令 |
| **代码托管镜像** | GitHub · Gitea · Forgejo · GitLab | 独立写权限 Token | 跨平台镜像互备；私有仓库强制校验目标私有可见性，杜绝公开泄露 |
| **云盘（OAuth）** | Google Drive · OneDrive · Dropbox · 阿里云盘 | 3 步引导 OAuth / `rclone` 导入 | 支持内网 / NAS 无公网域名绑定；阿里云盘同时支持 AList + WebDAV |
| **对象存储** | S3（AWS · Cloudflare R2 · MinIO · OSS） | Access Key + Secret Key | 通过托管 `rclone` 环境变量零落盘运行 |
| **私有协议** | WebDAV（AList · 坚果云 · Nextcloud · NAS） | 账号 + 应用密码 | 密码自动 AES-CTR 混淆注入内存，配置文件不留明文 |
| **自定义进阶** | 自定义 `rclone` | 挂载 `rclone.conf` | 支持任意 `rclone` 远端与白名单参数，`sync` 模式自带数量骤降熔断保护 |

---

## 技术栈

OctoBackup 采用 **Go 单二进制 + 嵌入式前端** 架构：前端编译产物通过 `//go:embed` 直接打入后端可执行文件，部署时无需额外 Nginx 或外部数据库。

| 层级 | 核心技术 | 版本 / 选型说明 |
| :--- | :--- | :--- |
| **后端核心** | **Go** · `net/http` · `log/slog` | Go `1.24+`，零 CGO 静态编译；`google/go-github/v83`、`robfig/cron/v3`、`gopkg.in/yaml.v3` |
| **嵌入式 WebUI** | **React 19** · **TypeScript 5.6** · **Vite 6** | 搭配 **Tailwind CSS v4**、**shadcn/ui (Radix UI)**、**React Router 7**、**Lucide Icons** |
| **备份与同步引擎** | **Git** · **Git LFS** · **rclone** | 原生 Git 裸仓库（`gc.pruneExpire=never` + `git fsck`）、托管 `rclone` 内存环境变量注入、GitHub 归档快照降级 |
| **安全与状态存储** | **JSON 原子状态** · **`.secrets/` 隔离** | `backup_state.json` 原子写入；HttpOnly SameSite Cookie + CSRF 校验；`0600` 凭据隔离与 Docker Secrets（`*_FILE`） |
| **容器与 CI/CD** | **Docker (Alpine 3.21)** · **GitHub Actions** | 多阶段构建（Node 22 → Go 1.24 → Alpine 3.21）；自动发布 `amd64`/`arm64` GHCR 镜像（含 SBOM 与溯源证明）及多平台 Release |

---

## 运维参考

<details>
<summary><b>🔑 环境变量说明</b></summary>

| 变量名 | 建议 | 说明 |
| :--- | :---: | :--- |
| `API_TOKEN` | 强烈建议 | WebUI 登录与管理 API 鉴权密钥（支持 `API_TOKEN_FILE` Docker Secret） |
| `GITHUB_TOKEN` | 可选 | 默认 GitHub 账号凭据（也可直接在 WebUI 账号管理中托管保存） |
| `GITEA_TOKEN` | 可选 | 默认 Gitea / Forgejo 凭据（支持 `GITEA_TOKEN_FILE`） |
| `TZ` | 可选 | 容器时区，默认 `Asia/Shanghai` |
| `HTTPS_PROXY` / `HTTP_PROXY` / `NO_PROXY` | 可选 | 代理设置（Go HTTP 客户端与 `git` 子进程均生效） |
| `OCTOBACKUP_GDRIVE_CLIENT_ID` / `SECRET` | 可选 | 服务端预置 Google Drive OAuth 凭据（不设时在 WebUI 按引导填写） |
| `OCTOBACKUP_ONEDRIVE_CLIENT_ID` / `SECRET` | 可选 | 服务端预置 OneDrive OAuth 凭据 |
| `OCTOBACKUP_DROPBOX_CLIENT_ID` / `SECRET` | 可选 | 服务端预置 Dropbox OAuth 凭据 |

</details>

<details>
<summary><b>🛟 从本地备份恢复仓库</b></summary>

所有本地备份均为标准 Git 裸仓库（位于 `data/repos/{host}/{owner}/{repo}.git`），也可以在 WebUI **「备份仓库」** 页面直接一键复制本机或 SSH 恢复命令：

```bash
# 1. 从本地裸仓库完整还原工作目录（含全部分支、标签与提交历史）
git clone data/repos/github.com/OWNER/REPO.git ./restored-repo

# 2. 或直接镜像推送至任意新 Git 平台
git -C data/repos/github.com/OWNER/REPO.git push --all NEW_REMOTE_URL
git -C data/repos/github.com/OWNER/REPO.git push --tags NEW_REMOTE_URL
```

</details>

<details>
<summary><b>🔌 常用 HTTP API</b></summary>

| 接口 | 鉴权方式 | 说明 |
| :--- | :--- | :--- |
| `GET /healthz` | 无需 | 容器健康检查，返回 `{"status":"ok"}` |
| `GET /api/v1/status` | Bearer / Cookie | 返回实时进度、最近运行历史、账号与存储目标同步状态 |
| `GET /api/v1/config` / `PUT /api/v1/config` | 鉴权 + CSRF | 读取与热重载配置（托管密钥仅写入 `.secrets/`，绝不写入 `config.yaml`） |
| `POST /api/v1/trigger` | 鉴权 + CSRF | 手动触发增量或全量校验备份：`{"mode":"incremental"\|"full"}` |
| `POST /api/v1/repos/delete` | 鉴权 + CSRF | 安全移除单条或批量仓库备份记录（可选同步清理本地裸仓库） |
| `GET /api/v1/logs` | 鉴权 | 增量游标拉取结构化实时运行日志（`?since=<seq>&level=INFO`） |

</details>

<details>
<summary><b>🚀 自动化构建与版本发布（GitHub Actions）</b></summary>

仓库内置 3 条流水线（位于 `.github/workflows/`）：

- **`ci.yml`**：每次 Push / PR 自动检查前端 TypeScript + Vite 构建、Go `vet`、竞态测试（含 `-tags webui`）与 Docker 干跑。
- **`release.yml`（全自动发版）**：推送至 `main` 后自动根据距离上一个 `v*.*.*` 标签的提交计算语义化版本号（`feat:` 升次版本，`fix:`/`perf:`/`refactor:` 升修订号，纯 `docs:`/`ci:`/`chore:`/`test:`/`style:` 自动跳过），在测试通过后自动创建 Git Tag 与 GitHub Release（含自动生成的 Release Notes、Linux/macOS 多平台二进制与 `checksums.txt`），并同步调用 `docker.yml` 发布 `linux/amd64` + `linux/arm64` 多架构 GHCR 镜像（`latest` 与版本号标签）。
- **`docker.yml`**：由 `release.yml` 自动联动调用（也支持在 Actions 页面手动触发），构建多架构镜像并附带 OCI 标签、SBOM 与构建溯源证明。

如需手动指定版本号（例如发布 `v1.0.0`），仍可推送标签或在 GitHub Actions → **Release** 中点击 **Run workflow** 填写版本号：
```bash
git tag v1.0.0
git push origin v1.0.0
```

> 首次在 GitHub 仓库启用 GHCR 发布时，请确认仓库 **Settings → Actions → General → Workflow permissions** 已开启写权限，推送后在 Package Settings 按需将镜像设为 Public。

</details>

---

## 最佳实践与完整配置

- **最小权限原则**：源账号优先使用 **Fine-grained 只读 PAT**（仅勾选 `Contents: Read-only` 与 `Metadata: Read-only`）。
- **稳定网络与温和频率**：建议部署在家庭 NAS、本机或独享 VPS，保持默认低并发与抖动节流（`max_concurrency: 1`、`request_interval: "2s"`、`skip_unchanged: true`），每日备份 1 次即可。
- **完整配置参考**：查看 [`docs/config.example.yaml`](./docs/config.example.yaml) 与支持 IDE 自动补全的 [`docs/config.schema.json`](./docs/config.schema.json)。

---

## 开源协议

基于 [MIT License](./LICENSE) 开源。
