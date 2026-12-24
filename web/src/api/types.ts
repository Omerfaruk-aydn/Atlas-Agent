// Wire types of the Atlas web gateway (internal/webui). Message and
// session shapes are the server's own (internal/proto); the gateway relays
// them unchanged.

export type Role = "user" | "assistant" | "system" | "tool"

export type FinishReason = "end_turn" | "max_tokens" | "tool_use" | "canceled" | "error" | "content_filter" | (string & {})

export type Part =
  | { type: "text"; data: { text: string } }
  | { type: "reasoning"; data: { thinking: string; signature?: string; started_at?: number; finished_at?: number } }
  | { type: "image_url"; data: { url: string; detail?: string } }
  | { type: "binary"; data: { Path: string; MIMEType: string; Data: string } }
  | { type: "tool_call"; data: { id: string; name: string; input: string; type?: string; finished?: boolean } }
  | {
      type: "tool_result"
      data: {
        tool_call_id: string
        name: string
        content: string
        data?: string
        mime_type?: string
        metadata?: string
        is_error: boolean
      }
    }
  | { type: "finish"; data: { reason: FinishReason; time: number; message?: string; details?: string } }
  | { type: "shell_command"; data: { command: string; output: string; exit_code: number } }

export interface Message {
  id: string
  role: Role
  session_id: string
  parts: Part[]
  model: string
  provider: string
  created_at: number
  updated_at: number
  is_summary_message?: boolean
}

export interface Todo {
  content: string
  status: string
  active_form: string
}

export interface Session {
  id: string
  parent_session_id: string
  title: string
  message_count: number
  prompt_tokens: number
  completion_tokens: number
  summary_message_id: string
  cost: number
  todos?: Todo[]
  created_at: number
  updated_at: number
  is_busy: boolean
  attached_clients: number
}

export interface WorkspaceView {
  id: string
  path: string
  name: string
  connected: boolean
  server_version?: string
  usage_profile?: string
  agent_ready: boolean
  configured: boolean
  permission_mode?: PermissionMode
}

export interface Bootstrap {
  csrf: string
  instance: string
  version: string
  started_at: number
  server: { address: string; reachable: boolean; version: string; platform: string }
  workspaces: WorkspaceView[]
}

export interface Project {
  path: string
  name: string
  last_used?: number
}

export type PermissionMode = "manual" | "auto_accept_edits" | "plan" | "bypass"

export interface PermissionRequest {
  id: string
  session_id: string
  tool_call_id: string
  tool_name: string
  description: string
  action: string
  params: unknown
  path: string
}

export interface QuestionChoice {
  id: string
  label: string
  description?: string
}

export interface QuestionItem {
  id: string
  type: "yes_no" | "single_choice" | "multi_choice" | "free_text" | (string & {})
  label?: string
  question: string
  description?: string
  choices?: QuestionChoice[]
}

export interface QuestionRequest {
  id: string
  session_id: string
  tool_call_id: string
  questions: QuestionItem[]
  confirm_title?: string
  confirm_description?: string
}

export interface QuestionResponse {
  request_id: string
  selected_ids?: string[]
  fill_in_text?: string
  yes?: boolean
}

export interface Pending {
  permissions: PermissionRequest[]
  questions: QuestionRequest[]
}

export interface ModelInfo {
  id: string
  name: string
  context_window?: number
  can_reason: boolean
  reasoning_levels?: string[]
  default_reasoning_effort?: string
  supports_images: boolean
  free?: boolean
  cost_per_1m_in?: number
  cost_per_1m_out?: number
}

export interface ProviderInfo {
  id: string
  name: string
  models: ModelInfo[]
}

export interface SelectedModel {
  provider: string
  model: string
  reasoning_effort?: string
  think?: boolean
}

export interface Catalog {
  providers: ProviderInfo[] | null
  selected: Record<string, SelectedModel>
  active?: SelectedModel
}

