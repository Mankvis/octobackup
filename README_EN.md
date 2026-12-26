<div align="center">

<img src="./docs/assets/logo.svg" alt="OctoBackup Logo" width="88" height="88" />

# OctoBackup

**Self-hosted, platform-friendly Git repository backup & off-site disaster recovery server**

Safeguard your GitHub, Gitea, and Forgejo code assets with a standard local bare-Git canonical store and 11 off-site storage targets.

[![Release](https://img.shields.io/github/v/release/Mankvis/octobackup?style=flat-square&color=10b981&label=version)](https://github.com/Mankvis/octobackup/releases/latest)
![Go](https://img.shields.io/badge/Go-1.24+-00ADD8?style=flat-square&logo=go&logoColor=white)
![React](https://img.shields.io/badge/WebUI-React%2019-0f172a?style=flat-square&logo=react&logoColor=38bdf8)
![Docker](https://img.shields.io/badge/Docker-GHCR%20Multi--Arch-2496ED?style=flat-square&logo=docker&logoColor=white)
![License](https://img.shields.io/badge/License-MIT-38bdf8?style=flat-square)

[简体中文](./README.md) &nbsp;·&nbsp; **English** &nbsp;·&nbsp; [Changelog](./CHANGELOG.md)

[Key Highlights](#key-highlights) &nbsp;·&nbsp; [Architecture](#architecture) &nbsp;·&nbsp; [Quick Start](#quick-start) &nbsp;·&nbsp; [Support Matrix](#support-matrix) &nbsp;·&nbsp; [Tech Stack](#tech-stack) &nbsp;·&nbsp; [Operations](#operations--reference)

</div>

---

## Key Highlights

| Area | Capabilities |
| :--- | :--- |
| **🛡️ Polite Pacing & Fault Isolation** | Conservative defaults (`max_concurrency: 1`, `2s` jittered intervals, `skip_unchanged: true`); immediate circuit breaker on `401`, per-repo `403` isolation, and automatic default-branch archive snapshot fallback for Git-restricted repos. |
| **🔐 Zero Secrets in Config or Backups** | Tokens and OAuth credentials live exclusively in isolated `<data_dir>/.secrets/` (`0600`) or in memory via env vars / Docker Secrets — **never written into `config.yaml`, `.git/config`, logs, or synced cloud drives**. |
| **🧱 Decoupled Accounts & Backup Tasks** | Connect a source account once and reuse it across multiple independent backup tasks; deleting a task preserves its account, while deleting an account referenced by active tasks is safely blocked. |
| **☁️ 11 Built-in Storage Targets** | Local standard bare Git repositories (`git clone` ready) + **GitHub / Gitea / Forgejo / GitLab** mirrors + **Google Drive / OneDrive / Dropbox / Aliyun Drive** (3-step guided OAuth for LAN/NAS) + **S3 / WebDAV / custom rclone**. |
| **📊 Single-Binary Embedded WebUI** | Built-in React 19 dashboard with light/dark themes & EN/ZH localization — split login showcase, health overview, 4-step backup wizard, one-click restore & batch cleanup, **human-readable Live Logs**, and live connection probing. |
| **🐳 Hardened Multi-Arch Containers** | Non-root UID 1000, read-only root filesystem, `cap_drop: ALL`; GitHub Actions automatically publishes `linux/amd64` and `linux/arm64` GHCR images and cross-platform binaries. |

---

## Architecture

```mermaid
flowchart LR
    subgraph Sources["1. Source Accounts (Read-Only)"]
        direction TB
        S1["GitHub / Gitea / Forgejo"]
        S2["Fine-grained Read-Only PAT · Polite Pacing"]
    end

    subgraph Local["2. Local Canonical Store"]
        direction TB
        L1["Standard Bare Git Repos (.git)"]
        L2["Wikis · LFS · Metadata · Gists"]
        L3["git fsck Verification · Snapshot Fallback"]
    end

    subgraph Targets["3. Off-Site Storage Targets (11 Providers)"]
        direction TB
        T1["Git Mirrors: GitHub / Gitea / Forgejo / GitLab"]
        T2["Cloud OAuth: Google Drive / OneDrive / Dropbox / Aliyun"]
        T3["Object & Proto: S3 (R2/MinIO) / WebDAV / rclone"]
    end

    Sources -- "Incremental Fetch & Skip Unchanged" --> Local
    Local -- "In-Memory Secrets · Off-Site Replication" --> Targets
```

---

## Quick Start

Deploy in under 3 minutes using **Docker Compose** and the prebuilt multi-arch GHCR image.

### 1. Prepare Directories & Starter Config

```bash
mkdir -p octobackup/config octobackup/data
cd octobackup

# Download the minimal WebUI starter config, Compose file, and env template
curl -fsSL https://raw.githubusercontent.com/Mankvis/octobackup/main/docs/config.minimal.yaml -o config/config.yaml
curl -fsSL https://raw.githubusercontent.com/Mankvis/octobackup/main/docker-compose.yml -o docker-compose.yml
curl -fsSL https://raw.githubusercontent.com/Mankvis/octobackup/main/.env.example -o .env

# Container runs as non-root UID 1000
sudo chown -R 1000:1000 config data
```

### 2. Configure Your WebUI Token

Edit `.env` (if publishing from your own fork, set `OCTOBACKUP_REPO` to `<lowercase-username>/octobackup`):

```env
API_TOKEN="replace-with-a-strong-random-token"
TZ="UTC"
```

### 3. Start & Finish Setup in the WebUI

```bash
docker compose up -d
```

Open **`http://127.0.0.1:8080`**, sign in with `API_TOKEN`, and complete the 3-step setup:

1. **Accounts**: Add a GitHub / Gitea / Forgejo account and probe the connection (recommended: [GitHub Fine-grained PAT](https://github.com/settings/personal-access-tokens/new) with `Contents: Read-only` and `Metadata: Read-only`).
2. **Storage Targets** *(optional)*: Configure a mirror Git host, OneDrive / Google Drive / Dropbox, S3 / R2, or WebDAV destination and test connectivity.
3. **Backups**: Click **Create Backup**, pick an account, repository scope, extra assets, and storage targets — saving hot-reloads immediately.

<details>
<summary><b>🐳 Alternative: Build Docker Image Locally from Source</b></summary>

```bash
git clone https://github.com/Mankvis/octobackup.git
cd octobackup
mkdir -p config data
cp docs/config.minimal.yaml config/config.yaml
cp .env.example .env
sudo chown -R 1000:1000 config data

# Set API_TOKEN in .env, then build and start
docker compose up -d --build
```

</details>

<details>
<summary><b>💻 Alternative: Prebuilt Release Binary or Native Go Build</b></summary>

#### Option 1: Download from GitHub Releases
Grab the `.tar.gz` for your platform (`linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`) from [GitHub Releases](https://github.com/Mankvis/octobackup/releases) — the WebUI is embedded in the single binary (requires `git`, plus optional `git-lfs` and `rclone`):

```bash
cp config.minimal.yaml config.yaml
# For local runs, set data_dir: "./data" and http.bind_addr: "127.0.0.1:8080"
API_TOKEN="your-strong-secret" ./octobackup serve --config config.yaml
```

#### Option 2: Build from Source (Go 1.24+, Node.js 22+, Git 2.31+)
```bash
make build
# CLI-only without WebUI: go build -o octobackup ./cmd/octobackup

# Start persistent daemon with embedded WebUI
API_TOKEN="your-strong-secret" ./octobackup serve --config config.yaml

# Or run a single backup once (add --full for git fsck verification)
GITHUB_TOKEN="github_pat_xxx" ./octobackup run --once --config config.yaml
```

</details>

---

## Support Matrix

### Backed-Up Assets

| Asset | Default | Location & Notes |
| :--- | :---: | :--- |
| **Full Git Repos & Workflows** | ✅ | `data/repos/{host}/{owner}/{repo}.git` (all branches, tags, commit history, `.github/workflows`) |
| **Repository Metadata** | ✅ | `data/metadata/{host}/{owner}/{repo}/repo_meta.json` (description, topics, default branch, visibility) |
| **Wikis & Git LFS Objects** | Optional | Enable `include_wikis` / `include_lfs` in the Backup Wizard or YAML config |
| **GitHub Gists & Starred List** | Optional | Enable `include_gists` / `include_starred` (Gists require Classic PAT with `gist` scope) |

### Storage Targets (11 Providers)

| Category | Providers | Auth / Setup | Highlights |
| :--- | :--- | :--- | :--- |
| **Local Store** | Local Canonical Store | None | Always enabled; standard bare Git repos + metadata, `git fsck`, prune protection & one-click clone commands |
| **Git Mirrors** | GitHub · Gitea · Forgejo · GitLab | Dedicated write Token | Cross-platform mirroring; enforces private visibility before pushing private repos |
| **Cloud Drives** | Google Drive · OneDrive · Dropbox · Aliyun Drive | 3-step guided OAuth / `rclone` import | Works on LAN/NAS without a public domain; AList + WebDAV also supported for Aliyun Drive |
| **Object Storage** | S3 (AWS · Cloudflare R2 · MinIO · OSS) | Access Key + Secret Key | Zero-disk managed `rclone` environment injection |
| **Protocol Storage** | WebDAV (AList · Nextcloud · NAS) | Username + App Password | Passwords automatically AES-CTR obscured in memory |
| **Advanced** | Custom `rclone` | Mounted `rclone.conf` | Supports allowlisted flags and drop circuit breakers for `sync` mode |

---

## Tech Stack

OctoBackup ships as a **single Go binary with an embedded frontend** (`//go:embed`) — no external database or reverse proxy required out of the box.

| Layer | Technologies | Version & Notes |
| :--- | :--- | :--- |
| **Backend Core** | **Go** · `net/http` · `log/slog` | Go `1.24+`, zero-CGO static binary; `google/go-github/v83`, `robfig/cron/v3`, `gopkg.in/yaml.v3` |
| **Embedded WebUI** | **React 19** · **TypeScript 5.6** · **Vite 6** | Styled with **Tailwind CSS v4**, **shadcn/ui (Radix UI)**, **React Router 7**, and **Lucide Icons** |
| **Backup & Sync Engine** | **Git** · **Git LFS** · **rclone** | Native bare Git (`gc.pruneExpire=never` + `git fsck`), managed in-memory `rclone` env configs, GitHub archive snapshot fallback |
| **Security & Persistence** | **Atomic JSON State** · **`.secrets/` Isolation** | Atomic `backup_state.json`; HttpOnly SameSite session cookies + CSRF validation; `0600` managed secret store & Docker Secrets (`*_FILE`) |
| **Containers & CI/CD** | **Docker (Alpine 3.21)** · **GitHub Actions** | Multi-stage builds (Node 22 → Go 1.24 → Alpine 3.21); automated `amd64`/`arm64` GHCR publishing (SBOM + provenance) & multi-platform Releases |

---

## Operations & Reference

<details>
<summary><b>🔑 Environment Variables</b></summary>

| Variable | Recommended | Description |
| :--- | :---: | :--- |
| `API_TOKEN` | Strongly Recommended | WebUI sign-in & admin API token (supports `API_TOKEN_FILE` Docker Secret) |
| `GITHUB_TOKEN` | Optional | Default GitHub source token (or store managed tokens via WebUI Accounts) |
| `GITEA_TOKEN` | Optional | Default Gitea / Forgejo token (supports `GITEA_TOKEN_FILE`) |
| `TZ` | Optional | Container timezone (e.g. `UTC`, `Asia/Shanghai`) |
| `HTTPS_PROXY` / `HTTP_PROXY` / `NO_PROXY` | Optional | Outbound proxy honored by both Go HTTP clients and `git` |
| `OCTOBACKUP_GDRIVE_CLIENT_ID` / `SECRET` | Optional | Pre-configured server-side Google Drive OAuth credentials |
| `OCTOBACKUP_ONEDRIVE_CLIENT_ID` / `SECRET` | Optional | Pre-configured server-side OneDrive OAuth credentials |
| `OCTOBACKUP_DROPBOX_CLIENT_ID` / `SECRET` | Optional | Pre-configured server-side Dropbox OAuth credentials |

</details>

<details>
<summary><b>🛟 Restoring a Repository</b></summary>

Every backed-up repository is a standard bare Git repo at `data/repos/{host}/{owner}/{repo}.git`. You can also copy ready-to-run local or SSH restore commands directly from the **Repositories** page in the WebUI:

```bash
# 1. Restore a full working tree (all branches, tags, and history)
git clone data/repos/github.com/OWNER/REPO.git ./restored-repo

# 2. Or push everything directly to a new Git remote
git -C data/repos/github.com/OWNER/REPO.git push --all NEW_REMOTE_URL
git -C data/repos/github.com/OWNER/REPO.git push --tags NEW_REMOTE_URL
```

</details>

<details>
<summary><b>🔌 Key HTTP APIs</b></summary>

| Endpoint | Auth | Description |
| :--- | :--- | :--- |
| `GET /healthz` | None | Container health check returning `{"status":"ok"}` |
| `GET /api/v1/status` | Bearer / Cookie | Live progress, recent runs, account & target sync status |
| `GET /api/v1/config` / `PUT /api/v1/config` | Auth + CSRF | Read and hot-reload config (managed secrets stay in `.secrets/`) |
| `POST /api/v1/trigger` | Auth + CSRF | Trigger an incremental or full verification run: `{"mode":"incremental"\|"full"}` |
| `POST /api/v1/repos/delete` | Auth + CSRF | Safely remove one or more repository backup records (optional local file cleanup) |
| `GET /api/v1/logs` | Auth | Cursor-based structured live log stream (`?since=<seq>&level=INFO`) |

</details>

<details>
<summary><b>🚀 Automated Builds & Releases (GitHub Actions)</b></summary>

Three workflows live under `.github/workflows/`:

- **`ci.yml`**: Runs TypeScript + Vite build, `go vet`, `go test -race` (with and without `-tags webui`), and a Docker build check on every push and PR.
- **`release.yml` (Automated Release)**: On push to `main`, automatically computes the next SemVer version from commits since the last `v*.*.*` tag (`feat:` bumps minor; `fix:`/`perf:`/`refactor:` bumps patch; `docs:`/`ci:`/`chore:`/`test:`/`style:`-only pushes skip release). After tests pass, it builds multi-platform embedded-WebUI tarballs (`linux`/`darwin` × `amd64`/`arm64`) + `checksums.txt`, creates the Git tag & GitHub Release with auto-generated notes, and triggers `docker.yml` to publish multi-arch GHCR images (`latest` + version tags).
- **`docker.yml`**: Reusable multi-arch (`linux/amd64`, `linux/arm64`) GHCR publish workflow invoked by `release.yml` (or manually via `workflow_dispatch`) with OCI labels, SBOM, and provenance attestations.

To cut a specific version manually (e.g. `v1.0.0`), push a tag or trigger **Release** via **Run workflow**:
```bash
git tag v1.0.0
git push origin v1.0.0
```

</details>

---

## Best Practices & Full Configuration

- **Least Privilege**: Use a **Fine-grained Read-only PAT** (`Contents: Read-only` + `Metadata: Read-only`) for Source Accounts.
- **Stable Network & Polite Cadence**: Run on a home NAS, workstation, or dedicated VPS with conservative defaults (`max_concurrency: 1`, `request_interval: "2s"`, `skip_unchanged: true`), scheduled once daily.
- **Full Reference**: See [`docs/config.example.yaml`](./docs/config.example.yaml) and [`docs/config.schema.json`](./docs/config.schema.json) for full YAML options and IDE autocomplete.

---

## License

Licensed under the [MIT License](./LICENSE).
