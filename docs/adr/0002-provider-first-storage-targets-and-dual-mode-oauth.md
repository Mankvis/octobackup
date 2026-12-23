# Provider-First Storage Targets and Dual-Mode OAuth

Users think in concrete backup destinations (another GitHub account, Google Drive, OneDrive, Aliyun Drive, S3/R2, WebDAV, Gitea, Forgejo) rather than low-level sync tools like `rclone`. We decided to present Storage Targets through a grouped, provider-first catalog with tailored creation forms, reserving raw `rclone` as an explicit advanced fallback.

## Considered Options

- **Raw `rclone` + Gitea/Forgejo only**: Expose only the three current backend target types. Rejected because requiring everyday users to learn `rclone` remote syntax upfront creates unnecessary friction for common cloud drives and S3/WebDAV stores.
- **OAuth-only cloud drive flow without fallback**: Rely exclusively on interactive OAuth redirects. Rejected because self-hosted Docker/NAS installations frequently run on private LAN addresses without public HTTPS callback URLs; a collapsible manual token / custom Client ID fallback keeps those deployments viable.

## Consequences

- The Storage Targets page drops the Local Canonical Store card completely (moving local retention/self-healing settings into Backup Tasks' global settings dialog).
- During the UI-first phase, `Gitea`, `Forgejo`, and `custom rclone` persist to the live backend immediately, while newly modeled providers (`GitHub`, `GitLab`, OAuth drives, `S3 / R2`, `WebDAV`) run in a clearly labeled browser preview state (`UI 预览`) so the full creation and table workflow can be validated before backend drivers are wired.