export interface Settings {
  session_mode: string
  active_mode?: string
  modes: { name: string; description: string }[]
  permission_mode: PermissionMode
  /** Whether sessions summarize themselves as the context window fills. */
  auto_compact: boolean
  /** Percent of the context window used before that happens; 0 for the built-in thresholds. */
  auto_compact_at: number
  mcp: { name: string; state: string; error?: string; tools?: number; prompts?: number; resources?: number }[]
  skills: { name: string; path: string; state: string; error?: string }[]
  lsp: { name: string; state: string; diagnostics?: number }[]
}

export interface DirectoryEntry {
  name: string
  path: string
  is_dir: boolean
  size?: number
  modified_at?: number
}

export interface DirectoryListing {
  path: string
  entries: DirectoryEntry[] | null
  truncated?: boolean
}

export interface FileContent {
  path: string
  content: string
  size: number
  modified_at: number
  sha256: string
  truncated?: boolean
  binary?: boolean
}

export interface HistoryFile {
  id: string
  session_id: string
  path: string
  content: string
  version: number
  created_at: number
  updated_at: number
}

export interface Job {
  id: string
  command: string
  description: string
  working_dir: string
  started_at: string
  done: boolean
  status: string
  exit_err?: string
}

export interface JobOutput {
  stdout: string
  stderr: string
  done: boolean
  error?: string
  truncated: boolean
}

export interface AgentHubEntry {
  session_id: string
  title: string
  started_at: string
  cost: number
  message_count: number
  busy: boolean
}

export interface Attachment {
  file_name: string
  mime_type: string
  content: string
}

export interface RunComplete {
  session_id: string
  run_id?: string
  message_id: string
  text?: string
  error?: string
  cancelled?: boolean
}

export interface SessionStatus {
  session_id: string
  busy: boolean
  queued: number
}

/** An event as the gateway relays it: a sequence number, a type, and the
 * server's payload ({type: "created"|"updated"|"deleted", payload: T} for
 * pubsub events). */
export interface HubEvent {
  seq: number
  type: string
  payload: any
}

export interface ApiErrorBody {
  message: string
}

export interface ConnectionView {
  id: "elevenlabs" | "twilio" | "telegram" | "google" | "slack" | "discord" | "github" | "notion" | "outlook" | "mailbox"
  name: string
  description: string
  kind: string
  configured: boolean
  available: boolean
  fields?: Record<string, string>
  secrets?: Record<string, boolean>
}

export interface ConnectionSave {
  api_key?: string
  voice_id?: string
  stt_model?: string
  tts_model?: string
  account_sid?: string
  auth_token?: string
  phone_number?: string
  owner_number?: string
  whatsapp_from?: string
  public_base_url?: string
  bot_token?: string
  chat_id?: string
  client_id?: string
  client_secret?: string
  token?: string
  channel_id?: string
  repository?: string
  tenant?: string
  voice_enabled?: boolean
  mail_address?: string
  mail_secret?: string
}

export interface SlashArgument {
  id: string
  title: string
  description?: string
  required: boolean
}

/** An entry of the composer's "/" menu, as the gateway lists it. */
export interface SlashCommand {
  id: string
  name: string
  description?: string
  kind: "custom" | "workflow" | "skill"
  arguments?: SlashArgument[]
}

export type SwarmMemberState = "working" | "waiting" | "done"

export type SwarmWorkerState = "running" | "done" | "failed" | "cancelled"

export interface SwarmMember {
  name: string
  state: SwarmMemberState
  since: string
  last_post?: string
}

export interface SwarmWorker {
  id: string
  label: string
  state: SwarmWorkerState
  started_at: string
  kind?: SwarmWorkerKind
  finished_at?: string
  last_progress?: string
  verdict?: SwarmVerdict
}

export type SwarmWorkerKind = "author" | "verifier" | "red" | "ghost_user" | (string & {})

export type SwarmVerdict = "pass" | "changes_required" | "blocked" | "clean" | "findings" | "invalid" | (string & {})

