// The one place the web client talks to Atlas. Components never call
// fetch themselves: every endpoint, the CSRF token and retry policy live
// here, so the wire contract with internal/webui is in a single file.

import type {
  AgentHubEntry,
  Attachment,
  Bootstrap,
  Catalog,
  ConnectionSave,
  ConnectionView,
  DebugCase,
  DebugCaseSummary,
  DebugEvidence,
  DebugFix,
  DebugHypothesis,
  DebugInvestigation,
  DebugOverview,
  DebugRootCause,
  DebugRun,
  DebugRunOutcome,
  DebugRunSummary,
  DebugTopic,
  DirectoryListing,
  FileContent,
  HistoryFile,
  Job,
  JobOutput,
  Message,
  Pending,
  PermissionMode,
  Project,
  QuestionResponse,
  RemotePairing,
  RemoteStartOptions,
  RemoteStatus,
  Session,
  SecurityCoverage,
  SecurityGraph,
  SecurityDeliveryResult,
  SecurityFindingView,
  SecurityIntegrationConfig,
  SecurityNotificationTarget,
  SecurityOOBConfig,
  SecurityOverview,
  SecurityPlan,
  SecurityProgram,
  SecurityProgramState,
  SecurityRetestResult,
  SecurityRun,
  SecurityScope,
  SecurityScriptInfo,
  SecurityScriptList,
  SecurityTemplate,
  SecurityTriageRecord,
  SecurityTriageUpdate,
  SecurityTopic,
  SecurityTrafficLog,
  SecurityTrafficLogSummary,
  SecurityValidationOutcome,
  SageOverview,
  SagePersona,
  SagePersonaInput,
  SageSettingsPatch,
  Settings,
  SlashCommand,
  SwarmMember,
  SwarmMemberState,
  SwarmMessage,
  SwarmBudget,
  SwarmStatus,
  SwarmWorker,
  SwarmWorkerState,
  WorkspaceView,
} from "./types"

export type {
  SwarmBudget,
  SwarmMember,
  SwarmMemberState,
  SwarmMessage,
  SwarmStatus,
  SwarmWorker,
  SwarmWorkerState,
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message)
  }

  /** The request never reached the gateway, or the gateway could not
   * reach the Atlas server. */
  get unreachable() {
    return this.status === 0 || this.status === 502 || this.status === 503
  }
}

let csrf = ""

/** Signed-out state is reported once per page load to whoever listens. */
let onUnauthorized: (() => void) | undefined
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

export function extractErrorMessage(data: unknown, fallback: string): string {
  if (data && typeof data === "object") {
    const record = data as { message?: unknown; error?: unknown }
    if (typeof record.message === "string" && record.message.trim()) return record.message
    if (typeof record.error === "string" && record.error.trim()) return record.error
  }
  return fallback
}

async function request<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" }
  if (body !== undefined) headers["Content-Type"] = "application/json"
  if (method !== "GET") headers["X-Atlas-CSRF"] = csrf
  let rsp: Response
  try {
    rsp = await fetch(path, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials: "same-origin",
      cache: "no-store",
      signal,
    })
  } catch (err) {
    if ((err as Error)?.name === "AbortError") throw err
    throw new ApiError(0, "The Atlas web server cannot be reached.")
  }
  if (rsp.status === 401) onUnauthorized?.()
  if (!rsp.ok) {
    let message = rsp.statusText
    try {
      message = extractErrorMessage(await rsp.json(), message)
    } catch {
      // Keep the status text.
    }
    throw new ApiError(rsp.status, message)
  }
  if (rsp.status === 204) return undefined as T
  const text = await rsp.text()
  return (text ? JSON.parse(text) : undefined) as T
}

