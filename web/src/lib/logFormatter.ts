import type { LogEntry } from '@/lib/api'

export type LogTone = 'info' | 'progress' | 'success' | 'muted' | 'warn' | 'error'

export interface FriendlyLogItem {
  tone: LogTone
  badge: string
  progress?: string
  title: string
  detail?: string
}

interface ParsedSummary {
  total: number
  updated: number
  skipped: number
  empty: number
  failed: number
}

function attrStr(attrs: Record<string, unknown> | undefined, key: string): string {
  const v = attrs?.[key]
  return v === undefined || v === null ? '' : String(v)
}

function attrNum(attrs: Record<string, unknown> | undefined, key: string): number | null {
  const v = attrs?.[key]
  if (typeof v === 'number' && Number.isFinite(v)) return v
  if (typeof v === 'string' && v.trim() !== '') {
    const n = Number(v)
    if (Number.isFinite(n)) return n
  }
  return null
}

/**
 * Parses Go's fmt-formatted state.Summary string such as "{29 23 4 1 1}" or
 * "{Total:29 Updated:23 Skipped:4 Empty:1 Failed:1}".
 */
function parseGoSummary(raw: string): ParsedSummary | null {
  if (!raw) return null
  const named = raw.match(/Total:(\d+)\s+Updated:(\d+)\s+Skipped:(\d+)\s+Empty:(\d+)\s+Failed:(\d+)/)
  if (named) {
    return {
      total: Number(named[1]),
      updated: Number(named[2]),
      skipped: Number(named[3]),
      empty: Number(named[4]),
      failed: Number(named[5]),
    }
  }
  const positional = raw.match(/\{(\d+)\s+(\d+)\s+(\d+)\s+(\d+)\s+(\d+)\}/)
  if (positional) {
    return {
      total: Number(positional[1]),
      updated: Number(positional[2]),
      skipped: Number(positional[3]),
      empty: Number(positional[4]),
      failed: Number(positional[5]),
    }
  }
  return null
}

/** Formats Go duration strings like "8m12.345s", "1.42s", "320ms" into friendly text. */
export function formatHumanDuration(raw: string, zh: boolean): string {
  const s = raw.trim()
  if (!s) return ''
  const hms = s.match(/^(?:(\d+)h)?(?:(\d+)m)?(\d+(?:\.\d+)?)s$/)
  if (hms) {
    const h = hms[1] ? Number(hms[1]) : 0
    const m = hms[2] ? Number(hms[2]) : 0
    const sec = Number(hms[3])
    const parts: string[] = []
    if (h > 0) parts.push(zh ? `${h}小时` : `${h}h`)
    if (m > 0) parts.push(zh ? `${m}分` : `${m}m`)
    if (sec > 0 || parts.length === 0) {
      const secText = h > 0 || m > 0 ? Math.round(sec) : Number(sec.toFixed(1))
      parts.push(zh ? `${secText}秒` : `${secText}s`)
    }
    return parts.join(zh ? '' : ' ')
  }
  const ms = s.match(/^(\d+(?:\.\d+)?)ms$/)
  if (ms) {
    return zh ? `${Math.round(Number(ms[1]))}毫秒` : `${Math.round(Number(ms[1]))}ms`
  }
  return s
}