export interface SwarmBudget {
  spent_usd: number
  limit_usd?: number
  tokens: number
  limit_tokens?: number
  /** At least 80% of a cap is used. */
  warning?: boolean
  /** A cap is reached; no new workers start. */
  exhausted?: boolean
}

export interface SwarmMessage {
  seq: number
  name: string
  text: string
  time: string
  to: string[]
}

export interface SwarmStatus {
  active: boolean
  task?: string
  started_at?: string
  members: SwarmMember[]
  workers: SwarmWorker[]
  messages: SwarmMessage[]
  alerts: string[]
  budget?: SwarmBudget
  max_workers?: number
}

export interface HomeNetworkAddress {
  Interface: string
  Address: string
}

export interface RemotePairing {
  url: string
  qr_data_url: string
  expires_at: number
}

export interface RemotePendingDevice {
  id: string
  name: string
  code: string
  user_agent?: string
  remote?: string
  expires_at: number
}

export interface RemoteDevice {
  id: string
  name: string
  created_at: number
  last_seen: number
  previews: boolean
  user_agent?: string
}

export interface RemoteWANProviders {
  cloudflared: boolean
  tailscale: boolean
  relay_url?: string
}

export type RemoteNetworkMode = "local" | "lan" | "wan"
export type RemoteWANProvider = "auto" | "cloudflared" | "tailscale" | "relay"

export interface RemoteStartOptions {
  mode: RemoteNetworkMode
  lanAddress?: string
  wanProvider?: RemoteWANProvider
  relayUrl?: string
}

export interface RemoteStatus {
  running: boolean
  mode: "off" | "local" | "lan" | "relay" | "funnel" | "tunnel" | string
  urls: string[]
  fingerprint?: string
  relay_host?: string
  relay_connected: boolean
  wan_provider?: RemoteWANProvider | string
  wan_providers?: RemoteWANProviders
  lan_addresses: HomeNetworkAddress[]
  selected_lan?: string
  pending: RemotePendingDevice[]
  devices: RemoteDevice[]
  pairing?: RemotePairing
}

export interface SecurityScope {
  targets: string[]
  exclude?: string[]
  allow_active: boolean
  rate_limit?: number
  timeout_seconds?: number
  note?: string
  updated_at?: string
}

export interface SecurityTool {
  id: string
  name: string
  description: string
  category: string
  binary: string
  install_hint?: string
  active: boolean
  native?: boolean
  installed: boolean
  path?: string
}

export interface SecurityRunSummary {
  id: string
  adapter: string
  target: string
  active?: boolean
  status: string
  error?: string
  started_at: string
  finished_at?: string
  duration_ms?: number
  findings: number
  by_severity?: Record<string, number>
  summary?: string
}

export interface SecurityEvidence {
  id: string
  kind: string
  source: string
  summary: string
  excerpt: string
  sha256: string
}

export interface SecurityFinding {
  id: string
  title: string
  severity: string
  status: string
  category?: string
  tool: string
  template?: string
  target: string
  matched_at?: string
  description?: string
  remediation?: string
  cwe?: string[]
  cve?: string[]
  references?: string[]
  tags?: string[]
  evidence_ids?: string[]
}

export interface SecurityArtifact {
  id: string
  kind: string
  path: string
  summary?: string
  size: number
  sha256: string
  created_at?: string
}

export interface SecurityRun {
  id: string
  adapter: string
  target: string
  active?: boolean
  status: string
  error?: string
  summary?: string
  command?: string[]
  findings: SecurityFinding[]
  evidence?: SecurityEvidence[]
  artifacts?: SecurityArtifact[]
  options?: Record<string, unknown>
}

export interface SecurityOverview {
  scope: SecurityScope
  tools: SecurityTool[]
  runs: SecurityRunSummary[]
  reference_count: number
}

export interface SecurityTopic {
  id: string
  title: string
  category: string
  summary: string
  checks?: string[]
  validation?: string[]
  owasp?: string
  payloads?: string
  tags?: string[]
}

