// Unified API client for octobackup WebUI.
// Handles 401 debounce redirect, 409 conflict, 429 rate-limit.

export interface MetaResponse {
  version: string
  auth_required: boolean
  authenticated: boolean
  webui_enabled: boolean
}

export interface ActiveRun {
  run_id: string
  mode: string
  started_at: string
}

export interface Summary {
  total: number
  updated: number
  skipped: number
  empty: number
  failed: number
}

export interface Run {
  run_id: string
  mode: string
  status: string
  started_at: string
  finished_at?: string
  summary: Summary
  error?: string
}

export interface SourceSummary {
  id: string
  account_id?: string
  name?: string
  type: string
  repo_count: number
  username?: string
  email?: string
  last_backup_at?: string
  last_status?: string
  last_error?: string
  failed_count?: number
}

export interface TargetSummary {
  id: string
  type: string
  name?: string
  last_synced_count: number
  last_synced_at?: string
  last_status?: string
  last_error?: string
}

export interface SchedulePayload {
  enabled: boolean
  cron?: string
  next_run_at?: string
}

export interface StatusResponse {
  running: boolean
  active_run: ActiveRun | null
  data_dir: string
  repo_count: number
  last_run: Run | null
  recent_runs: Run[]
  summary: Summary
  accounts?: SourceSummary[]
  sources: SourceSummary[]
  targets: TargetSummary[]
  schedule: SchedulePayload
}

export interface PublicStatusResponse {
  running: boolean
  repo_count: number
  last_run: {
    status: string
    started_at: string
    finished_at?: string
    summary: Summary
  } | null
}

export interface RepoDTO {
  key: string
  source_id: string
  host: string
  full_name: string
  private: boolean
  status: string
  pushed_at?: string
  last_full_fetch_at?: string
  last_success_at?: string
  consecutive_failures: number
  last_error: string
  local_path: string
  wiki_path?: string
  lfs_fetched?: boolean
  archive_path?: string
  snapshot_fallback?: boolean
  orphan_source?: boolean
}

export interface ReposResponse {
  total: number
  page: number
  page_size: number
  repos: RepoDTO[]
  available_sources?: string[]
}

export interface DeleteReposResult {
  deleted: number
  deleted_files: number
  kept_shared_files: number
}

export interface RunsResponse {
  runs: Run[]
}

export interface LogEntry {
  seq: number
  time: string
  level: string
  msg: string
  attrs?: Record<string, unknown>
}

export interface LogsResponse {
  entries: LogEntry[]
  next_seq: number
  truncated: boolean
}

export interface TriggerResponse {
  run_id: string
}

export interface ConflictError {
  run_id: string
  retry_after: number
}

export class ApiError extends Error {
  constructor(
    public readonly status: number,
    message: string,
    public readonly body?: unknown,
  ) {
    super(message)
    this.name = 'ApiError'
  }
}

export class ConflictApiError extends ApiError {
  constructor(
    public readonly conflict: ConflictError,
  ) {
    super(409, `Backup already running: ${conflict.run_id}`, conflict)
    this.name = 'ConflictApiError'
  }
}

export class RateLimitApiError extends ApiError {
  constructor(
    public readonly retryAfter: number,
    message: string,
  ) {
    super(429, message, { retry_after: retryAfter })
    this.name = 'RateLimitApiError'
  }
}

// Global debounce flag: prevents concurrent 401 → redirect storms from multiple pollers.
let _redirecting = false

export function resetRedirectingFlag() {
  _redirecting = false
}

const CSRF_HEADER = 'X-Octobackup-Requested-With'
const CSRF_VALUE = '1'

async function request<T>(
  method: string,
  path: string,
  body?: unknown,
  skipAuthRedirect = false,
): Promise<T> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
  }
  if (method === 'POST' || method === 'PUT' || method === 'PATCH' || method === 'DELETE') {
    headers[CSRF_HEADER] = CSRF_VALUE
  }

  const res = await fetch(path, {
    method,
    headers,
    credentials: 'include',
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })

  if (res.status === 401 && !skipAuthRedirect) {
    if (!_redirecting) {
      _redirecting = true
      const next = encodeURIComponent(window.location.pathname + window.location.search)
      window.location.replace(`/login?next=${next}`)
    }
    throw new ApiError(401, 'Unauthorized')
  }

  if (res.status === 409) {
    const data = (await res.json()) as ConflictError
    throw new ConflictApiError(data)
  }

  if (res.status === 429) {
    const retryAfter = parseInt(res.headers.get('Retry-After') ?? '60', 10)
    let msg = `Too many requests, retry in ${retryAfter}s`
    try {
      const data = (await res.json()) as { error?: string }
      if (data.error) msg = data.error
    } catch { /* ignore */ }
    throw new RateLimitApiError(retryAfter, msg)
  }

  if (!res.ok) {
    let msg = `HTTP ${res.status}`
    try {
      const data = (await res.json()) as { error?: string }
      if (data.error) msg = data.error
    } catch { /* ignore */ }
    throw new ApiError(res.status, msg)
  }

  if (res.status === 204) return undefined as unknown as T
  return res.json() as Promise<T>
}