async function requestAudio<T>(path: string, wav: ArrayBuffer, signal?: AbortSignal): Promise<T> {
  const headers: Record<string, string> = {
    Accept: "application/json",
    "Content-Type": "audio/wav",
    "X-Atlas-CSRF": csrf,
  }
  let rsp: Response
  try {
    rsp = await fetch(path, {
      method: "POST",
      headers,
      body: wav,
      credentials: "same-origin",
      cache: "no-store",
      signal,
    })
  } catch (err) {
    if ((err as Error)?.name === "AbortError") throw err
    throw new ApiError(0, "The Atlas web server cannot be reached.")
  }
  if (rsp.status === 401) onUnauthorized?.()
  if (!rsp.ok) {
    let message = rsp.statusText
    try {
      message = extractErrorMessage(await rsp.json(), message)
    } catch {
      // Keep the status text.
    }
    throw new ApiError(rsp.status, message)
  }
  const text = await rsp.text()
  return (text ? JSON.parse(text) : undefined) as T
}

const ws = (id: string, rest = "") => `/api/workspaces/${encodeURIComponent(id)}${rest}`
const sess = (id: string, sid: string, rest = "") => ws(id, `/sessions/${encodeURIComponent(sid)}${rest}`)

/** A subscription sign-in the gateway is running. */
export interface AccountLogin {
  state: "idle" | "waiting" | "done" | "failed"
  url?: string
  user_code?: string
  error?: string
}

const accountLoginPath = (id: string, provider: string) => ws(id, `/providers/${encodeURIComponent(provider)}/login`)