export interface SecurityTemplate {
  id: string
  name: string
  severity: string
  description?: string
  tags?: string[]
  source: string
  path?: string
  request_count: number
}

export interface SecurityAsset {
  id: string
  kind: string
  value: string
  host?: string
  port?: string
  scheme?: string
  attributes?: Record<string, unknown>
  tags?: string[]
  sources?: string[]
  run_ids?: string[]
  findings: number
  by_severity?: Record<string, number>
  first_seen?: string
  last_seen?: string
  last_observed_by?: string
}

export interface SecurityGraphEdge {
  id: string
  from: string
  to: string
  kind: string
  label?: string
  sources?: string[]
}

export interface SecurityGraph {
  version: number
  updated_at?: string
  processed_runs?: string[]
  assets: SecurityAsset[]
  edges: SecurityGraphEdge[]
}

export interface SecurityCoverageCell {
  adapter: string
  last_run_id?: string
  status?: string
  active?: boolean
  findings: number
  by_severity?: Record<string, number>
  last_run_at?: string
}

export interface SecurityCoverageRow {
  target: string
  cells: SecurityCoverageCell[]
  missing?: string[]
}

export interface SecurityCoverage {
  generated_at: string
  targets: SecurityCoverageRow[]
  uncovered?: string[]
  total_runs: number
}

export interface SecurityPlanStep {
  id: string
  adapter: string
  status: string
  run_id?: string
  error?: string
}

export interface SecurityPlan {
  id: string
  preset: string
  target: string
  active?: boolean
  skip_missing: boolean
  note?: string
  status: string
  steps: SecurityPlanStep[]
  created_at: string
  updated_at?: string
  finished_at?: string
}

export interface SecurityNotificationTarget {
  id: string
  kind: string
  url: string
  events?: string[]
  min_severity?: string
  secret?: string
  disabled?: boolean
  note?: string
}

export interface SecurityOOBConfig {
  listen?: string
  public_base?: string
  wait_ms?: number
}

export interface SecurityIntegrationConfig {
  notifications: SecurityNotificationTarget[]
  oob: SecurityOOBConfig
  updated_at?: string
}

export interface SecurityDeliveryResult {
  target_id: string
  event: string
  status: string
  http_status?: number
  error?: string
}

export interface SecurityProgramAsset {
  target: string
  type?: string
  note?: string
}

export interface SecurityProgram {
  name?: string
  platform?: string
  handle?: string
  url?: string
  policy?: string
  in_scope: SecurityProgramAsset[]
  out_of_scope?: string[]
  rate_limit?: number
  notes?: string
  updated_at?: string
}

export interface SecurityProgramState {
  program: SecurityProgram
  scope: SecurityScope
  program_file?: string
  changed?: boolean
}

export interface SecurityTriageValidation {
  id: string
  kind: string
  status: string
  summary: string
  request?: string
  response?: string
  evidence_id?: string
  excerpt?: string
  sha256?: string
  duration_ms?: number
  at: string
}

export interface SecurityTriageRecord {
  key: string
  run_id?: string
  finding_id?: string
  target?: string
  title?: string
  tool?: string
  template?: string
  status: string
  severity?: string
  cvss?: string
  cvss_score?: number
  cvss_rating?: string
  cwe?: string[]
  impact?: string
  steps?: string
  poc?: string
  notes?: string
  duplicate_of?: string
  first_seen_at?: string
  last_seen_at?: string
  updated_at?: string
  first_seen_run_id?: string
  last_seen_run_id?: string
  resolved_run_id?: string
  validations?: SecurityTriageValidation[]
}

export interface SecurityFindingView extends SecurityFinding {
  key: string
  triage?: SecurityTriageRecord
}

export interface SecurityTriageUpdate {
  status?: string
  severity?: string
  cvss?: string
  clear_cvss?: boolean
  cwe?: string[]
  impact?: string
  steps?: string
  notes?: string
  poc?: string
  duplicate_of?: string
}