// ---- Endpoints ----

export async function getMeta(): Promise<MetaResponse> {
  return request<MetaResponse>('GET', '/api/v1/meta', undefined, true)
}

export async function login(token: string): Promise<{ ok: boolean }> {
  return request<{ ok: boolean }>('POST', '/api/v1/auth/login', { token }, true)
}

export async function logout(): Promise<void> {
  await request<{ ok: boolean }>('POST', '/api/v1/auth/logout', undefined, true)
}

export async function getStatus(): Promise<StatusResponse | PublicStatusResponse> {
  return request<StatusResponse | PublicStatusResponse>('GET', '/api/v1/status')
}

export interface ReposParams {
  source?: string
  status?: string
  private?: 'true' | 'false'
  q?: string
  page?: number
  page_size?: number
}

export async function getRepos(params: ReposParams = {}): Promise<ReposResponse> {
  const q = new URLSearchParams()
  if (params.source) q.set('source', params.source)
  if (params.status) q.set('status', params.status)
  if (params.private) q.set('private', params.private)
  if (params.q) q.set('q', params.q)
  if (params.page) q.set('page', String(params.page))
  if (params.page_size) q.set('page_size', String(params.page_size))
  const qs = q.toString()
  return request<ReposResponse>('GET', `/api/v1/repos${qs ? '?' + qs : ''}`)
}

export async function deleteRepos(keys: string[], deleteFiles: boolean): Promise<DeleteReposResult> {
  return request<DeleteReposResult>('POST', '/api/v1/repos/delete', {
    keys,
    delete_files: deleteFiles,
  })
}

export async function getRuns(): Promise<RunsResponse> {
  return request<RunsResponse>('GET', '/api/v1/runs')
}

export interface LogsParams {
  since?: number
  level?: string
  limit?: number
}

export async function getLogs(params: LogsParams = {}): Promise<LogsResponse> {
  const q = new URLSearchParams()
  if (params.since !== undefined) q.set('since', String(params.since))
  if (params.level && params.level !== 'ALL') q.set('level', params.level)
  if (params.limit) q.set('limit', String(params.limit))
  const qs = q.toString()
  return request<LogsResponse>('GET', `/api/v1/logs${qs ? '?' + qs : ''}`)
}

export async function trigger(mode: 'incremental' | 'full'): Promise<TriggerResponse> {
  return request<TriggerResponse>('POST', '/api/v1/trigger', { mode })
}

// ---- Config management (Settings / Setup wizard) ----

export type TokenSource = 'env' | 'file' | 'managed' | 'none'

export interface AccountConfig {
  id: string
  name: string
  type: 'github' | 'gitea' | 'forgejo' | string
  base_url: string
  token_env: string
  token_configured: boolean
  token_source: TokenSource | string
}

export interface SourceConfig {
  id: string
  name: string
  account_id: string
  type: 'github' | 'gitea' | 'forgejo' | string
  base_url: string
  token_env: string
  token_configured: boolean
  token_source: TokenSource | string
  affiliation: string
  orgs: string[]
  exclude_orgs: string[]
  include: string[]
  exclude: string[]
  include_forks: boolean
  include_archived: boolean
  include_wikis: boolean
  include_gists: boolean
  include_starred: boolean
  include_lfs: boolean
  targets: string[]
}

export interface TargetConfig {
  id: string
  name: string
  type: string
  mode: string
  remote: string
  backup_dir: string
  extra_flags: string[]
  base_url: string
  token_env: string
  token_configured: boolean
  token_source: TokenSource | string
  target_owner: string
  visibility: string
  remote_path: string
  endpoint: string
  bucket: string
  region: string
  access_key: string
  username: string
  oauth_account: string
  oauth_client_id: string
  client_secret_configured: boolean
  timeout: string
}

export interface BackupConfig {
  data_dir: string
  max_concurrency: number
  request_interval: string
  repo_timeout: string
  min_free_disk_mb: number
  skip_unchanged: boolean
  force_refresh_every: string
  prune_refs: boolean
  orphan_repos: string
  verify_on_full: boolean
  repair_after_failures: number
}

export interface ScheduleConfig {
  enabled: boolean
  cron: string
  run_on_startup: boolean
}

export interface HeartbeatConfig {
  url: string
  failure_url: string
}