/** Translates common backend error diagnostics into clear user-facing text. */
export function translateFriendlyError(raw: string, zh: boolean): string {
  const err = raw.trim()
  if (!err) return ''

  if (/repository access blocked or disabled on remote/i.test(err)) {
    return zh
      ? '该仓库在远端处于受限或不可访问状态（HTTP 403），已跳过并继续备份其余仓库'
      : 'Repository is access-restricted or unavailable on remote (HTTP 403) — skipped while continuing healthy repos'
  }
  if (/organization SAML SSO authorization required/i.test(err)) {
    return zh
      ? '该组织要求访问令牌先完成 SAML SSO 授权（HTTP 403）'
      : 'Organization requires SAML SSO authorization for this token (HTTP 403)'
  }
  if (/token lacks access permission to this repository/i.test(err)) {
    return zh
      ? '当前访问令牌缺少该仓库的读取权限（HTTP 403）'
      : 'Access token lacks read permission for this repository (HTTP 403)'
  }
  if (/HTTP 401/i.test(err)) {
    return zh
      ? '身份认证失败（HTTP 401），请前往「账号管理」检查访问令牌是否有效或已过期'
      : 'Authentication failed (HTTP 401) — verify your access token in Accounts'
  }
  if (/rate[- ]limit/i.test(err) || /HTTP 429/i.test(err)) {
    return zh
      ? '触发平台请求频率限制，建议开启温和限流模式降低并发或稍后重试'
      : 'Platform rate limit reached — enable Gentle mode to lower concurrency or retry later'
  }
  const failedRepos = err.match(/^(\d+)\s+repositories failed$/i)
  if (failedRepos) {
    return zh
      ? `共 ${failedRepos[1]} 个仓库备份失败，其余正常仓库均已完成备份与同步`
      : `${failedRepos[1]} repository(s) failed — all other healthy repositories completed and synced`
  }
  if (/all repositories failed/i.test(err)) {
    return zh
      ? '全部仓库均备份失败，请检查网络连接或账号令牌权限'
      : 'All repositories failed — check network connectivity and account token permissions'
  }
  if (/backup path is not a valid bare Git repository/i.test(err)) {
    return zh
      ? '本地裸仓库结构已损坏或缺失（如被系统清理），将自动隔离并重新拉取'
      : 'Local bare Git repository is corrupted or incomplete — will be quarantined and re-cloned automatically'
  }
  if (/disk space/i.test(err)) {
    return zh
      ? `本地磁盘剩余空间不足（${err}）`
      : `Insufficient local disk space (${err})`
  }
  return err
}

function formatSummaryLine(sum: ParsedSummary, zh: boolean): string {
  const segs: string[] = []
  if (zh) {
    segs.push(`共 ${sum.total} 个仓库`)
    if (sum.updated > 0) segs.push(`更新 ${sum.updated}`)
    if (sum.skipped > 0) segs.push(`无变更跳过 ${sum.skipped}`)
    if (sum.empty > 0) segs.push(`空仓库 ${sum.empty}`)
    if (sum.failed > 0) segs.push(`失败 ${sum.failed}`)
    return segs.join(' · ')
  }
  segs.push(`${sum.total} repos`)
  if (sum.updated > 0) segs.push(`${sum.updated} updated`)
  if (sum.skipped > 0) segs.push(`${sum.skipped} skipped`)
  if (sum.empty > 0) segs.push(`${sum.empty} empty`)
  if (sum.failed > 0) segs.push(`${sum.failed} failed`)
  return segs.join(' · ')
}