export interface SecurityValidationOutcome {
  run_id: string
  finding_id: string
  key: string
  finding_status: string
  triage: SecurityTriageRecord
  validation: SecurityTriageValidation
}

export interface SecurityRetestFinding {
  key: string
  finding_id?: string
  title: string
  severity: string
  status?: string
  target?: string
}

export interface SecurityRetestResult {
  baseline_run_id: string
  new_run_id: string
  status: string
  total_baseline: number
  total_new: number
  resolved: SecurityRetestFinding[]
  still_present: SecurityRetestFinding[]
  new: SecurityRetestFinding[]
  error?: string
}

export interface SecurityScriptInfo {
  name: string
  size: number
  sha256: string
  updated_at?: string
  interpreter: string
}

export interface SecurityScriptList {
  directory: string
  scripts: SecurityScriptInfo[]
}

export interface SecurityTrafficRecord {
  id: string
  method: string
  url: string
  host?: string
  status: number
  request_headers?: Record<string, string[]>
  response_headers?: Record<string, string[]>
  request_body?: string
  response_body?: string
  request_bytes?: number
  response_bytes?: number
  duration_ms: number
  at: string
  blocked?: boolean
  block_reason?: string
  error?: string
}

export interface SecurityTrafficLogSummary {
  id: string
  started_at: string
  finished_at?: string
  listen: string
  requests: number
  blocked: number
  dropped?: number
}

export interface SecurityTrafficLog extends SecurityTrafficLogSummary {
  records: SecurityTrafficRecord[]
}

export interface DebugArtifact {
  name: string
  path: string
  size: number
  sha256: string
  media_type?: string
  created_at?: string
}

export interface DebugLinks {
  investigation_ids?: string[]
  files?: string[]
  commits?: string[]
  related_cases?: string[]
  urls?: string[]
}

export interface DebugRootCause {
  summary: string
  mechanism?: string
  category?: string
  file?: string
  line?: number
  function?: string
  commit?: string
  causal_chain?: string[]
  confirmed: boolean
  evidence_ids?: string[]
  recorded_at: string
}

export interface DebugFix {
  summary: string
  description?: string
  files?: string[]
  commit?: string
  regression_test?: string
  applied: boolean
  recorded_at: string
}

export interface DebugVerification {
  status: string
  command?: string
  summary?: string
  run_id?: string
  evidence_ids?: string[]
  verified_at?: string
}

export interface DebugHypothesis {
  id: string
  statement: string
  status: string
  confidence: number
  prediction?: string
  test_plan?: string
  summary?: string
  evidence_ids?: string[]
  created_at: string
  decided_at?: string
}

export interface DebugEvidence {
  id: string
  kind: string
  source?: string
  summary: string
  excerpt?: string
  sha256: string
  artifact?: string
  run_id?: string
  hypothesis_ids?: string[]
  created_at: string
}

export interface DebugTimelineEvent {
  time: string
  kind: string
  summary: string
  run_id?: string
  evidence_id?: string
}

export interface DebugCase {
  id: string
  signature: string
  title: string
  summary?: string
  status: string
  severity: string
  language?: string
  component?: string
  environment?: string
  revision?: string
  repro_command?: string
  trigger?: string
  expected?: string
  actual?: string
  error?: string
  tags?: string[]
  duplicate_of?: string
  created_at: string
  updated_at: string
  closed_at?: string
  root_cause?: DebugRootCause
  fix?: DebugFix
  verification?: DebugVerification
  hypotheses?: DebugHypothesis[]
  evidence?: DebugEvidence[]
  timeline?: DebugTimelineEvent[]
  artifacts?: DebugArtifact[]
  runs?: string[]
  notes?: string[]
  links?: DebugLinks
}

export interface DebugCaseSummary {
  id: string
  signature: string
  title: string
  status: string
  severity: string
  language?: string
  component?: string
  category?: string
  root_cause_state?: string
  updated_at: string
  evidence: number
  hypotheses: number
  open_hypotheses: number
  runs: number
  has_fix?: boolean
  verified?: boolean
}