export const api = {
  async bootstrap(): Promise<Bootstrap> {
    const b = await request<Bootstrap>("GET", "/api/bootstrap")
    csrf = b.csrf
    return b
  },
  signOut: () => request<void>("POST", "/api/auth/signout"),

  projects: () => request<Project[]>("GET", "/api/projects"),
  workspaces: () => request<WorkspaceView[]>("GET", "/api/workspaces"),
  openWorkspace: (path: string) => request<WorkspaceView>("POST", "/api/workspaces", { path }),
  workspace: (id: string) => request<WorkspaceView>("GET", ws(id)),
  closeWorkspace: (id: string) => request<void>("DELETE", ws(id)),
  status: (id: string) =>
    request<{ connected: boolean; seq: number; instance: string; sessions: Record<string, { busy: boolean; queued: number }> }>(
      "GET",
      ws(id, "/status"),
    ),

  sessions: (id: string, query?: string) =>
    request<Session[]>("GET", ws(id, query ? `/sessions?q=${encodeURIComponent(query)}` : "/sessions")),
  createSession: (id: string, title = "") => request<Session>("POST", ws(id, "/sessions"), { title }),
  session: (id: string, sid: string) => request<Session>("GET", sess(id, sid)),
  renameSession: (id: string, sid: string, title: string) => request<Session>("PATCH", sess(id, sid), { title }),
  deleteSession: (id: string, sid: string) => request<void>("DELETE", sess(id, sid)),
  messages: (id: string, sid: string, signal?: AbortSignal) =>
    request<Message[]>("GET", sess(id, sid, "/messages"), undefined, signal),
  history: (id: string, sid: string) => request<HistoryFile[] | null>("GET", sess(id, sid, "/history")),
  agents: (id: string, sid: string) => request<AgentHubEntry[] | null>("GET", sess(id, sid, "/agents")),
  queue: (id: string, sid: string) => request<string[] | null>("GET", sess(id, sid, "/queue")),
  clearQueue: (id: string, sid: string) => request<void>("DELETE", sess(id, sid, "/queue")),
  cancel: (id: string, sid: string) => request<void>("POST", sess(id, sid, "/cancel")),
  summarize: (id: string, sid: string) => request<void>("POST", sess(id, sid, "/summarize")),
  workflow: (id: string, sid: string) => request<Record<string, unknown>>("GET", sess(id, sid, "/workflow")),
  compaction: (id: string, body: { enabled?: boolean; percent?: number }) => request<void>("POST", ws(id, "/compaction"), body),
  goal: (id: string, sid: string) => request<{ active: boolean; goal?: string; used?: number; budget?: number }>("GET", sess(id, sid, "/goal")),
  setGoal: (id: string, sid: string, goal: string) => request<void>("POST", sess(id, sid, "/goal"), { goal }),
  swarm: (id: string, sid: string) => request<SwarmStatus>("GET", sess(id, sid, "/swarm")),
  setSwarm: (id: string, sid: string, task: string) => request<void>("POST", sess(id, sid, "/swarm"), { task }),
  userMessages: (id: string, sid: string) => request<Message[] | null>("GET", sess(id, sid, "/user-messages")),
  sessionFiles: (id: string, sid: string) => request<{ path: string }[] | null>("GET", sess(id, sid, "/files")),
  subagents: (id: string, sid: string) => request<Session[] | null>("GET", sess(id, sid, "/subagents")),
  rewindPreview: (id: string, sid: string, upTo: string) =>
    request<{ files_to_write: number; files_to_delete: number }>("POST", sess(id, sid, "/rewind/preview"), { up_to_message_id: upTo }),
  rewind: (id: string, sid: string, upTo: string) =>
    request<{ session: Session; files_written: number; files_deleted: number }>("POST", sess(id, sid, "/rewind"), { up_to_message_id: upTo }),
  shell: (id: string, sid: string, command: string) =>
    request<{ output: string; exit_code: number }>("POST", sess(id, sid, "/shell"), { command }),

  /** Sends a prompt. The run ID makes it idempotent, so a request whose
   * answer was lost is retried with the same ID and the server starts
   * the run once. */
  /** followUp sends a message into the session's running turn, as the
   * terminal does, instead of queueing it. It has no run ID to make a
   * retry safe, so it is sent once. */
  followUp(id: string, sid: string, prompt: string, attachments: Attachment[] = []) {
    return request<{ run_id: string; duplicate: boolean }>("POST", sess(id, sid, "/prompt"), { prompt, follow_up: true, attachments })
  },
  async prompt(id: string, sid: string, prompt: string, runID: string, attachments: Attachment[] = []) {
    const body = { prompt, run_id: runID, attachments }
    let lastError: unknown
    for (let attempt = 0; attempt < 4; attempt++) {
      try {
        return await request<{ run_id: string; duplicate: boolean }>("POST", sess(id, sid, "/prompt"), body)
      } catch (err) {
        lastError = err
        if (!(err instanceof ApiError) || !err.unreachable) throw err
        await new Promise((r) => setTimeout(r, 400 * 2 ** attempt))
      }
    }
    throw lastError
  },

  pending: (id: string) => request<Pending>("GET", ws(id, "/pending")),
  decidePermission: (id: string, permissionID: string, action: "allow" | "allow_session" | "deny") =>
    request<{ resolved: boolean }>("POST", ws(id, `/permissions/${encodeURIComponent(permissionID)}`), { action }),
  answerQuestion: (id: string, batchID: string, responses: QuestionResponse[]) =>
    request<{ resolved: boolean }>("POST", ws(id, `/questions/${encodeURIComponent(batchID)}/answer`), { responses }),
  cancelQuestion: (id: string, batchID: string) =>
    request<{ resolved: boolean }>("POST", ws(id, `/questions/${encodeURIComponent(batchID)}/cancel`)),

  commands: (id: string) => request<SlashCommand[]>("GET", ws(id, "/commands")),
  expandCommand: (id: string, command: string, args?: Record<string, string>) =>
    request<{ prompt: string }>("POST", ws(id, "/commands/expand"), { id: command, args }),

  models: (id: string) => request<Catalog>("GET", ws(id, "/models")),
  selectModel: (
    id: string,
    sel: { type: "large" | "small"; provider: string; model: string; reasoning_effort?: string; think?: boolean; scope: "global" | "workspace" },
  ) => request<Catalog>("POST", ws(id, "/models"), sel),
  settings: (id: string) => request<Settings>("GET", ws(id, "/settings")),
  sage: (id: string, sessionID = "") =>
    request<SageOverview>("GET", ws(id, `/sage${sessionID ? `?session_id=${encodeURIComponent(sessionID)}` : ""}`)),
  updateSage: (id: string, patch: SageSettingsPatch) => request<SageOverview>("POST", ws(id, "/sage"), patch),
  saveSagePersona: (id: string, input: SagePersonaInput) => request<SagePersona>("POST", ws(id, "/sage/personas"), input),
  deleteSagePersona: (id: string, name: string, scope = "") =>
    request<void>("DELETE", ws(id, `/sage/personas/${encodeURIComponent(name)}${scope ? `?scope=${encodeURIComponent(scope)}` : ""}`)),
  security: (id: string) => request<SecurityOverview>("GET", ws(id, "/security")),
  saveSecurityScope: (id: string, scope: SecurityScope) => request<SecurityScope>("PUT", ws(id, "/security/scope"), scope),
  startSecurityRun: (id: string, body: Record<string, unknown>) => request<SecurityRun>("POST", ws(id, "/security/run"), body),
  securityRun: (id: string, rid: string) => request<SecurityRun>("GET", ws(id, `/security/runs/${encodeURIComponent(rid)}`)),
  securityReference: (id: string, query = "") =>
    request<SecurityTopic[]>("GET", ws(id, `/security/reference?q=${encodeURIComponent(query)}&limit=20`)),
  securityTopic: (id: string, topic: string) =>
    request<SecurityTopic>("GET", ws(id, `/security/reference/${encodeURIComponent(topic)}`)),
  securityGraph: (id: string) => request<SecurityGraph>("GET", ws(id, "/security/graph")),
  securityCoverage: (id: string) => request<SecurityCoverage>("GET", ws(id, "/security/coverage")),
  securityTemplates: (id: string) => request<SecurityTemplate[]>("GET", ws(id, "/security/templates")),
  securityPlans: (id: string) => request<SecurityPlan[]>("GET", ws(id, "/security/plans?limit=20")),
  createSecurityPlan: (id: string, body: Record<string, unknown>) =>
    request<SecurityPlan>("POST", ws(id, "/security/plans"), body),
  runSecurityPlan: (id: string, pid: string) =>
    request<SecurityPlan>("POST", ws(id, `/security/plans/${encodeURIComponent(pid)}/run`), {}),
  securityPlan: (id: string, pid: string) =>
    request<SecurityPlan>("GET", ws(id, `/security/plans/${encodeURIComponent(pid)}`)),
  cancelSecurityPlan: (id: string, pid: string) =>
    request<{ plan_id: string; status: string }>("POST", ws(id, `/security/plans/${encodeURIComponent(pid)}/cancel`), {}),
  securityReportUrl: (id: string, rid: string, format: string) =>
    ws(id, `/security/runs/${encodeURIComponent(rid)}/report?format=${encodeURIComponent(format)}`),
  securityIntegrations: (id: string) => request<SecurityIntegrationConfig>("GET", ws(id, "/security/integrations")),
  saveSecurityNotification: (id: string, body: Partial<SecurityNotificationTarget>) =>
    request<SecurityIntegrationConfig>("POST", ws(id, "/security/notifications"), body),
  deleteSecurityNotification: (id: string, nid: string) =>
    request<SecurityIntegrationConfig>("DELETE", ws(id, `/security/notifications/${encodeURIComponent(nid)}`)),
  setSecurityNotificationEnabled: (id: string, nid: string, enabled: boolean) =>
    request<SecurityIntegrationConfig>("POST", ws(id, `/security/notifications/${encodeURIComponent(nid)}/${enabled ? "enable" : "disable"}`), {}),
  testSecurityNotification: (id: string, nid: string) =>
    request<SecurityDeliveryResult>("POST", ws(id, `/security/notifications/${encodeURIComponent(nid)}/test`), {}),
  saveSecurityOOB: (id: string, body: SecurityOOBConfig) =>
    request<SecurityOOBConfig>("PUT", ws(id, "/security/oob"), body),
  securityRunFindings: (id: string, rid: string) =>
    request<SecurityFindingView[]>("GET", ws(id, `/security/runs/${encodeURIComponent(rid)}/findings`)),
  securityProgram: (id: string) => request<SecurityProgramState>("GET", ws(id, "/security/program")),
  saveSecurityProgram: (id: string, program: SecurityProgram, sync = false) =>
    request<SecurityProgramState>("PUT", ws(id, `/security/program${sync ? "?sync=1" : ""}`), program),
  syncSecurityProgram: (id: string) =>
    request<{ program: SecurityProgram; scope: SecurityScope }>("POST", ws(id, "/security/program/sync"), {}),
  securityTriage: (id: string) => request<SecurityTriageRecord[]>("GET", ws(id, "/security/triage")),
  updateSecurityTriage: (id: string, runID: string, findingID: string, update: SecurityTriageUpdate) =>
    request<SecurityTriageRecord>("PUT", ws(id, `/security/runs/${encodeURIComponent(runID)}/findings/${encodeURIComponent(findingID)}/triage`), update),
  validateSecurityFinding: (id: string, runID: string, findingID: string, body: Record<string, unknown>) =>
    request<SecurityValidationOutcome>("POST", ws(id, `/security/runs/${encodeURIComponent(runID)}/findings/${encodeURIComponent(findingID)}/validate`), body),
  retestSecurityRun: (id: string, runID: string, body: Record<string, unknown>) =>
    request<SecurityRetestResult>("POST", ws(id, `/security/runs/${encodeURIComponent(runID)}/retest`), body),
  securityScripts: (id: string) => request<SecurityScriptList>("GET", ws(id, "/security/scripts")),
  saveSecurityScript: (id: string, name: string, content: string) =>
    request<SecurityScriptInfo>("PUT", ws(id, `/security/scripts/${encodeURIComponent(name)}`), { content }),
  deleteSecurityScript: (id: string, name: string) =>
    request<{ removed: string; scripts: SecurityScriptInfo[] }>("DELETE", ws(id, `/security/scripts/${encodeURIComponent(name)}`)),
  securityTrafficLogs: (id: string) => request<SecurityTrafficLogSummary[]>("GET", ws(id, "/security/traffic?limit=20")),
  securityTrafficLog: (id: string, tid: string) =>
    request<SecurityTrafficLog>("GET", ws(id, `/security/traffic/${encodeURIComponent(tid)}`)),
  deleteSecurityTrafficLog: (id: string, tid: string) =>
    request<{ removed: string }>("DELETE", ws(id, `/security/traffic/${encodeURIComponent(tid)}`)),
  debugOverview: (id: string) => request<DebugOverview>("GET", ws(id, "/debug")),
  debugCases: (id: string, query = "") => request<DebugCaseSummary[]>("GET", ws(id, `/debug/cases${query ? `?${query}` : ""}`)),
  createDebugCase: (id: string, body: Record<string, unknown>) => request<DebugCase>("POST", ws(id, "/debug/cases"), body),
  debugCase: (id: string, cid: string) => request<DebugCase>("GET", ws(id, `/debug/cases/${encodeURIComponent(cid)}`)),
  updateDebugCase: (id: string, cid: string, body: Record<string, unknown>) =>
    request<DebugCase>("PUT", ws(id, `/debug/cases/${encodeURIComponent(cid)}`), body),
  deleteDebugCase: (id: string, cid: string) =>
    request<{ removed: string }>("DELETE", ws(id, `/debug/cases/${encodeURIComponent(cid)}`)),
  addDebugNote: (id: string, cid: string, text: string) =>
    request<DebugCase>("POST", ws(id, `/debug/cases/${encodeURIComponent(cid)}/notes`), { text }),
  addDebugEvidence: (id: string, cid: string, body: Record<string, unknown>) =>
    request<{ case: DebugCase; evidence: DebugEvidence }>("POST", ws(id, `/debug/cases/${encodeURIComponent(cid)}/evidence`), body),
  addDebugHypothesis: (id: string, cid: string, body: Record<string, unknown>) =>
    request<{ case: DebugCase; hypothesis: DebugHypothesis }>("POST", ws(id, `/debug/cases/${encodeURIComponent(cid)}/hypotheses`), body),
  decideDebugHypothesis: (id: string, cid: string, hid: string, body: Record<string, unknown>) =>
    request<{ case: DebugCase; hypothesis: DebugHypothesis }>(
      "PUT",
      ws(id, `/debug/cases/${encodeURIComponent(cid)}/hypotheses/${encodeURIComponent(hid)}`),
      body,
    ),
  setDebugRootCause: (id: string, cid: string, body: Record<string, unknown>) =>
    request<{ case: DebugCase; root_cause: DebugRootCause }>("PUT", ws(id, `/debug/cases/${encodeURIComponent(cid)}/root-cause`), body),
  setDebugFix: (id: string, cid: string, body: Record<string, unknown>) =>
    request<{ case: DebugCase; fix: DebugFix }>("PUT", ws(id, `/debug/cases/${encodeURIComponent(cid)}/fix`), body),
  runDebug: (id: string, cid: string, body: Record<string, unknown>) =>
    request<DebugRunOutcome>("POST", ws(id, cid ? `/debug/cases/${encodeURIComponent(cid)}/runs` : "/debug/runs"), body),
  debugRuns: (id: string, caseID = "") =>
    request<DebugRunSummary[]>("GET", ws(id, `/debug/runs?limit=30${caseID ? `&case_id=${encodeURIComponent(caseID)}` : ""}`)),
  debugRun: (id: string, rid: string) => request<DebugRun>("GET", ws(id, `/debug/runs/${encodeURIComponent(rid)}`)),
  debugReportUrl: (id: string, cid: string, format: string) =>
    ws(id, `/debug/cases/${encodeURIComponent(cid)}/report?format=${encodeURIComponent(format)}`),
  debugSimilar: (id: string, cid: string) =>
    request<DebugCaseSummary[]>("GET", ws(id, `/debug/cases/${encodeURIComponent(cid)}/similar`)),
  debugReference: (id: string, query = "") =>
    request<DebugTopic[]>("GET", ws(id, `/debug/reference?limit=30&q=${encodeURIComponent(query)}`)),
  debugTopic: (id: string, topic: string) =>
    request<DebugTopic>("GET", ws(id, `/debug/reference/${encodeURIComponent(topic)}`)),
  debugDap: (id: string) => request<DebugInvestigation[]>("GET", ws(id, "/debug/dap")),
  startAccountLogin: (id: string, provider: string) => request<AccountLogin>("POST", accountLoginPath(id, provider), {}),
  accountLogin: (id: string, provider: string) => request<AccountLogin>("GET", accountLoginPath(id, provider)),
  cancelAccountLogin: (id: string, provider: string) => request<void>("DELETE", accountLoginPath(id, provider)),
  connections: (id: string) => request<ConnectionView[]>("GET", ws(id, "/connections")),
  saveConnection: (id: string, connection: string, body: ConnectionSave) =>
    request<ConnectionView[]>("POST", ws(id, `/connections/${encodeURIComponent(connection)}`), body),
  testConnection: (id: string, connection: string) =>
    request<{ ok: boolean; message: string }>("POST", ws(id, `/connections/${encodeURIComponent(connection)}/test`), {}),
  startConnectionOAuth: (id: string, connection: string, reauth = false) =>
    request<{ auth_url: string }>("POST", ws(id, `/connections/${encodeURIComponent(connection)}/oauth`), { return_url: window.location.origin, reauth }),
  setPermissionMode: (id: string, mode: PermissionMode) =>
    request<{ mode: PermissionMode }>("POST", ws(id, "/permission-mode"), { mode }),

  files: (id: string, path = "") => request<DirectoryListing>("GET", ws(id, `/files?path=${encodeURIComponent(path)}`)),
  file: (id: string, path: string, maxBytes?: number) =>
    request<FileContent>(
      "GET",
      ws(id, `/files/content?path=${encodeURIComponent(path)}${maxBytes ? `&max_bytes=${maxBytes}` : ""}`),
    ),

  jobs: (id: string) => request<Job[] | null>("GET", ws(id, "/jobs")),
  jobOutput: (id: string, jid: string) => request<JobOutput>("GET", ws(id, `/jobs/${encodeURIComponent(jid)}/output`)),
  killJob: (id: string, jid: string) => request<void>("DELETE", ws(id, `/jobs/${encodeURIComponent(jid)}`)),

  speechStatus: (id: string, language: string, signal?: AbortSignal) =>
    request<unknown>("GET", ws(id, `/speech?language=${encodeURIComponent(language)}`), undefined, signal),
  transcribeSpeech: (id: string, language: string, wav: ArrayBuffer, signal?: AbortSignal) =>
    requestAudio<{ text?: string }>(ws(id, `/speech?language=${encodeURIComponent(language)}`), wav, signal),

  remoteStatus: (id: string) => request<RemoteStatus>("GET", ws(id, "/remote")),
  remoteStart: (id: string, opts: RemoteStartOptions) =>
    request<RemoteStatus>("POST", ws(id, "/remote/start"), {
      mode: opts.mode,
      lan: opts.mode === "lan",
      ...(opts.lanAddress ? { lan_address: opts.lanAddress } : {}),
      ...(opts.mode === "wan" && opts.wanProvider ? { wan_provider: opts.wanProvider } : {}),
      ...(opts.mode === "wan" && opts.relayUrl ? { relay_url: opts.relayUrl } : {}),
    }),
  remoteStop: (id: string) => request<RemoteStatus>("POST", ws(id, "/remote/stop"), {}),
  remotePair: (id: string) => request<RemotePairing>("POST", ws(id, "/remote/pair"), {}),
  remoteDecidePending: (id: string, pendingId: string, accept: boolean) =>
    request<RemoteStatus>("POST", ws(id, `/remote/pending/${encodeURIComponent(pendingId)}`), { accept }),
  remoteSetPreviews: (id: string, deviceId: string, enabled: boolean) =>
    request<RemoteStatus>("POST", ws(id, `/remote/devices/${encodeURIComponent(deviceId)}/previews`), { enabled }),
  remoteRevokeDevice: (id: string, deviceId: string) =>
    request<RemoteStatus>("DELETE", ws(id, `/remote/devices/${encodeURIComponent(deviceId)}`)),
  remoteRevokeAll: (id: string) => request<RemoteStatus>("DELETE", ws(id, "/remote/devices")),

  eventsURL: (id: string, after: number, instance: string) =>
    ws(id, `/events?after=${after}&instance=${encodeURIComponent(instance)}`),
}

/** newRunID returns a random UUID for a prompt. */
export function newRunID(): string {
  if (typeof crypto.randomUUID === "function") return crypto.randomUUID()
  // randomUUID needs a secure context; loopback is one, but a dev proxy on
  // another host name may not be.
  const b = globalThis.crypto.getRandomValues(new Uint8Array(16))
  b[6] = (b[6] & 0x0f) | 0x40
  b[8] = (b[8] & 0x3f) | 0x80
  const h = [...b].map((x) => x.toString(16).padStart(2, "0")).join("")
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`
}
