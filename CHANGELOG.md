# Changelog

All notable changes to **octobackup** are documented in this file.

## [v0.4.0] - 2026-12-23

### Added
- **Decoupled Source Accounts & Backup Tasks**: Connect GitHub / Gitea / Forgejo accounts once under top-level `accounts:` (with isolated `.secrets/account-<id>.token` storage) and create 0, 1, or N independent backup tasks per account; deleting a backup task never deletes its account, and deleting an account referenced by active tasks is blocked in both the UI and backend API.
- **11 Storage Target Providers**:
  - Git mirrors: GitHub, Gitea, Forgejo, GitLab (strict private visibility protection).
  - Cloud drives with dual-mode OAuth (1Panel-style 3-step guided OAuth + `rclone` quick import, works on LAN/NAS without public domains): Google Drive, OneDrive (with automatic Microsoft Graph `drive_id`/`drive_type` discovery), Dropbox, Aliyun Drive.
  - Object & protocol storage: S3 (AWS / Cloudflare R2 / MinIO / OSS), WebDAV (in-memory AES-CTR password obscuring), custom `rclone`.
- **Target Connection Probing & Sync Status**: Live `POST /api/v1/targets/probe` verification and per-target sync status persistence (`last_synced_at`, `last_synced_count`, `last_status`, `last_error`).
- **Real-Time Progress Logs & Friendly Log Viewer**: Structured per-repository `[done/total]` and storage target sync `INFO` logs, paired with a human-readable bilingual Friendly Mode (default) and 1-click Raw Logs toggle.
- **Brand Identity & Login Redesign**: Original OctoCat Shield SVG brand logo (`favicon.svg`, `docs/assets/logo.svg`, `<BrandLogo />`), redesigned split-showcase Login page with theme/language switchers and token visibility toggle, and cross-page accessibility & dark-mode surface polish.
- **Multi-Arch Docker & GitHub Actions CI/CD**: Cross-compiled `linux/amd64` + `linux/arm64` GHCR publishing (`docker.yml`), CI checks (`ci.yml`), automated cross-platform binary releases (`release.yml`), `Makefile`, and `.env.example`.

### Fixed
- **Per-Repository HTTP 403 Isolation**: A single access-restricted or unavailable repository returning HTTP 403 no longer trips the global authentication circuit breaker or prevents healthy repositories and off-site target sync from completing.
- **Safe Error Diagnostics**: Allowlisted static Git 403 diagnostics and redacted `rclone` stderr summaries (covering OAuth JSON `access_token`/`refresh_token`, query params, and headers).
- **Empty-Source Scheduled Runs**: Runs with zero configured backup tasks are now recorded as `skipped` instead of misleading `success`.

## [v0.3.0] - 2026-12-20

### Added
- Embedded React 19 + Tailwind CSS v4 + shadcn/ui WebUI (`-tags webui`) with light/dark theme, bilingual (ZH/EN) interface, live status overview, repository list with `git clone` restore commands, run history, live logs, and hot-reloadable configuration management.
- Local canonical bare-repo backup engine with rate-limit friendly pacing, `skip_unchanged`, `git fsck` verification, orphan archiving, Gists/Starred/Wiki/LFS support, `rclone` and Gitea/Forgejo targets, heartbeats, and webhooks.