export interface DebugRunSummary {
  id: string
  case_id: string
  kind: string
  status: string
  summary?: string
  started_at: string
  duration_ms: number
}

export interface DebugFrame {
  index: number
  func: string
  file?: string
  line?: number
  column?: number
  module?: string
  project?: boolean
}

export interface DebugSignal {
  category: string
  strength: string
  title: string
  matched?: string
  line?: number
  advice?: string
  topic?: string
}

export interface DebugSuspect {
  file?: string
  line?: number
  function?: string
  reason: string
  score: number
}

export interface DebugSuggestedHypothesis {
  statement: string
  prediction?: string
  test_plan?: string
  category?: string
  topic?: string
}

export interface DebugSourceSnippet {
  file: string
  start_line: number
  line?: number
  function?: string
  excerpt: string
}

export interface DebugAnalysis {
  language?: string
  exception?: string
  message?: string
  category?: string
  signature?: string
  crash?: boolean
  frames?: DebugFrame[]
  project_frames?: DebugFrame[]
  signals?: DebugSignal[]
  suspects?: DebugSuspect[]
  suggested_hypotheses?: DebugSuggestedHypothesis[]
  next_steps?: string[]
  source_context?: DebugSourceSnippet[]
  error_lines?: string[]
}

export interface DebugLogGroup {
  template: string
  level: string
  count: number
  first_at?: string
  last_at?: string
  example: string
  line?: number
}

export interface DebugLogBucket {
  start: string
  count: number
}

export interface DebugLogAnalysis {
  lines: number
  counts: Record<string, number>
  top_messages?: DebugLogGroup[]
  errors?: DebugLogGroup[]
  signals?: DebugSignal[]
  error_buckets?: DebugLogBucket[]
  correlations?: string[]
  first_error?: string
  last_error?: string
  signature?: string
  summary: string
}

export interface DebugRunFinding {
  file: string
  line: number
  severity: string
  category: string
  rule: string
  message: string
  excerpt?: string
  topic?: string
}

export interface DebugScanResult {
  files_scanned: number
  files_skipped: number
  findings?: DebugRunFinding[]
  summary: string
  truncated?: boolean
}

export interface DebugToolVersion {
  name: string
  path?: string
  version?: string
  error?: string
}

export interface DebugRepoState {
  available: boolean
  branch?: string
  commit?: string
  subject?: string
  dirty?: boolean
  error?: string
}

export interface DebugEnvResult {
  os: string
  arch: string
  working_dir: string
  repo: DebugRepoState
  tools?: DebugToolVersion[]
  manifests?: string[]
  env_names?: string[]
  summary: string
}

export interface DebugGitCommit {
  hash: string
  short_hash: string
  author?: string
  date?: string
  subject: string
  files?: string[]
  why?: string
}

export interface DebugGitBlame {
  file: string
  line: number
  commit: string
  author?: string
  date?: string
  summary?: string
}

export interface DebugGitResult {
  repo: DebugRepoState
  files?: string[]
  commits?: DebugGitCommit[]
  blames?: DebugGitBlame[]
  summary: string
}

export interface DebugBisectStep {
  revision: string
  exit_code: number
  verdict: string
  duration_ms: number
  output?: string
}

export interface DebugBisectResult {
  good: string
  bad: string
  command: string
  culprit?: string
  culprit_subject?: string
  culprit_files?: string[]
  steps?: DebugBisectStep[]
  reset_done: boolean
  summary: string
}

export interface DebugDAPImport {
  investigation_id: string
  title?: string
  outcome?: string
  conclusion?: string
  hypotheses: number
  evidence_ids?: string[]
  summary: string
}

export interface DebugResolvedFrame {
  index: number
  address: string
  func?: string
  file?: string
  line?: number
  column?: number
  module?: string
  offset?: string
  source?: string
  inline?: string[]
  resolved: boolean
  project?: boolean
}