export interface WebhookConfig {
  enabled: boolean
  url: string
  on_failure_only: boolean
}

export interface NotificationsConfig {
  webhook: WebhookConfig
}

export interface ConfigResponse {
  writable: boolean
  config_path: string
  accounts: AccountConfig[]
  sources: SourceConfig[]
  targets: TargetConfig[]
  backup: BackupConfig
  schedule: ScheduleConfig
  heartbeat: HeartbeatConfig
  notifications: NotificationsConfig
  yaml: string
}

export interface ConfigUpdatePayload {
  accounts: AccountConfig[]
  sources: SourceConfig[]
  targets: TargetConfig[]
  backup: BackupConfig
  schedule: ScheduleConfig
  heartbeat: HeartbeatConfig
  notifications: NotificationsConfig
  secrets?: Record<string, string>
}

export interface ProbeRequest {
  account_id?: string
  source_id?: string
  type: string
  base_url?: string
  token_env?: string
  token?: string
  affiliation?: string
  orgs?: string[]
  include_forks?: boolean
  include_archived?: boolean
}

export interface ProbeRepo {
  id: string
  owner: string
  name: string
  full_name: string
  private: boolean
  fork: boolean
  archived: boolean
  has_wiki: boolean
  description?: string
  pushed_at?: string
}

export interface ProbeAccount {
  username?: string
  email?: string
  name?: string
}

export interface ProbeResponse {
  count: number
  repos: ProbeRepo[]
  account?: ProbeAccount
}

export interface RevealSecretResponse {
  token: string
  source: string
}

export async function getConfig(): Promise<ConfigResponse> {
  return request<ConfigResponse>('GET', '/api/v1/config')
}

export async function updateConfig(payload: ConfigUpdatePayload): Promise<ConfigResponse> {
  return request<ConfigResponse>('PUT', '/api/v1/config', payload)
}

export async function exportConfig(payload: ConfigUpdatePayload): Promise<{ yaml: string }> {
  return request<{ yaml: string }>('POST', '/api/v1/config/export', payload)
}

export async function revealConfigSecret(kind: 'account' | 'source' | 'target', id: string): Promise<RevealSecretResponse> {
  return request<RevealSecretResponse>('POST', '/api/v1/config/reveal-secret', { kind, id })
}

export interface TargetProbeRequest {
  id?: string
  type: string
  base_url?: string
  target_owner?: string
  visibility?: string
  token_env?: string
  token?: string
  client_secret?: string
  mode?: string
  remote?: string
  backup_dir?: string
  extra_flags?: string[]
  remote_path?: string
  endpoint?: string
  bucket?: string
  region?: string
  access_key?: string
  username?: string
  oauth_client_id?: string
}

export interface TargetProbeResult {
  ok: boolean
  account?: string
  message: string
}

export interface OAuthProvidersResponse {
  providers: Record<string, { configured: boolean }>
}

export interface OAuthStartRequest {
  target_id?: string
  provider: string
  client_id?: string
  client_secret?: string
  redirect_uri?: string
  manual?: boolean
}

export interface OAuthStartResponse {
  authorize_url: string
  state: string
}

export interface OAuthExchangeRequest {
  target_id?: string
  provider: string
  state?: string
  code: string
  client_id?: string
  client_secret?: string
  redirect_uri?: string
}

export interface OAuthExchangeResponse {
  ok: boolean
  provider: string
  account?: string
  token_ref: string
}

export interface OAuthStatusResponse {
  status: 'pending' | 'done' | 'expired'
  ok?: boolean
  provider?: string
  account?: string
  token_ref?: string
  error?: string
}

export async function probeSource(req: ProbeRequest): Promise<ProbeResponse> {
  return request<ProbeResponse>('POST', '/api/v1/sources/probe', req)
}

export async function probeTarget(req: TargetProbeRequest): Promise<TargetProbeResult> {
  return request<TargetProbeResult>('POST', '/api/v1/targets/probe', req)
}

export async function getOAuthProviders(): Promise<OAuthProvidersResponse> {
  return request<OAuthProvidersResponse>('GET', '/api/v1/oauth/providers')
}

export async function startOAuth(req: OAuthStartRequest): Promise<OAuthStartResponse> {
  return request<OAuthStartResponse>('POST', '/api/v1/oauth/start', req)
}

export async function exchangeOAuthCode(req: OAuthExchangeRequest): Promise<OAuthExchangeResponse> {
  return request<OAuthExchangeResponse>('POST', '/api/v1/oauth/exchange', req)
}

export async function getOAuthStatus(state: string): Promise<OAuthStatusResponse> {
  return request<OAuthStatusResponse>('GET', `/api/v1/oauth/status?state=${encodeURIComponent(state)}`)
}