export function formatFriendlyLog(entry: LogEntry, locale: string): FriendlyLogItem {
  const zh = locale === 'zh'
  const attrs = entry.attrs
  const progress = attrStr(attrs, 'progress') || undefined
  const repo = attrStr(attrs, 'repository')
  const target = attrStr(attrs, 'target')
  const rawErr = attrStr(attrs, 'error')
  const friendlyErr = translateFriendlyError(rawErr, zh)

  switch (entry.msg) {
    case 'data_dir is inside a temporary directory; OS cleanup may remove Git metadata': {
      const dir = attrStr(attrs, 'data_dir')
      return {
        tone: 'warn',
        badge: zh ? '目录警告' : 'Warning',
        title: zh
          ? '备份数据目录位于系统临时目录（/tmp），可能被系统自动清理'
          : 'Backup data_dir is inside a temporary directory (/tmp) and may be purged by the OS',
        detail: dir
          ? zh
            ? `当前路径：${dir}（建议迁移到持久化目录）`
            : `Current path: ${dir} (move to a persistent directory)`
          : undefined,
      }
    }
    case 'repairing invalid or corrupted local repository': {
      const reason = translateFriendlyError(attrStr(attrs, 'reason'), zh)
      return {
        tone: 'warn',
        badge: zh ? '自动修复' : 'Auto Repair',
        title: zh
          ? `检测到本地仓库损坏，正在自动隔离并重新拉取：${repo}`
          : `Repairing corrupted local repository: ${repo}`,
        detail: reason || undefined,
      }
    }
    case 'HTTP listening': {
      const addr = attrStr(attrs, 'address')
      return {
        tone: 'muted',
        badge: zh ? '系统' : 'System',
        title: zh
          ? `OctoBackup 服务已启动${addr ? `（监听地址 ${addr}）` : ''}`
          : `OctoBackup server started${addr ? ` (listening on ${addr})` : ''}`,
      }
    }

    case 'configuration updated and hot-reloaded': {
      const sources = attrNum(attrs, 'sources')
      const targets = attrNum(attrs, 'targets')
      return {
        tone: 'info',
        badge: zh ? '配置' : 'Config',
        title: zh
          ? `配置已保存并热生效${sources !== null && targets !== null ? `（${sources} 个备份任务，${targets} 个存储目标）` : ''}`
          : `Configuration saved and reloaded${sources !== null && targets !== null ? ` (${sources} task(s), ${targets} target(s))` : ''}`,
      }
    }

    case 'backup repository records deleted': {
      const deleted = attrNum(attrs, 'deleted') ?? 0
      const deletedFiles = attrNum(attrs, 'deleted_files') ?? 0
      const keptShared = attrNum(attrs, 'kept_shared_files') ?? 0
      const extraZh = deletedFiles > 0 || keptShared > 0
        ? `（删除本地目录 ${deletedFiles} 个${keptShared > 0 ? `，保留共用目录 ${keptShared} 个` : ''}）`
        : ''
      const extraEn = deletedFiles > 0 || keptShared > 0
        ? ` (${deletedFiles} local dir(s) removed${keptShared > 0 ? `, ${keptShared} shared kept` : ''})`
        : ''
      return {
        tone: 'info',
        badge: zh ? '清理' : 'Cleanup',
        title: zh
          ? `已清理 ${deleted} 条仓库备份记录${extraZh}`
          : `Removed ${deleted} repository backup record(s)${extraEn}`,
      }
    }

    case 'backup started': {
      const mode = attrStr(attrs, 'mode')
      const modeText = mode === 'full'
        ? (zh ? '全量备份' : 'full backup')
        : (zh ? '增量备份' : 'incremental backup')
      return {
        tone: 'progress',
        badge: zh ? '开始' : 'Start',
        title: zh ? `开始执行${modeText}` : `Started ${modeText}`,
      }
    }

    case 'no backup sources configured; skipping backup run':
      return {
        tone: 'muted',
        badge: zh ? '跳过' : 'Skipped',
        title: zh
          ? '尚未配置备份任务，本次调度已跳过'
          : 'No backup tasks configured — run skipped',
      }

    case 'scheduled backup skipped because another run is active':
      return {
        tone: 'muted',
        badge: zh ? '跳过' : 'Skipped',
        title: zh
          ? '当前已有备份正在执行，跳过本次定时调度'
          : 'Skipped scheduled run because another backup is already active',
      }

    case 'could not start manual backup':
    case 'could not start scheduled backup':
      return {
        tone: 'error',
        badge: zh ? '启动失败' : 'Start Failed',
        title: entry.msg === 'could not start manual backup'
          ? (zh ? '无法启动手动备份' : 'Could not start manual backup')
          : (zh ? '无法启动定时备份' : 'Could not start scheduled backup'),
        detail: friendlyErr || undefined,
      }

    case 'repository discovery finished': {
      const count = attrNum(attrs, 'repositories') ?? 0
      const sources = attrNum(attrs, 'sources') ?? 0
      return {
        tone: 'info',
        badge: zh ? '发现' : 'Discover',
        title: zh
          ? `仓库发现完成：共找到 ${count} 个仓库（来自 ${sources} 个备份任务）`
          : `Discovered ${count} repositories across ${sources} backup task(s)`,
      }
    }

    case 'fetching repository':
      return {
        tone: 'progress',
        badge: zh ? '拉取中' : 'Fetching',
        progress,
        title: zh
          ? `正在拉取仓库 ${repo}...`
          : `Fetching repository ${repo}...`,
      }

    case 'repository updated':
      return {
        tone: 'success',
        badge: zh ? '已更新' : 'Updated',
        progress,
        title: zh
          ? `仓库 ${repo} 备份成功`
          : `Updated repository ${repo}`,
      }

    case 'repository backed up via archive snapshot fallback':
      return {
        tone: 'warn',
        badge: zh ? '快照降级' : 'Snapshot',
        progress,
        title: zh
          ? `仓库 ${repo} 已通过源码归档快照完成备份`
          : `Backed up ${repo} via archive snapshot fallback`,
        detail: zh
          ? '远端 Git 拉取通道受限，已自动降级为默认分支最新源码快照（不含完整提交历史），仍支持 git clone 恢复与异地同步'
          : 'Git transport unavailable on remote — saved default-branch archive snapshot (without commit history); still restorable via git clone and synced to targets',
      }

    case 'repository unchanged':
      return {
        tone: 'muted',
        badge: zh ? '无变动跳过' : 'Unchanged',
        progress,
        title: zh
          ? `仓库 ${repo} 无变动，本次跳过（本地备份已是最新）`
          : `Repository ${repo} unchanged — skipped this run (local backup is up to date)`,
      }

    case 'repository empty':
      return {
        tone: 'muted',
        badge: zh ? '空仓库' : 'Empty',
        progress,
        title: zh
          ? `仓库 ${repo} 为空仓库，已记录`
          : `Repository ${repo} is empty — recorded`,
      }

    case 'repository backup failed':
      return {
        tone: 'warn',
        badge: zh ? '单仓失败' : 'Repo Failed',
        progress,
        title: zh
          ? `仓库 ${repo} 备份失败`
          : `Failed to back up ${repo}`,
        detail: friendlyErr || undefined,
      }

    case 'syncing to storage target': {
      const count = attrNum(attrs, 'repositories') ?? 0
      return {
        tone: 'progress',
        badge: zh ? '同步中' : 'Syncing',
        title: zh
          ? `开始同步到存储目标「${target}」（共 ${count} 个仓库）...`
          : `Syncing ${count} repositories to storage target "${target}"...`,
      }
    }

    case 'storage target sync finished': {
      const synced = attrNum(attrs, 'synced') ?? 0
      const rawDur = attrStr(attrs, 'duration')
      const dur = rawDur && rawDur !== '0s' ? formatHumanDuration(rawDur, zh) : ''
      return {
        tone: 'success',
        badge: zh ? '已同步' : 'Synced',
        title: zh
          ? `存储目标「${target}」同步完成：已同步 ${synced} 个仓库${dur ? `（耗时 ${dur}）` : ''}`
          : `Storage target "${target}" synced ${synced} repositories${dur ? ` in ${dur}` : ''}`,
      }
    }

    case 'storage target sync failed': {
      const rawDur = attrStr(attrs, 'duration')
      const dur = rawDur && rawDur !== '0s' ? formatHumanDuration(rawDur, zh) : ''
      return {
        tone: 'error',
        badge: zh ? '同步失败' : 'Sync Failed',
        title: zh
          ? `存储目标「${target}」同步失败${dur ? `（耗时 ${dur}）` : ''}`
          : `Storage target "${target}" sync failed${dur ? ` after ${dur}` : ''}`,
        detail: friendlyErr || undefined,
      }
    }

    case 'backup finished':
    case 'backup finished with errors': {
      const status = attrStr(attrs, 'status')
      const sum = parseGoSummary(attrStr(attrs, 'summary'))
      const sumText = sum ? formatSummaryLine(sum, zh) : ''
      if (status === 'skipped') {
        return {
          tone: 'muted',
          badge: zh ? '已跳过' : 'Skipped',
          title: zh ? '本次备份已跳过（无待执行的备份任务）' : 'Backup run skipped (no tasks configured)',
        }
      }
      if (status === 'partial_success') {
        return {
          tone: 'warn',
          badge: zh ? '部分成功' : 'Partial',
          title: zh
            ? `备份完成（部分成功）${sumText ? `：${sumText}` : ''}`
            : `Backup finished with partial success${sumText ? `: ${sumText}` : ''}`,
          detail: friendlyErr || undefined,
        }
      }
      if (status === 'success' && !rawErr) {
        return {
          tone: 'success',
          badge: zh ? '全部完成' : 'Completed',
          title: zh
            ? `备份全部完成${sumText ? `：${sumText}` : ''}`
            : `Backup completed${sumText ? `: ${sumText}` : ''}`,
        }
      }
      return {
        tone: 'error',
        badge: zh ? '备份失败' : 'Failed',
        title: zh
          ? `备份异常结束${sumText ? `（${sumText}）` : ''}`
          : `Backup failed${sumText ? ` (${sumText})` : ''}`,
        detail: friendlyErr || undefined,
      }
    }

    case 'OAuth callback finished': {
      const ok = attrs?.ok === true || attrStr(attrs, 'ok') === 'true'
      const provider = attrStr(attrs, 'provider')
      return {
        tone: ok ? 'success' : 'warn',
        badge: zh ? '授权' : 'OAuth',
        title: ok
          ? (zh ? `${provider || '网盘'} OAuth 授权回调成功` : `OAuth callback succeeded for ${provider || 'provider'}`)
          : (zh ? `${provider || '网盘'} OAuth 授权回调未完成或会话已过期` : `OAuth callback failed or session expired`),
      }
    }

    case 'invalid heartbeat URL':
    case 'heartbeat request failed':
    case 'heartbeat returned an error':
      return {
        tone: 'warn',
        badge: zh ? '心跳告警' : 'Heartbeat',
        title: entry.msg === 'invalid heartbeat URL'
          ? (zh ? 'Heartbeat 探活地址格式无效' : 'Invalid Heartbeat URL')
          : (zh ? 'Heartbeat 探活请求失败' : 'Heartbeat notification failed'),
        detail: attrStr(attrs, 'http_status') ? `HTTP ${attrStr(attrs, 'http_status')}` : undefined,
      }

    case 'could not encode webhook summary':
    case 'invalid webhook request':
    case 'webhook request failed':
    case 'webhook returned an error':
      return {
        tone: 'warn',
        badge: zh ? '通知告警' : 'Webhook',
        title: entry.msg === 'invalid webhook request'
          ? (zh ? 'Webhook 通知地址格式无效' : 'Invalid Webhook URL')
          : (zh ? 'Webhook 告警推送失败' : 'Webhook notification failed'),
        detail: attrStr(attrs, 'http_status') ? `HTTP ${attrStr(attrs, 'http_status')}` : undefined,
      }

    default: {
      const tone: LogTone = entry.level === 'ERROR'
        ? 'error'
        : entry.level === 'WARN'
          ? 'warn'
          : entry.level === 'DEBUG'
            ? 'muted'
            : 'info'
      const badge = entry.level === 'ERROR'
        ? (zh ? '错误' : 'Error')
        : entry.level === 'WARN'
          ? (zh ? '警告' : 'Warn')
          : entry.level === 'DEBUG'
            ? (zh ? '调试' : 'Debug')
            : (zh ? '信息' : 'Info')
      const extra = Object.entries(attrs ?? {})
        .filter(([k]) => k !== 'run_id')
        .map(([k, v]) => `${k}=${String(v)}`)
        .join(' · ')
      return {
        tone,
        badge,
        progress,
        title: entry.msg,
        detail: extra || undefined,
      }
    }
  }
}
