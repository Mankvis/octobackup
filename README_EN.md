<div align="center">

<img src="./docs/assets/logo.svg" alt="octobackup logo" width="88" height="88" />

# octobackup

**Self-hosted, rate-limit friendly Git repository backup & off-site replication server — protect your GitHub, Gitea, and Forgejo code assets.**

![Version](https://img.shields.io/badge/version-v0.4.0-10b981)
![Go](https://img.shields.io/badge/Go-1.24+-00ADD8?logo=go&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-GHCR%20Multi--Arch-2496ED?logo=docker&logoColor=white)
![WebUI](https://img.shields.io/badge/WebUI-Embedded%20React%2019-0f172a?logo=react&logoColor=38bdf8)
![License](https://img.shields.io/badge/license-MIT-38bdf8)

**[简体中文](./README.md)** &nbsp;|&nbsp; **English** &nbsp;|&nbsp; **[Changelog](./CHANGELOG.md)**

</div>

---

```text
  Source Accounts                  Local Canonical Store                       Storage Targets (11 Providers)
┌────────────────────────┐        ┌──────────────────────────────────┐        ┌─────────────────────────────────────────┐
│  GitHub                │        │  /data/repos/{host}/{owner}/     │        │  Git Mirrors: GitHub/Gitea/Forgejo/GitLab
│  Gitea / Forgejo       │ ─R/O──▶│  bare Git repos + wikis + meta   │ ─Sync─▶│  Cloud OAuth: GDrive/OneDrive/Dropbox/Aliyun
│  (Decoupled Accounts)  │        │  gists + starred + state.json    │        │  Object/Proto: S3 (R2/MinIO)/WebDAV/rclone
└────────────────────────┘        └──────────────────────────────────┘        └─────────────────────────────────────────┘
```

## ✨ Key Features

- **🛡️ Platform-Friendly & Polite Pacing**: Conservative defaults (`max_concurrency: 1`, `2s` jittered pacing, `skip_unchanged: true`), immediate circuit-breaking on `401`, and **per-repository HTTP `403` fault isolation** so a single access-restricted repository never aborts healthy repositories or off-site replication.
- **🔐 Zero Secrets in Config or Backups**: Tokens and OAuth credentials live exclusively in isolated `<data_dir>/.secrets/` (mode `0600`) or in memory via env vars / Docker Secrets (`*_FILE`) — never written into `config.yaml`, `.git/config`, logs, or synced cloud folders.
- **🧱 Decoupled Accounts & Backup Tasks**: Connect a GitHub / Gitea / Forgejo account once and reuse it across 0, 1, or N independent backup tasks. Deleting a backup task preserves the source account; deleting a referenced account is safely blocked until linked tasks are removed.
- **☁️ 11 Built-in Storage Targets**: Beyond standard local bare Git repositories (instantly restorable via `git clone`), replicate to **GitHub / Gitea / Forgejo / GitLab** mirrors, **Google Drive / OneDrive / Dropbox / Aliyun Drive** (1Panel-style 3-step guided OAuth + `rclone` quick import, works on LAN/NAS without a public domain), **S3 / Cloudflare R2 / MinIO**, **WebDAV**, and custom **rclone** remotes.
- **📊 Embedded React 19 WebUI**: Single binary shipping a polished light/dark, bilingual (EN/ZH) dashboard — featuring a split showcase login screen, live health overview, 4-step backup wizard, one-click `git clone` recovery commands, **human-readable Live Logs (with 1-click Raw Logs toggle)**, and live connection probing.
- **🐳 Hardened Multi-Arch Containers & CI/CD**: Non-root UID 1000, `read_only` root filesystem, `cap_drop: ALL`, and automated GitHub Actions pipelines for CI tests, multi-arch (`linux/amd64`, `linux/arm64`) GHCR images with SBOM/provenance, and cross-platform binary releases.

---

## 📦 What Gets Backed Up?

| Asset | Enabled by Default | Location / Notes |
|-------|:------------------:|------------------|
| **Full Git Repositories & Actions Workflows** | ✅ | `data/repos/{host}/{owner}/{repo}.git` (all branches, tags, commit history, `.github/workflows`) |
| **Repository Metadata** | ✅ | `data/metadata/{host}/{owner}/{repo}/repo_meta.json` (description, topics, default branch, visibility) |
| **Wikis & Git LFS Objects** | Optional | Toggle `include_wikis` / `include_lfs` in the Backup Wizard or `config.yaml` |
| **GitHub Gists & Starred List** | Optional | Toggle `include_gists` / `include_starred` (Classic PAT with `gist` scope required for Gists) |

---

## 🚀 Quick Start (Docker Compose)

### Option A: Pull Prebuilt Image from GHCR

> If publishing from your own fork, set `OCTOBACKUP_REPO` in `.env` to `<your-lowercase-github-username>/octobackup` (GHCR requires **all-lowercase** image names).

1. **Create directories & download starter files**:
   ```bash
   mkdir -p octobackup/config octobackup/data
   cd octobackup

   curl -fsSL https://raw.githubusercontent.com/Mankvis/octobackup/main/docs/config.minimal.yaml -o config/config.yaml
   curl -fsSL https://raw.githubusercontent.com/Mankvis/octobackup/main/docker-compose.yml -o docker-compose.yml
   curl -fsSL https://raw.githubusercontent.com/Mankvis/octobackup/main/.env.example -o .env

   # Container runs as non-root UID 1000
   sudo chown -R 1000:1000 config data
   ```

2. **Set your WebUI `API_TOKEN` in `.env`**:
   ```bash
   API_TOKEN="replace-with-a-strong-random-token"
   TZ="UTC"
   ```

3. **Start & configure in the WebUI**:
   ```bash
   docker compose up -d
   ```
   Open **`http://127.0.0.1:8080`**, sign in with `API_TOKEN`, and finish setup in 3 guided steps:
   1. **Accounts**: Connect a GitHub / Gitea / Forgejo account with a read-only token (recommended: [GitHub Fine-grained PAT](https://github.com/settings/personal-access-tokens/new) with `Contents: Read-only` + `Metadata: Read-only`).
   2. **Storage Targets** (optional): Add a backup Git host, OneDrive / Google Drive / Dropbox, S3 / R2, or WebDAV destination and test the connection.
   3. **Backups**: Click **Create Backup**, pick an account, choose repositories and destinations, and save — changes hot-reload immediately.

### Option B: Build Locally from Source

```bash
git clone https://github.com/Mankvis/octobackup.git
cd octobackup
mkdir -p config data
cp docs/config.minimal.yaml config/config.yaml
cp .env.example .env
sudo chown -R 1000:1000 config data

# Edit .env to set API_TOKEN, then build and start
docker compose up -d --build
```

<details>
<summary><b>💻 Run Natively Without Docker (Release Binary or Go Build)</b></summary>

#### 1. Download a Prebuilt Release Binary
Grab the `.tar.gz` for your platform (`linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`) from **GitHub Releases** — the WebUI is already embedded inside the single binary (requires `git`, plus optional `git-lfs` and `rclone`):

```bash
cp config.minimal.yaml config.yaml
# Set data_dir: "./data" and http.bind_addr: "127.0.0.1:8080" for local runs
API_TOKEN="your-strong-secret" ./octobackup serve --config config.yaml
```

#### 2. Build from Source (Go 1.24+, Node.js 22+, Git 2.31+)
```bash
make build
# CLI-only without WebUI: go build -o octobackup ./cmd/octobackup

# Run a single backup immediately (add --full for full git fsck verification)
GITHUB_TOKEN="github_pat_xxx" ./octobackup run --once --config config.yaml

# Or start the persistent daemon with embedded WebUI
API_TOKEN="your-strong-secret" ./octobackup serve --config config.yaml
```

</details>

---

## ☁️ Supported Storage Targets

| Category | Providers | Auth / Setup | Notes |
|----------|-----------|--------------|-------|
| **Local Store** | Local Canonical Store | None | Always enabled; standard bare Git repos + metadata, `git fsck` & orphan archive protection |
| **Git Platforms** | GitHub / Gitea / Forgejo / GitLab | Dedicated write Token | Cross-platform mirroring; strictly enforces private visibility before pushing private repos |
| **Cloud Drives** | Google Drive / OneDrive / Dropbox / Aliyun Drive | Guided 3-step OAuth or `rclone` quick import | Works on LAN/NAS without a public domain; AList + WebDAV also recommended for Aliyun Drive |
| **Object Storage** | S3 (AWS / Cloudflare R2 / MinIO / OSS) | Access Key + Secret Key | Zero-disk managed `rclone` environment injection |
| **Protocol Storage** | WebDAV (AList / Nextcloud / NAS) | Username + Password | Passwords automatically AES-CTR obscured in memory |
| **Advanced** | Custom `rclone` | Mounted `rclone.conf` | Supports allowlisted flags and drop circuit breakers for `sync` mode |

---

## ⚙️ Operations & Reference

<details>
<summary><b>🔑 Environment Variables</b></summary>

| Variable | Required | Description |
|----------|:--------:|-------------|
| `API_TOKEN` | Recommended | WebUI sign-in & admin API token (supports `API_TOKEN_FILE` Docker Secret) |
| `GITHUB_TOKEN` | Optional | Default GitHub source token (or store managed tokens via WebUI Accounts) |
| `GITEA_TOKEN` | Optional | Default Gitea / Forgejo token (supports `GITEA_TOKEN_FILE`) |
| `TZ` | Optional | Container timezone (e.g. `UTC`, `Asia/Shanghai`) |
| `HTTPS_PROXY` / `HTTP_PROXY` / `NO_PROXY` | Optional | Outbound proxy settings honored by both Go HTTP and `git` |
| `OCTOBACKUP_GDRIVE_CLIENT_ID` / `SECRET` | Optional | Pre-configured server-side Google Drive OAuth app credentials |
| `OCTOBACKUP_ONEDRIVE_CLIENT_ID` / `SECRET` | Optional | Pre-configured server-side OneDrive OAuth app credentials |
| `OCTOBACKUP_DROPBOX_CLIENT_ID` / `SECRET` | Optional | Pre-configured server-side Dropbox OAuth app credentials |

</details>

<details>
<summary><b>🛟 Restoring a Repository</b></summary>

Every backed-up repository is a standard bare Git repository at `data/repos/{host}/{owner}/{repo}.git`. You can also copy ready-to-run local or SSH restore commands directly from the **Repositories** page in the WebUI:

```bash
# Restore a full working tree (all branches, tags, and history)
git clone data/repos/github.com/OWNER/REPO.git ./restored-repo

# Or push everything to a new Git remote
git -C data/repos/github.com/OWNER/REPO.git push --all NEW_REMOTE_URL
git -C data/repos/github.com/OWNER/REPO.git push --tags NEW_REMOTE_URL
```

</details>

<details>
<summary><b>🚀 Automated Builds & Releases (GitHub Actions)</b></summary>

Three workflows live under `.github/workflows/`:
- **`ci.yml`**: Runs TypeScript + Vite build, `go vet`, `go test -race` (with and without `-tags webui`), and a Docker build check on every push and PR.
- **`docker.yml`**: Builds and publishes multi-arch (`linux/amd64`, `linux/arm64`) images to GHCR (`ghcr.io/<owner>/octobackup`) with Buildx GHA caching, OCI labels, SBOM, and provenance attestations (`latest` on `main`; semver + `latest` on `v*.*.*` tags).
- **`release.yml`**: Builds embedded-WebUI release tarballs (`linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`), generates `checksums.txt`, and publishes a GitHub Release on `v*.*.*` tags.

Cut a release by pushing a semver tag:
```bash
git tag v0.4.0
git push origin v0.4.0
```

</details>

---

## 🛡️ Platform-Friendly & Rate-Limit Best Practices

- Always use a **Fine-grained Read-only PAT** (`Contents: Read-only`, `Metadata: Read-only`) for Source Accounts.
- Run from a **clean, stable IP** (home NAS, workstation, or dedicated VPS); avoid shared/rotating proxy pools.
- Keep conservative defaults (`max_concurrency: 1`, `request_interval: "2s"`, `skip_unchanged: true`, `force_refresh_every: "168h"`) and schedule at most once daily.
- Full configuration reference & JSON Schema autocomplete: [`docs/config.example.yaml`](./docs/config.example.yaml) and [`docs/config.schema.json`](./docs/config.schema.json).

---

## 📄 License

[MIT](./LICENSE)