export interface DebugSymbolizationResult {
  file: string
  format: string
  arch: string
  image_base?: string
  entry?: string
  has_dwarf: boolean
  has_go_symbols: boolean
  frames?: DebugResolvedFrame[]
  unresolved?: string[]
  truncated?: boolean
  summary: string
}

export interface DebugMinidumpModule {
  base: string
  size: number
  name: string
  symbol_file?: string
  has_symbols?: boolean
  symbolized?: number
}

export interface DebugMinidumpThread {
  id: number
  crashed?: boolean
  stack_start?: string
  stack_size?: number
  frames: number
}

export interface DebugMinidumpResult {
  file: string
  arch: string
  os?: string
  exception?: string
  exception_code?: string
  message?: string
  crash_thread: number
  fault_address?: string
  modules?: DebugMinidumpModule[]
  threads?: DebugMinidumpThread[]
  frames?: DebugResolvedFrame[]
  unresolved_frames?: DebugResolvedFrame[]
  trace: string
  symbolized: number
  total_frames: number
  summary: string
  unwind_strategy?: string
}

export interface DebugRun {
  id: string
  case_id: string
  kind: string
  status: string
  started_at: string
  finished_at: string
  duration_ms: number
  target?: string
  language?: string
  summary?: string
  error?: string
  signature?: string
  exit_code?: number
  reproduced?: boolean
  truncated?: boolean
  analysis?: DebugAnalysis
  logs?: DebugLogAnalysis
  git?: DebugGitResult
  bisect?: DebugBisectResult
  scan?: DebugScanResult
  env?: DebugEnvResult
  dap?: DebugDAPImport
  verification?: DebugVerification
  symbols?: DebugSymbolizationResult
  minidump?: DebugMinidumpResult
  output?: string
  evidence_ids?: string[]
  artifacts?: DebugArtifact[]
}

export interface DebugRunOutcome {
  run: DebugRun
  case?: DebugCase
}

export interface DebugOverviewData {
  cases: DebugCaseSummary[]
  total: number
  by_status: Record<string, number>
  by_severity: Record<string, number>
  reference_count: number
  recent_runs?: DebugRunSummary[]
}

export interface DebugOverview {
  overview: DebugOverviewData
  store_dir: string
}

export interface DebugTopic {
  id: string
  title: string
  category: string
  summary: string
  symptoms?: string[]
  checks?: string[]
  experiments?: string[]
  pitfalls?: string[]
  tags?: string[]
}

export interface DebugInvestigation {
  id: string
  title: string
  status: string
  outcome?: string
  updated_at: string
}

export interface SageSettings {
  enabled?: boolean
  evidence_gates?: boolean
  decision_record?: boolean
  reasoning_boost?: boolean
  disabled_personas?: string[]
  pinned_personas?: string[]
}

export interface SageStatus {
  enabled: boolean
  active?: string[]
  pinned?: string[]
  override?: boolean
  revision?: number
  reason?: string
  config_enabled: boolean
  evidence_gates: boolean
  decision_record: boolean
  reasoning_boost: boolean
}

export interface SagePersona {
  name: string
  title: string
  summary: string
  triggers?: string[]
  globs?: string[]
  evidence?: string[]
  order?: number
  priority?: number
  builtin?: boolean
  path?: string
  playbook?: string
}

export interface SageOverview {
  session_id?: string
  settings: SageSettings
  status: SageStatus
  personas: SagePersona[]
}

export interface SageSettingsPatch {
  enabled?: boolean
  evidence_gates?: boolean
  decision_record?: boolean
  reasoning_boost?: boolean
  disabled_personas?: string[]
  pinned_personas?: string[]
}

export interface SagePersonaInput {
  name: string
  title: string
  summary: string
  triggers?: string[]
  globs?: string[]
  evidence?: string[]
  order?: number
  priority?: number
  playbook: string
  scope?: "project" | "user"
}
