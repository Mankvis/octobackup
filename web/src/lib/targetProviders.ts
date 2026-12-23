import type { TargetConfig } from './api'

export type TargetProviderId =
  | 'github'
  | 'gitea'
  | 'forgejo'
  | 'gitlab'
  | 'gdrive'
  | 'onedrive'
  | 'dropbox'
  | 'aliyundrive'
  | 's3'
  | 'webdav'
  | 'rclone'

export type TargetCategory = 'git' | 'cloud' | 'storage'

export interface TargetProviderMeta {
  id: TargetProviderId
  category: TargetCategory
  labelZh: string
  labelEn: string
  descZh: string
  descEn: string
  authKind: 'token' | 'oauth' | 's3' | 'webdav' | 'rclone'
  defaultIdPrefix: string
}

export const TARGET_PROVIDERS: TargetProviderMeta[] = [
  // Git hosting platforms
  {
    id: 'github',
    category: 'git',
    labelZh: 'GitHub',
    labelEn: 'GitHub',
    descZh: '镜像推送到另一个 GitHub 备用账号或组织',
    descEn: 'Mirror repositories to a secondary GitHub account or org',
    authKind: 'token',
    defaultIdPrefix: 'github-mirror',
  },
  {
    id: 'gitea',
    category: 'git',
    labelZh: 'Gitea',
    labelEn: 'Gitea',
    descZh: '同步到自建 Gitea 实例，自动建仓并保护私有库',
    descEn: 'Mirror to self-hosted Gitea with private repo safeguards',
    authKind: 'token',
    defaultIdPrefix: 'gitea-mirror',
  },
  {
    id: 'forgejo',
    category: 'git',
    labelZh: 'Forgejo',
    labelEn: 'Forgejo',
    descZh: '同步到自建 Forgejo 实例，支持双向互备',
    descEn: 'Mirror to self-hosted Forgejo with safe ref pushing',
    authKind: 'token',
    defaultIdPrefix: 'forgejo-mirror',
  },
  {
    id: 'gitlab',
    category: 'git',
    labelZh: 'GitLab',
    labelEn: 'GitLab',
    descZh: '镜像到 GitLab.com 或自建 GitLab 仓库群组',
    descEn: 'Mirror to GitLab.com or a self-hosted GitLab instance',
    authKind: 'token',
    defaultIdPrefix: 'gitlab-mirror',
  },

  // Cloud drives (OAuth)
  {
    id: 'gdrive',
    category: 'cloud',
    labelZh: 'Google Drive',
    labelEn: 'Google Drive',
    descZh: '通过 Google 账号授权，将备份同步至云端硬盘',
    descEn: 'Authorize with Google to replicate backups to Google Drive',
    authKind: 'oauth',
    defaultIdPrefix: 'google-drive',
  },
  {
    id: 'onedrive',
    category: 'cloud',
    labelZh: 'OneDrive',
    labelEn: 'OneDrive',
    descZh: '通过 Microsoft 账号授权同步至 OneDrive 网盘',
    descEn: 'Authorize with Microsoft to sync backups to OneDrive',
    authKind: 'oauth',
    defaultIdPrefix: 'onedrive',
  },
  {
    id: 'dropbox',
    category: 'cloud',
    labelZh: 'Dropbox',
    labelEn: 'Dropbox',
    descZh: '通过 Dropbox 授权自动上传加密/裸仓库备份',
    descEn: 'Authorize with Dropbox for automated off-site backups',
    authKind: 'oauth',
    defaultIdPrefix: 'dropbox',
  },
  {
    id: 'aliyundrive',
    category: 'cloud',
    labelZh: '阿里云盘',
    labelEn: 'Aliyun Drive',
    descZh: '授权连接阿里云盘，适合国内高速异地容灾',
    descEn: 'Authorize Aliyun Drive for high-speed off-site backup',
    authKind: 'oauth',
    defaultIdPrefix: 'aliyun-drive',
  },

  // Object & protocol storage
  {
    id: 's3',
    category: 'storage',
    labelZh: 'S3 / Cloudflare R2',
    labelEn: 'S3 / Cloudflare R2',
    descZh: '兼容 AWS S3、Cloudflare R2、MinIO、阿里云 OSS',
    descEn: 'Compatible with AWS S3, Cloudflare R2, MinIO, and OSS',
    authKind: 's3',
    defaultIdPrefix: 's3-backup',
  },
  {
    id: 'webdav',
    category: 'storage',
    labelZh: 'WebDAV',
    labelEn: 'WebDAV',
    descZh: '支持坚果云、Alist、群晖 / 飞牛 NAS 等 WebDAV 存储',
    descEn: 'Works with Jianguoyun, Alist, Synology NAS, and Nextcloud',
    authKind: 'webdav',
    defaultIdPrefix: 'webdav-nas',
  },
  {
    id: 'rclone',
    category: 'storage',
    labelZh: '自定义 rclone',
    labelEn: 'Custom rclone',
    descZh: '直接填写已配置的 rclone remote:path，覆盖 70+ 存储',
    descEn: 'Use any pre-configured rclone remote:path (70+ backends)',
    authKind: 'rclone',
    defaultIdPrefix: 'rclone-cloud',
  },
]

export const PROVIDER_BY_ID: Record<TargetProviderId, TargetProviderMeta> =
  Object.fromEntries(TARGET_PROVIDERS.map(p => [p.id, p])) as Record<TargetProviderId, TargetProviderMeta>

export function getProviderMeta(type: string): TargetProviderMeta {
  if (type in PROVIDER_BY_ID) {
    return PROVIDER_BY_ID[type as TargetProviderId]
  }
  return PROVIDER_BY_ID.rclone
}

export function providerLabel(type: string, locale: string): string {
  const meta = getProviderMeta(type)
  return locale === 'zh' ? meta.labelZh : meta.labelEn
}

export function summarizeTargetLocation(tg: TargetConfig): string {
  const meta = getProviderMeta(tg.type)
  if (tg.type === 'rclone') {
    return tg.remote || tg.id
  }
  if (meta.authKind === 'oauth') {
    const parts = [tg.oauth_account, tg.remote_path].filter(Boolean)
    return parts.join(' · ') || '/octobackup'
  }
  if (meta.authKind === 's3') {
    const host = (tg.endpoint || '').replace(/^https?:\/\//, '').replace(/\/+$/, '')
    const pathPart = [tg.bucket, (tg.remote_path || '').replace(/^\/+/, '')].filter(Boolean).join('/')
    return [host, pathPart].filter(Boolean).join(' / ') || tg.bucket || tg.id
  }
  if (meta.authKind === 'webdav') {
    const host = (tg.base_url || '').replace(/^https?:\/\//, '').replace(/\/+$/, '')
    return [host, tg.remote_path].filter(Boolean).join('') || host || tg.id
  }
  if (tg.type === 'github') {
    return tg.target_owner ? `github.com/${tg.target_owner}` : 'github.com'
  }
  const host = (tg.base_url || (tg.type === 'gitlab' ? 'gitlab.com' : '')).replace(/^https?:\/\//, '').replace(/\/+$/, '')
  return tg.target_owner ? `${host} · ${tg.target_owner}` : (host || tg.id)
}

export function slugifyTargetId(name: string, fallbackPrefix: string, existing: string[]): string {
  const cleaned = name
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, '-')
    .replace(/^-+|-+$/g, '')
  const base = cleaned && /^[a-z0-9]/.test(cleaned) ? cleaned : fallbackPrefix
  const taken = new Set(existing)
  let candidate = base
  let n = 2
  while (taken.has(candidate)) {
    candidate = `${base}-${n++}`
  }
  return candidate
}
