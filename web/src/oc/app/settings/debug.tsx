import { createEffect, createMemo, createResource, createSignal, For, Show } from "solid-js"
import { api } from "../../../api/client"
import type {
  DebugAnalysis,
  DebugCase,
  DebugCaseSummary,
  DebugHypothesis,
  DebugRun,
  DebugRunOutcome,
  DebugRunSummary,
  DebugTopic,
} from "../../../api/types"
import { t as at } from "../../../i18n"
import { showToast } from "../../toast"

function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err)
}

const severities = ["critical", "high", "medium", "low", "info"]
const statuses = ["open", "investigating", "root_cause_found", "fix_proposed", "fixed", "verified", "wontfix", "duplicate"]
const runKinds = ["analyze", "logs", "repro", "command", "verify", "git", "bisect", "scan", "environment", "dap", "symbolize", "minidump"]
const hypothesisStatuses = ["open", "supported", "refuted", "inconclusive"]
const evidenceKinds = ["stacktrace", "log", "command", "source", "git", "bisect", "dap", "scan", "environment", "symbols", "minidump", "test", "artifact", "note"]

function splitComma(value: string): string[] {
  return value
    .split(",")
    .map((part) => part.trim())
    .filter(Boolean)
}

function lines(value: string): string[] {
  return value
    .split("\n")
    .map((part) => part.trim())
    .filter(Boolean)
}

function EvidencePicker(props: { caseData: DebugCase; selected: string[]; onToggle: (id: string, checked: boolean) => void }) {
  const list = () => props.caseData.evidence ?? []
  return (
    <Show when={list().length > 0} fallback={<p class="security-note">{at("debug.noEvidence")}</p>}>
      <div class="debug-picks">
        <For each={list()}>
          {(ev) => (
            <label class="debug-pick">
              <input
                type="checkbox"
                checked={props.selected.includes(ev.id)}
                onChange={(event) => props.onToggle(ev.id, event.currentTarget.checked)}
              />
              <span>
                <code>{ev.id}</code> <span class="debug-meta">[{ev.kind}]</span> {ev.summary}
              </span>
            </label>
          )}
        </For>
      </div>
    </Show>
  )
}

function HypothesisCard(props: {
  workspaceID: string
  caseData: DebugCase
  item: DebugHypothesis
  onChanged: () => Promise<void>
}) {
  const [open, setOpen] = createSignal(false)
  const [status, setStatus] = createSignal(props.item.status)
  const [confidence, setConfidence] = createSignal(String(props.item.confidence ?? 0))
  const [summary, setSummary] = createSignal(props.item.summary ?? "")
  const [evidenceIDs, setEvidenceIDs] = createSignal<string[]>(props.item.evidence_ids ?? [])
  const [saving, setSaving] = createSignal(false)

  createEffect(() => {
    const h = props.item
    setStatus(h.status)
    setConfidence(String(h.confidence ?? 0))
    setSummary(h.summary ?? "")
    setEvidenceIDs(h.evidence_ids ?? [])
  })

  const toggleEvidence = (id: string, checked: boolean) => {
    setEvidenceIDs((current) => (checked ? [...current, id] : current.filter((value) => value !== id)))
  }

  const save = async () => {
    setSaving(true)
    try {
      await api.decideDebugHypothesis(props.workspaceID, props.caseData.id, props.item.id, {
        status: status(),
        confidence: Number(confidence()) || 0,
        summary: summary(),
        evidence_ids: evidenceIDs(),
      })
      showToast(`${props.item.id}: ${status()}`)
      setOpen(false)
      await props.onChanged()
    } catch (err) {
      showToast({ variant: "error", title: errorText(err) })
    } finally {
      setSaving(false)
    }
  }

  return (
    <div class="security-finding">
      <div class="security-finding-head">
        <span class="security-finding-title">
          <code>{props.item.id}</code> {props.item.statement}
        </span>
        <span class="security-severity">
          {props.item.status} · {props.item.confidence}%
        </span>
      </div>
      <Show when={props.item.prediction}>
        <p class="security-finding-desc">Prediction: {props.item.prediction}</p>
      </Show>
      <Show when={props.item.test_plan}>
        <p class="security-finding-desc">Experiment: {props.item.test_plan}</p>
      </Show>
      <Show when={props.item.summary}>
        <p class="security-finding-desc">{props.item.summary}</p>
      </Show>
      <div class="security-finding-meta">
        <Show when={(props.item.evidence_ids ?? []).length > 0}>
          <span>evidence: {(props.item.evidence_ids ?? []).join(", ")}</span>
        </Show>
        <button type="button" class="security-btn" onClick={() => setOpen(!open())}>
          {at("debug.decide")}
        </button>
      </div>
      <Show when={open()}>
        <div class="debug-editor">
          <div class="security-grid">
            <label class="security-field">
              <span>{at("debug.status")}</span>
              <select class="security-input" value={status()} onChange={(event) => setStatus(event.currentTarget.value)}>
                <For each={hypothesisStatuses}>{(value) => <option value={value}>{value}</option>}</For>
              </select>
            </label>
            <label class="security-field">
              <span>{at("debug.confidence")}</span>
              <input
                class="security-input"
                type="number"
                min="0"
                max="100"
                value={confidence()}
                onInput={(event) => setConfidence(event.currentTarget.value)}
              />
            </label>
          </div>
          <label class="security-field">
            <span>{at("debug.verdictSummary")}</span>
            <textarea
              class="security-input security-textarea"
              rows="2"
              value={summary()}
              onInput={(event) => setSummary(event.currentTarget.value)}
            />
          </label>
          <p class="security-note">{at("debug.evidencePick")}</p>
          <EvidencePicker caseData={props.caseData} selected={evidenceIDs()} onToggle={toggleEvidence} />
          <button type="button" class="security-btn security-btn-primary" disabled={saving()} onClick={() => void save()}>
            {saving() ? at("debug.saving") : at("debug.decide")}
          </button>
        </div>
      </Show>
    </div>
  )
}

function RunDetail(props: { run: DebugRun }) {
  const run = () => props.run
  const analysis = () => run().analysis
  const hasAnalysis = () => {
    const a = analysis()
    if (!a) return false
    return Boolean(
      a.exception ||
        a.message ||
        (a.frames ?? []).length > 0 ||
        (a.signals ?? []).length > 0 ||
        (a.suggested_hypotheses ?? []).length > 0 ||
        (a.next_steps ?? []).length > 0 ||
        (a.source_context ?? []).length > 0,
    )
  }
  const renderAnalysis = (a: DebugAnalysis) => (
    <div class="debug-editor">
      <Show when={a.exception || a.message}>
        <p class="security-finding-desc">
          <strong>{a.exception || "error"}</strong> — {a.message}
        </p>
      </Show>
      <Show when={a.category}>
        <p class="security-finding-meta">
          category: <code>{a.category}</code>
          <Show when={a.signature}> · signature: <code>{a.signature}</code></Show>
        </p>
      </Show>
      <Show when={(a.frames ?? []).length > 0}>
        <div class="security-finding-meta">{at("debug.runExcerpt")}</div>
        <pre class="debug-pre">
          {(a.frames ?? [])
            .slice(0, 15)
            .map((f) => `${f.index}. ${f.func}${f.file ? ` at ${f.file}${f.line ? `:${f.line}` : ""}` : ""}${f.project ? " [project]" : ""}`)
            .join("\n")}
        </pre>
      </Show>
      <Show when={(a.signals ?? []).length > 0}>
        <For each={a.signals ?? []}>
          {(sig) => (
            <div class="debug-signal">
              <strong>
                {sig.title} <span class="debug-meta">({sig.strength})</span>
              </strong>
              <Show when={sig.matched}>
                <div class="debug-meta">{sig.matched}</div>
              </Show>
              <Show when={sig.advice}>
                <div>{sig.advice}</div>
              </Show>
            </div>
          )}
        </For>
      </Show>
      <Show when={(a.suggested_hypotheses ?? []).length > 0}>
        <div class="security-finding-meta">Suggested hypotheses (unverified leads)</div>
        <For each={a.suggested_hypotheses ?? []}>
          {(h) => (
            <div class="debug-signal">
              <div>{h.statement}</div>
              <Show when={h.prediction}>
                <div class="debug-meta">Prediction: {h.prediction}</div>
              </Show>
              <Show when={h.test_plan}>
                <div class="debug-meta">Test: {h.test_plan}</div>
              </Show>
            </div>
          )}
        </For>
      </Show>
      <Show when={(a.next_steps ?? []).length > 0}>
        <div class="security-finding-meta">Suggested next steps</div>
        <ul class="debug-list-plain">
          <For each={a.next_steps ?? []}>{(step) => <li>{step}</li>}</For>
        </ul>
      </Show>
      <Show when={(a.source_context ?? []).length > 0}>
        <For each={a.source_context ?? []}>
          {(snippet) => (
            <div>
              <div class="debug-meta">
                {snippet.file}:{snippet.line}
                {snippet.function ? ` (${snippet.function})` : ""}
              </div>
              <pre class="debug-pre">{snippet.excerpt}</pre>
            </div>
          )}
        </For>
      </Show>
    </div>
  )
  return (
    <div class="security-run-detail">
      <div class="security-run-head">
        <div class="security-run-main">
          <strong>
            {run().kind} · {run().status}
          </strong>
          <span class="debug-meta">
            {run().id} · {run().duration_ms}ms
          </span>
        </div>
      </div>
      <Show when={run().summary}>
        <p class="security-finding-desc">{run().summary}</p>
      </Show>
      <Show when={run().error}>
        <p class="security-error">{run().error}</p>
      </Show>
      <Show when={hasAnalysis() && analysis()}>{renderAnalysis(analysis() as DebugAnalysis)}</Show>
      <Show when={run().logs}>
        {(logs) => (
          <div class="debug-editor">
            <p class="security-finding-meta">
              {logs().summary} (lines {logs().lines}, error {logs().counts.error ?? 0}, fatal {logs().counts.fatal ?? 0})
            </p>
            <For each={logs().errors ?? []}>
              {(group) => (
                <div class="debug-signal">
                  <code>x{group.count}</code> {group.template} <span class="debug-meta">line {group.line}</span>
                </div>
              )}
            </For>
            <Show when={(logs().correlations ?? []).length > 0}>
              <pre class="debug-pre">{(logs().correlations ?? []).join("\n")}</pre>
            </Show>
          </div>
        )}
      </Show>
      <Show when={run().git}>
        {(git) => (
          <div class="debug-editor">
            <p class="security-finding-meta">{git().summary}</p>
            <For each={git().commits ?? []}>
              {(commit) => (
                <div class="debug-signal">
                  <code>{commit.short_hash}</code> {commit.subject}{" "}
                  <span class="debug-meta">
                    {commit.author} · {commit.date} · {commit.why}
                  </span>
                </div>
              )}
            </For>
            <For each={git().blames ?? []}>
              {(blame) => (
                <div class="debug-meta">
                  blame {blame.file}:{blame.line} → <code>{blame.commit}</code> {blame.summary}
                </div>
              )}
            </For>
          </div>
        )}
      </Show>
      <Show when={run().bisect}>
        {(bisect) => (
          <div class="debug-editor">
            <p class="security-finding-desc">{bisect().summary}</p>
            <Show when={bisect().culprit}>
              <p class="security-finding-meta">
                Culprit <code>{bisect().culprit}</code> {bisect().culprit_subject}
              </p>
            </Show>
            <For each={bisect().steps ?? []}>
              {(step) => (
                <div class="debug-signal">
                  <code>{step.revision}</code> exit {step.exit_code} → {step.verdict}
                </div>
              )}
            </For>
            <p class="debug-meta">reset done: {String(bisect().reset_done)}</p>
          </div>
        )}
      </Show>
      <Show when={run().scan}>
        {(scan) => (
          <div class="debug-editor">
            <p class="security-finding-meta">{scan().summary}</p>
            <For each={scan().findings ?? []}>
              {(finding) => (
                <div class="debug-signal">
                  <code>
                    {finding.file}:{finding.line}
                  </code>{" "}
                  <span class="debug-meta">[{finding.severity}] {finding.rule}</span> {finding.message}
                </div>
              )}
            </For>
          </div>
        )}
      </Show>
      <Show when={run().env}>
        {(env) => (
          <div class="debug-editor">
            <p class="security-finding-meta">{env().summary}</p>
            <p class="debug-meta">manifests: {(env().manifests ?? []).join(", ") || "none"}</p>
            <For each={env().tools ?? []}>
              {(tool) => (
                <div class="debug-signal">
                  <code>{tool.name}</code> {tool.version || tool.error}
                </div>
              )}
            </For>
          </div>
        )}
      </Show>
      <Show when={run().dap}>
        {(dap) => (
          <div class="debug-editor">
            <p class="security-finding-desc">{dap().summary}</p>
            <p class="debug-meta">
              {dap().investigation_id} · outcome {dap().outcome || "-"} · {dap().conclusion}
            </p>
          </div>
        )}
      </Show>
      <Show when={run().verification}>
        {(ver) => (
          <p class="security-finding-desc">
            <strong>{at("debug.verification")}:</strong> {ver().status} — {ver().summary}
          </p>
        )}
      </Show>
      <Show when={run().symbols}>
        {(symbols) => (
          <div class="debug-editor">
            <p class="security-finding-meta">
              <code>{symbols().file}</code> · {symbols().format}/{symbols().arch} · base {symbols().image_base || "0x0"}
              {symbols().has_dwarf ? " · DWARF" : symbols().has_go_symbols ? " · Go pclntab" : " · symtab/unresolved"}
            </p>
            <For each={symbols().frames ?? []}>
              {(frame) => (
                <div class="debug-signal">
                  <code>{frame.address}</code> <strong>{frame.func || "?"}</strong>
                  <Show when={frame.file}>
                    <span>
                      {" "}
                      at {frame.file}:{frame.line}
                    </span>
                  </Show>
                  <span class="debug-meta">
                    {" "}
                    [{frame.source || "sym"}] {frame.project ? "· project" : ""}{" "}
                    {(frame.inline ?? []).length > 0 ? `· inline: ${(frame.inline ?? []).join(" <- ")}` : ""}
                  </span>
                </div>
              )}
            </For>
            <Show when={(symbols().unresolved ?? []).length > 0}>
              <p class="debug-meta">unresolved: {(symbols().unresolved ?? []).join(", ")}</p>
            </Show>
          </div>
        )}
      </Show>
      <Show when={run().minidump}>
        {(dump) => (
          <div class="debug-editor">
            <p class="security-finding-meta">
              <code>{dump().file}</code> · {dump().arch} {dump().os || ""} · crash thread {dump().crash_thread} · unwind{" "}
              {dump().unwind_strategy || "-"} · symbolized {dump().symbolized}/{dump().total_frames}
            </p>
            <Show when={dump().exception}>
              <p class="security-finding-desc">
                <strong>{dump().exception}</strong> ({dump().exception_code}) — {dump().message}
              </p>
            </Show>
            <Show when={dump().fault_address}>
              <p class="debug-meta">fault address: {dump().fault_address}</p>
            </Show>
            <For each={dump().frames ?? []}>
              {(frame) => (
                <div class="debug-signal">
                  <code>#{frame.index} {frame.address}</code> <strong>{frame.func}</strong>
                  <Show when={frame.file}>
                    <span>
                      {" "}
                      at {frame.file}:{frame.line}
                    </span>
                  </Show>
                  <Show when={frame.module}>
                    <span class="debug-meta">
                      {" "}
                      ({frame.module}+{frame.offset})
                    </span>
                  </Show>
                </div>
              )}
            </For>
            <For each={dump().unresolved_frames ?? []}>
              {(frame) => (
                <div class="debug-meta">
                  #{frame.index} {frame.address} {frame.func} (unresolved)
                </div>
              )}
            </For>
            <Show when={(dump().modules ?? []).length > 0}>
              <p class="debug-meta">
                modules: {(dump().modules ?? []).map((m) => `${m.name}${m.symbol_file ? " ✓" : ""}`).join(", ")}
              </p>
            </Show>
          </div>
        )}
      </Show>
      <Show when={run().output}>
        <pre class="debug-pre">{run().output}</pre>
      </Show>
      <Show when={(run().artifacts ?? []).length > 0}>
        <div class="security-finding-meta">
          {at("debug.runArtifacts")}: {(run().artifacts ?? []).map((art) => art.path).join(", ")}
        </div>
      </Show>
    </div>
  )
}

function ReferencePanel(props: { workspaceID: string }) {
  const [query, setQuery] = createSignal("")
  const [topic, setTopic] = createSignal<DebugTopic | null>(null)
  const [topics] = createResource(query, (q) => api.debugReference(props.workspaceID, q))

  const openTopic = async (id: string) => {
    try {
      setTopic(await api.debugTopic(props.workspaceID, id))
    } catch (err) {
      showToast({ variant: "error", title: errorText(err) })
    }
  }

  return (
    <section class="security-section">
      <h3 class="security-heading">{at("debug.reference")}</h3>
      <p class="security-note">{at("debug.referenceHint")}</p>
      <input
        class="security-input"
        value={query()}
        placeholder={at("debug.referenceSearch")}
        aria-label={at("debug.referenceSearch")}
        onInput={(event) => setQuery(event.currentTarget.value)}
      />
      <div class="security-topics">
        <Show when={(topics() ?? []).length > 0} fallback={<p class="security-note">{at("debug.referenceEmpty")}</p>}>
          <For each={topics() ?? []}>
            {(item) => (
              <button type="button" class="security-topic-row" onClick={() => void openTopic(item.id)}>
                <span class="security-topic-cat">{item.category}</span>
                <span>
                  <strong>{item.title}</strong> <span class="debug-meta">{item.id}</span>
                </span>
              </button>
            )}
          </For>
        </Show>
      </div>
      <Show when={topic()}>
        {(t) => (
          <div class="security-topic-detail">
            <h4>{t().title}</h4>
            <p class="security-finding-desc">{t().summary}</p>
            <Show when={(t().symptoms ?? []).length > 0}>
              <div class="security-topic-label">Symptoms</div>
              <ul class="debug-list-plain">
                <For each={t().symptoms ?? []}>{(item) => <li>{item}</li>}</For>
              </ul>
            </Show>
            <Show when={(t().checks ?? []).length > 0}>
              <div class="security-topic-label">Checks</div>
              <ul class="debug-list-plain">
                <For each={t().checks ?? []}>{(item) => <li>{item}</li>}</For>
              </ul>
            </Show>
            <Show when={(t().experiments ?? []).length > 0}>
              <div class="security-topic-label">Discriminating experiments</div>
              <ul class="debug-list-plain">
                <For each={t().experiments ?? []}>{(item) => <li>{item}</li>}</For>
              </ul>
            </Show>
            <Show when={(t().pitfalls ?? []).length > 0}>
              <div class="security-topic-label">Pitfalls</div>
              <ul class="debug-list-plain">
                <For each={t().pitfalls ?? []}>{(item) => <li>{item}</li>}</For>
              </ul>
            </Show>
          </div>
        )}
      </Show>
    </section>
  )
}

export function DebugPage(props: { workspaceID: string }) {
  const [overview, { refetch: reloadOverview }] = createResource(() => props.workspaceID, api.debugOverview)
  const [cases, { refetch: reloadCases }] = createResource(() => props.workspaceID, (id) => api.debugCases(id))
  const [dapList, { refetch: reloadDap }] = createResource(() => props.workspaceID, api.debugDap)
  const [selectedCaseID, setSelectedCaseID] = createSignal("")
  const [caseResource, { refetch: reloadCase, mutate: setCaseResource }] = createResource(
    () => selectedCaseID(),
    (cid) => (cid ? api.debugCase(props.workspaceID, cid) : Promise.resolve(null)),
  )
  const [runs, { refetch: reloadRuns }] = createResource(selectedCaseID, (cid) => api.debugRuns(props.workspaceID, cid || ""))
  const [selectedRun, setSelectedRun] = createSignal<DebugRunOutcome | null>(null)
  const [loadingRun, setLoadingRun] = createSignal("")
  const [similar, setSimilar] = createSignal<DebugCaseSummary[]>([])

  const [filterQuery, setFilterQuery] = createSignal("")
  const [filterStatus, setFilterStatus] = createSignal("")

  const [newTitle, setNewTitle] = createSignal("")
  const [newSeverity, setNewSeverity] = createSignal("medium")
  const [newLanguage, setNewLanguage] = createSignal("")
  const [newComponent, setNewComponent] = createSignal("")
  const [newSummary, setNewSummary] = createSignal("")
  const [newError, setNewError] = createSignal("")
  const [creating, setCreating] = createSignal(false)

  const [titleDraft, setTitleDraft] = createSignal("")
  const [summaryDraft, setSummaryDraft] = createSignal("")
  const [statusDraft, setStatusDraft] = createSignal("open")
  const [severityDraft, setSeverityDraft] = createSignal("medium")
  const [languageDraft, setLanguageDraft] = createSignal("")
  const [componentDraft, setComponentDraft] = createSignal("")
  const [reproDraft, setReproDraft] = createSignal("")
  const [triggerDraft, setTriggerDraft] = createSignal("")
  const [expectedDraft, setExpectedDraft] = createSignal("")
  const [actualDraft, setActualDraft] = createSignal("")
  const [errorDraft, setErrorDraft] = createSignal("")
  const [savingCase, setSavingCase] = createSignal(false)

  const [rcOpen, setRCOpen] = createSignal(false)
  const [rcSummary, setRCSummary] = createSignal("")
  const [rcMechanism, setRCMechanism] = createSignal("")
  const [rcCategory, setRCCategory] = createSignal("")
  const [rcFile, setRCFile] = createSignal("")
  const [rcLine, setRCLine] = createSignal("")
  const [rcFunction, setRCFunction] = createSignal("")
  const [rcCommit, setRCCommit] = createSignal("")
  const [rcChain, setRCChain] = createSignal("")
  const [rcConfirmed, setRCConfirmed] = createSignal(false)
  const [rcEvidence, setRCEvidence] = createSignal<string[]>([])
  const [savingRC, setSavingRC] = createSignal(false)

  const [hypStatement, setHypStatement] = createSignal("")
  const [hypPrediction, setHypPrediction] = createSignal("")
  const [hypTestPlan, setHypTestPlan] = createSignal("")
  const [addingHyp, setAddingHyp] = createSignal(false)

  const [evKind, setEvKind] = createSignal("note")
  const [evSource, setEvSource] = createSignal("")
  const [evSummary, setEvSummary] = createSignal("")
  const [evExcerpt, setEvExcerpt] = createSignal("")
  const [addingEvidence, setAddingEvidence] = createSignal(false)

  const [noteDraft, setNoteDraft] = createSignal("")
  const [addingNote, setAddingNote] = createSignal(false)

  const [fixOpen, setFixOpen] = createSignal(false)
  const [fixSummary, setFixSummary] = createSignal("")
  const [fixDescription, setFixDescription] = createSignal("")
  const [fixFiles, setFixFiles] = createSignal("")
  const [fixCommit, setFixCommit] = createSignal("")
  const [fixRegression, setFixRegression] = createSignal("")
  const [fixApplied, setFixApplied] = createSignal(false)
  const [savingFix, setSavingFix] = createSignal(false)

  const [runKind, setRunKind] = createSignal("analyze")
  const [runText, setRunText] = createSignal("")
  const [runFile, setRunFile] = createSignal("")
  const [runShell, setRunShell] = createSignal("")
  const [runExpectedExit, setRunExpectedExit] = createSignal("")
  const [runFailureMarker, setRunFailureMarker] = createSignal("")
  const [runGood, setRunGood] = createSignal("")
  const [runBad, setRunBad] = createSignal("")
  const [runInvestigation, setRunInvestigation] = createSignal("")
  const [runCategories, setRunCategories] = createSignal("")
  const [runAddresses, setRunAddresses] = createSignal("")
  const [runBase, setRunBase] = createSignal("")
  const [runPaths, setRunPaths] = createSignal("")
  const [running, setRunning] = createSignal(false)
  const [runOutcome, setRunOutcome] = createSignal<DebugRunOutcome | null>(null)

  const currentCase = () => caseResource() ?? null

  createEffect(() => {
    const list = cases()
    if (!list || list.length === 0) return
    const current = selectedCaseID()
    if (!current || !list.some((item) => item.id === current)) {
      setSelectedCaseID(list[0].id)
    }
  })

  createEffect(() => {
    const c = currentCase()
    if (!c) return
    setTitleDraft(c.title ?? "")
    setSummaryDraft(c.summary ?? "")
    setStatusDraft(c.status ?? "open")
    setSeverityDraft(c.severity ?? "medium")
    setLanguageDraft(c.language ?? "")
    setComponentDraft(c.component ?? "")
    setReproDraft(c.repro_command ?? "")
    setTriggerDraft(c.trigger ?? "")
    setExpectedDraft(c.expected ?? "")
    setActualDraft(c.actual ?? "")
    setErrorDraft(c.error ?? "")
    const rc = c.root_cause
    setRCSummary(rc?.summary ?? "")
    setRCMechanism(rc?.mechanism ?? "")
    setRCCategory(rc?.category ?? "")
    setRCFile(rc?.file ?? "")
    setRCLine(rc?.line ? String(rc.line) : "")
    setRCFunction(rc?.function ?? "")
    setRCCommit(rc?.commit ?? "")
    setRCChain((rc?.causal_chain ?? []).join("\n"))
    setRCConfirmed(rc?.confirmed ?? false)
    setRCEvidence(rc?.evidence_ids ?? [])
    const fx = c.fix
    setFixSummary(fx?.summary ?? "")
    setFixDescription(fx?.description ?? "")
    setFixFiles((fx?.files ?? []).join(", "))
    setFixCommit(fx?.commit ?? "")
    setFixRegression(fx?.regression_test ?? "")
    setFixApplied(fx?.applied ?? false)
    setSimilar([])
    setRunOutcome(null)
  })

  const filteredCases = createMemo(() => {
    const list = cases() ?? []
    const q = filterQuery().trim().toLowerCase()
    const status = filterStatus()
    return list.filter((c) => {
      if (status && c.status !== status) return false
      if (!q) return true
      return [c.title, c.id, c.signature, c.component ?? "", c.category ?? ""].some((value) => value.toLowerCase().includes(q))
    })
  })

  const refreshAll = async (caseID = selectedCaseID()) => {
    await Promise.all([reloadCases(), reloadOverview(), reloadRuns(), reloadDap()])
    if (caseID) {
      if (caseID !== selectedCaseID()) setSelectedCaseID(caseID)
      else await reloadCase()
    }
  }

  const applyUpdatedCase = (updated: DebugCase) => {
    setCaseResource(updated)
    void Promise.all([reloadCases(), reloadOverview()])
  }

  const createCase = async () => {
    if (!newTitle().trim()) return
    setCreating(true)
    try {
      const created = await api.createDebugCase(props.workspaceID, {
        title: newTitle().trim(),
        severity: newSeverity(),
        language: newLanguage().trim() || undefined,
        component: newComponent().trim() || undefined,
        summary: newSummary().trim() || undefined,
        error: newError().trim() || undefined,
      })
      setNewTitle("")
      setNewSummary("")
      setNewError("")
      setNewComponent("")
      setNewLanguage("")
      showToast(`${created.signature} · ${created.id}`)
      setSelectedCaseID(created.id)
      setCaseResource(created)
      await Promise.all([reloadCases(), reloadOverview(), reloadRuns()])
    } catch (err) {
      showToast({ variant: "error", title: errorText(err) })
    } finally {
      setCreating(false)
    }
  }

  const saveCase = async () => {
    const c = currentCase()
    if (!c) return
    setSavingCase(true)
    try {
      const updated = await api.updateDebugCase(props.workspaceID, c.id, {
        title: titleDraft().trim(),
        summary: summaryDraft(),
        status: statusDraft(),
        severity: severityDraft(),
        language: languageDraft().trim(),
        component: componentDraft().trim(),
        repro_command: reproDraft(),
        trigger: triggerDraft(),
        expected: expectedDraft(),
        actual: actualDraft(),
        error: errorDraft(),
      })
      applyUpdatedCase(updated)
      showToast(at("debug.saveCase"))
    } catch (err) {
      showToast({ variant: "error", title: errorText(err) })
    } finally {
      setSavingCase(false)
    }
  }

  const deleteCase = async () => {
    const c = currentCase()
    if (!c) return
    if (!window.confirm(at("debug.deleteConfirm"))) return
    try {
      await api.deleteDebugCase(props.workspaceID, c.id)
      setCaseResource(null as unknown as DebugCase)
      setSelectedCaseID("")
      setRunOutcome(null)
      await Promise.all([reloadCases(), reloadOverview(), reloadRuns()])
    } catch (err) {
      showToast({ variant: "error", title: errorText(err) })
    }
  }

  const toggleRCEvidence = (id: string, checked: boolean) => {
    setRCEvidence((current) => (checked ? [...current, id] : current.filter((value) => value !== id)))
  }

  const saveRootCause = async () => {
    const c = currentCase()
    if (!c) return
    if (!rcSummary().trim()) {
      showToast({ variant: "error", title: at("debug.rootCauseSummary") })
      return
    }
    setSavingRC(true)
    try {
      const result = await api.setDebugRootCause(props.workspaceID, c.id, {
        summary: rcSummary().trim(),
        mechanism: rcMechanism(),
        category: rcCategory().trim(),
        file: rcFile().trim(),
        line: Number(rcLine()) || 0,
        function: rcFunction().trim(),
        commit: rcCommit().trim(),
        causal_chain: lines(rcChain()),
        confirmed: rcConfirmed(),
        evidence_ids: rcEvidence(),
      })
      applyUpdatedCase(result.case)
      setRCOpen(false)
      showToast(at("debug.saveRootCause"))
    } catch (err) {
      showToast({ variant: "error", title: errorText(err) })
    } finally {
      setSavingRC(false)
    }
  }

  const addHypothesis = async () => {
    const c = currentCase()
    if (!c || !hypStatement().trim()) return
    setAddingHyp(true)
    try {
      const result = await api.addDebugHypothesis(props.workspaceID, c.id, {
        statement: hypStatement().trim(),
        prediction: hypPrediction(),
        test_plan: hypTestPlan(),
      })
      applyUpdatedCase(result.case)
      setHypStatement("")
      setHypPrediction("")
      setHypTestPlan("")
      showToast(`${result.hypothesis.id} added`)
    } catch (err) {
      showToast({ variant: "error", title: errorText(err) })
    } finally {
      setAddingHyp(false)
    }
  }

  const addEvidence = async () => {
    const c = currentCase()
    if (!c || (!evSummary().trim() && !evExcerpt().trim())) return
    setAddingEvidence(true)
    try {
      const result = await api.addDebugEvidence(props.workspaceID, c.id, {
        kind: evKind(),
        source: evSource(),
        summary: evSummary(),
        excerpt: evExcerpt(),
      })
      applyUpdatedCase(result.case)
      setEvSummary("")
      setEvExcerpt("")
      setEvSource("")
      showToast(result.evidence.id)
    } catch (err) {
      showToast({ variant: "error", title: errorText(err) })
    } finally {
      setAddingEvidence(false)
    }
  }

  const addNote = async () => {
    const c = currentCase()
    if (!c || !noteDraft().trim()) return
    setAddingNote(true)
    try {
      const updated = await api.addDebugNote(props.workspaceID, c.id, noteDraft().trim())
      applyUpdatedCase(updated)
      setNoteDraft("")
    } catch (err) {
      showToast({ variant: "error", title: errorText(err) })
    } finally {
      setAddingNote(false)
    }
  }

  const saveFix = async () => {
    const c = currentCase()
    if (!c || !fixSummary().trim()) return
    setSavingFix(true)
    try {
      const result = await api.setDebugFix(props.workspaceID, c.id, {
        summary: fixSummary().trim(),
        description: fixDescription(),
        files: splitComma(fixFiles()),
        commit: fixCommit().trim(),
        regression_test: fixRegression().trim(),
        applied: fixApplied(),
      })
      applyUpdatedCase(result.case)
      setFixOpen(false)
      showToast(at("debug.saveFix"))
    } catch (err) {
      showToast({ variant: "error", title: errorText(err) })
    } finally {
      setSavingFix(false)
    }
  }

  const runDiagnostic = async () => {
    const c = currentCase()
    const kind = runKind()
    const body: Record<string, unknown> = { kind }
    if (kind === "analyze" || kind === "logs") {
      if (runText().trim()) body.text = runText()
      else if (runFile().trim()) body.file = runFile().trim()
    } else if (kind === "repro" || kind === "command" || kind === "verify") {
      if (!runShell().trim()) {
        showToast({ variant: "error", title: at("debug.runShell") })
        return
      }
      body.shell = runShell()
      if (runExpectedExit().trim()) {
        const value = Number(runExpectedExit())
        if (!Number.isFinite(value)) {
          showToast({ variant: "error", title: at("debug.runExpectedExit") })
          return
        }
        body.expected_exit = value
      }
      if (runFailureMarker().trim()) body.failure_marker = runFailureMarker().trim()
    } else if (kind === "bisect") {
      if (!runGood().trim() || !runBad().trim() || !runShell().trim()) {
        showToast({ variant: "error", title: "bisect needs good, bad and a predicate command" })
        return
      }
      body.good = runGood().trim()
      body.bad = runBad().trim()
      body.shell = runShell()
    } else if (kind === "scan") {
      if (runCategories().trim()) body.categories = splitComma(runCategories())
    } else if (kind === "dap") {
      if (!runInvestigation()) {
        showToast({ variant: "error", title: at("debug.runInvestigation") })
        return
      }
      body.investigation_id = runInvestigation()
      if (runPaths().trim()) body.paths = splitComma(runPaths())
    } else if (kind === "symbolize") {
      if (!runFile().trim()) {
        showToast({ variant: "error", title: at("debug.runSymbolizeFile") })
        return
      }
      body.file = runFile().trim()
      if (runAddresses().trim()) {
        body.addresses = runAddresses()
          .split(/[\s,]+/)
          .map((part) => part.trim())
          .filter(Boolean)
      }
      if (runText().trim()) body.text = runText()
      if (runBase().trim()) {
        const base = Number(runBase().trim())
        if (!Number.isFinite(base) || base < 0) {
          showToast({ variant: "error", title: at("debug.runBase") })
          return
        }
        body.base = base
      }
      if (runPaths().trim()) body.paths = splitComma(runPaths())
    } else if (kind === "minidump") {
      if (!runFile().trim()) {
        showToast({ variant: "error", title: at("debug.runMinidumpFile") })
        return
      }
      body.file = runFile().trim()
      if (runPaths().trim()) body.paths = splitComma(runPaths())
    }
    setRunning(true)
    try {
      const outcome = await api.runDebug(props.workspaceID, c?.id ?? "", body)
      setRunOutcome(outcome)
      if (outcome.case) {
        if (outcome.case.id !== selectedCaseID()) setSelectedCaseID(outcome.case.id)
        setCaseResource(outcome.case)
      }
      await Promise.all([reloadCases(), reloadOverview(), reloadRuns(), reloadDap()])
      if (outcome.case && outcome.case.id === selectedCaseID()) await reloadCase()
      showToast(outcome.run.summary || outcome.run.status)
    } catch (err) {
      showToast({ variant: "error", title: errorText(err) })
    } finally {
      setRunning(false)
    }
  }

  const importDap = async (id: string) => {
    setRunKind("dap")
    setRunInvestigation(id)
    const c = currentCase()
    setRunning(true)
    try {
      const outcome = await api.runDebug(props.workspaceID, c?.id ?? "", { kind: "dap", investigation_id: id })
      setRunOutcome(outcome)
      if (outcome.case) {
        if (outcome.case.id !== selectedCaseID()) setSelectedCaseID(outcome.case.id)
        setCaseResource(outcome.case)
      }
      await Promise.all([reloadCases(), reloadOverview(), reloadRuns()])
      if (outcome.case && outcome.case.id === selectedCaseID()) await reloadCase()
      showToast(outcome.run.summary || outcome.run.status)
    } catch (err) {
      showToast({ variant: "error", title: errorText(err) })
    } finally {
      setRunning(false)
    }
  }

  const openRun = async (id: string) => {
    setLoadingRun(id)
    try {
      const run = await api.debugRun(props.workspaceID, id)
      setRunOutcome({ run, case: currentCase() ?? undefined })
    } catch (err) {
      showToast({ variant: "error", title: errorText(err) })
    } finally {
      setLoadingRun("")
    }
  }

  const loadSimilar = async () => {
    const c = currentCase()
    if (!c) return
    try {
      setSimilar(await api.debugSimilar(props.workspaceID, c.id))
    } catch (err) {
      showToast({ variant: "error", title: errorText(err) })
    }
  }

  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <div class="flex flex-col gap-1">
            <h2 class="settings-tab-title">{at("settingsNav.debug")}</h2>
            <span class="text-11-regular text-v2-text-text-muted">{at("debug.intro")}</span>
          </div>
        </div>
      </div>
      <div class="settings-tab-body security-page debug-page">
        <div class="debug-layout">
          <aside class="debug-sidebar">
            <section class="security-section">
              <div class="debug-section-head">
                <h3 class="security-heading">{at("debug.cases")}</h3>
                <button
                  type="button"
                  class="security-btn"
                  onClick={() => void Promise.all([reloadCases(), reloadOverview()])}
                >
                  {at("debug.refresh")}
                </button>
              </div>
              <p class="security-note">{at("debug.casesHint")}</p>
              <div class="security-grid">
                <input
                  class="security-input"
                  value={filterQuery()}
                  placeholder={at("debug.filter")}
                  aria-label={at("debug.filter")}
                  onInput={(event) => setFilterQuery(event.currentTarget.value)}
                />
                <select
                  class="security-input"
                  value={filterStatus()}
                  aria-label={at("debug.status")}
                  onChange={(event) => setFilterStatus(event.currentTarget.value)}
                >
                  <option value="">{at("debug.status")}: all</option>
                  <For each={statuses}>{(value) => <option value={value}>{value}</option>}</For>
                </select>
              </div>
              <div class="debug-case-list">
                <Show
                  when={filteredCases().length > 0}
                  fallback={<p class="security-note">{at("debug.noCases")}</p>}
                >
                  <For each={filteredCases()}>
                    {(item) => (
                      <button
                        type="button"
                        class={`debug-case-row ${selectedCaseID() === item.id ? "debug-case-row-active" : ""}`}
                        onClick={() => {
                          setSelectedCaseID(item.id)
                          setRunOutcome(null)
                        }}
                      >
                        <div class="debug-case-row-title">{item.title}</div>
                        <div class="debug-meta">
                          <span class={`debug-pill debug-sev-${item.severity}`}>{item.severity}</span>{" "}
                          <span class="debug-pill">{item.status}</span>{" "}
                          <code>{item.signature}</code>
                        </div>
                        <div class="debug-meta">
                          {at("debug.evidence")} {item.evidence} · {at("debug.hypotheses")} {item.hypotheses} (open{" "}
                          {item.open_hypotheses}) · {at("debug.runs")} {item.runs}
                        </div>
                      </button>
                    )}
                  </For>
                </Show>
              </div>
              <Show when={(overview()?.overview.total ?? 0) > 0}>
                <p class="debug-meta">
                  {overview()?.overview.total} cases · {at("debug.reference")}: {overview()?.overview.reference_count}
                </p>
              </Show>
            </section>

            <section class="security-section">
              <h3 class="security-heading">{at("debug.newCase")}</h3>
              <input
                class="security-input"
                value={newTitle()}
                placeholder={at("debug.titlePlaceholder")}
                aria-label={at("debug.title")}
                onInput={(event) => setNewTitle(event.currentTarget.value)}
              />
              <div class="security-grid">
                <select
                  class="security-input"
                  value={newSeverity()}
                  aria-label={at("debug.severity")}
                  onChange={(event) => setNewSeverity(event.currentTarget.value)}
                >
                  <For each={severities}>{(value) => <option value={value}>{value}</option>}</For>
                </select>
                <input
                  class="security-input"
                  value={newComponent()}
                  placeholder={at("debug.componentPlaceholder")}
                  aria-label={at("debug.component")}
                  onInput={(event) => setNewComponent(event.currentTarget.value)}
                />
              </div>
              <div class="security-grid">
                <input
                  class="security-input"
                  value={newLanguage()}
                  placeholder={at("debug.language")}
                  aria-label={at("debug.language")}
                  onInput={(event) => setNewLanguage(event.currentTarget.value)}
                />
                <input
                  class="security-input"
                  value={newSummary()}
                  placeholder={at("debug.summary")}
                  aria-label={at("debug.summary")}
                  onInput={(event) => setNewSummary(event.currentTarget.value)}
                />
              </div>
              <textarea
                class="security-input security-textarea"
                rows="3"
                value={newError()}
                placeholder={at("debug.errorPlaceholder")}
                aria-label={at("debug.error")}
                onInput={(event) => setNewError(event.currentTarget.value)}
              />
              <button
                type="button"
                class="security-btn security-btn-primary"
                disabled={creating() || !newTitle().trim()}
                onClick={() => void createCase()}
              >
                {creating() ? at("debug.creating") : at("debug.create")}
              </button>
            </section>

            <ReferencePanel workspaceID={props.workspaceID} />
          </aside>

          <main class="debug-detail">
            <Show
              when={currentCase()}
              fallback={<p class="security-note">{at("debug.noCases")}</p>}
            >
              {(c) => (
                <>
                  <section class="security-section">
                    <div class="debug-section-head">
                      <div>
                        <h3 class="security-heading">{c().title}</h3>
                        <div class="debug-meta">
                          <code>{c().id}</code> · {at("debug.signature")} <code>{c().signature}</code> ·{" "}
                          {at("debug.updatedAt")} {c().updated_at}
                        </div>
                      </div>
                      <div class="security-report-row">
                        <a class="security-report-link" href={api.debugReportUrl(props.workspaceID, c().id, "md")} target="_blank" rel="noreferrer">
                          {at("debug.reportMd")}
                        </a>
                        <a class="security-report-link" href={api.debugReportUrl(props.workspaceID, c().id, "html")} target="_blank" rel="noreferrer">
                          {at("debug.reportHtml")}
                        </a>
                        <a class="security-report-link" href={api.debugReportUrl(props.workspaceID, c().id, "json")} target="_blank" rel="noreferrer">
                          {at("debug.reportJson")}
                        </a>
                        <button type="button" class="security-btn" onClick={() => void loadSimilar()}>
                          {at("debug.similar")}
                        </button>
                        <button type="button" class="security-btn" onClick={() => void deleteCase()}>
                          {at("debug.deleteCase")}
                        </button>
                      </div>
                    </div>
                    <Show when={similar().length > 0}>
                      <p class="security-note">
                        {similar()
                          .map((item) => `${item.id} (${item.status})`)
                          .join(" · ")}
                      </p>
                    </Show>
                    <div class="security-grid">
                      <label class="security-field">
                        <span>{at("debug.title")}</span>
                        <input class="security-input" value={titleDraft()} onInput={(event) => setTitleDraft(event.currentTarget.value)} />
                      </label>
                      <label class="security-field">
                        <span>{at("debug.component")}</span>
                        <input class="security-input" value={componentDraft()} onInput={(event) => setComponentDraft(event.currentTarget.value)} />
                      </label>
                      <label class="security-field">
                        <span>{at("debug.status")}</span>
                        <select class="security-input" value={statusDraft()} onChange={(event) => setStatusDraft(event.currentTarget.value)}>
                          <For each={statuses}>{(value) => <option value={value}>{value}</option>}</For>
                        </select>
                      </label>
                      <label class="security-field">
                        <span>{at("debug.severity")}</span>
                        <select class="security-input" value={severityDraft()} onChange={(event) => setSeverityDraft(event.currentTarget.value)}>
                          <For each={severities}>{(value) => <option value={value}>{value}</option>}</For>
                        </select>
                      </label>
                      <label class="security-field">
                        <span>{at("debug.language")}</span>
                        <input class="security-input" value={languageDraft()} onInput={(event) => setLanguageDraft(event.currentTarget.value)} />
                      </label>
                      <label class="security-field">
                        <span>{at("debug.reproCommand")}</span>
                        <input class="security-input" value={reproDraft()} onInput={(event) => setReproDraft(event.currentTarget.value)} />
                      </label>
                    </div>
                    <label class="security-field">
                      <span>{at("debug.summary")}</span>
                      <textarea class="security-input security-textarea" rows="2" value={summaryDraft()} onInput={(event) => setSummaryDraft(event.currentTarget.value)} />
                    </label>
                    <div class="security-grid">
                      <label class="security-field">
                        <span>{at("debug.expected")}</span>
                        <textarea class="security-input security-textarea" rows="2" value={expectedDraft()} onInput={(event) => setExpectedDraft(event.currentTarget.value)} />
                      </label>
                      <label class="security-field">
                        <span>{at("debug.actual")}</span>
                        <textarea class="security-input security-textarea" rows="2" value={actualDraft()} onInput={(event) => setActualDraft(event.currentTarget.value)} />
                      </label>
                    </div>
                    <label class="security-field">
                      <span>{at("debug.trigger")}</span>
                      <input class="security-input" value={triggerDraft()} onInput={(event) => setTriggerDraft(event.currentTarget.value)} />
                    </label>
                    <label class="security-field">
                      <span>{at("debug.error")}</span>
                      <textarea class="security-input security-textarea" rows="5" value={errorDraft()} onInput={(event) => setErrorDraft(event.currentTarget.value)} />
                    </label>
                    <button type="button" class="security-btn security-btn-primary" disabled={savingCase()} onClick={() => void saveCase()}>
                      {savingCase() ? at("debug.saving") : at("debug.saveCase")}
                    </button>
                    <Show when={c().verification}>
                      {(ver) => (
                        <p class="security-note">
                          <strong>{at("debug.verification")}:</strong> {ver().status} — {ver().summary}
                          {ver().verified_at ? ` (${ver().verified_at})` : ""}
                        </p>
                      )}
                    </Show>
                  </section>

                  <section class="security-section">
                    <div class="debug-section-head">
                      <h3 class="security-heading">{at("debug.rootCause")}</h3>
                      <button type="button" class="security-btn" onClick={() => setRCOpen(!rcOpen())}>
                        {at("debug.saveRootCause")}
                      </button>
                    </div>
                    <p class="security-note">{at("debug.rootCauseHint")}</p>
                    <Show when={c().root_cause}>
                      {(rc) => (
                        <div class="security-finding">
                          <div class="security-finding-head">
                            <span class="security-finding-title">{rc().summary}</span>
                            <span class="security-severity">{rc().confirmed ? "confirmed" : "unconfirmed"}</span>
                          </div>
                          <Show when={rc().mechanism}>
                            <p class="security-finding-desc">{rc().mechanism}</p>
                          </Show>
                          <div class="security-finding-meta">
                            <Show when={rc().category}>category: {rc().category} · </Show>
                            <Show when={rc().file}>
                              {rc().file}
                              {rc().line ? `:${rc().line}` : ""} ·{" "}
                            </Show>
                            <Show when={rc().commit}>commit: <code>{rc().commit}</code> · </Show>
                            evidence: {(rc().evidence_ids ?? []).join(", ") || "none"}
                          </div>
                          <Show when={(rc().causal_chain ?? []).length > 0}>
                            <pre class="debug-pre">{(rc().causal_chain ?? []).join("\n")}</pre>
                          </Show>
                        </div>
                      )}
                    </Show>
                    <Show when={rcOpen()}>
                      <div class="debug-editor">
                        <label class="security-field">
                          <span>{at("debug.rootCauseSummary")}</span>
                          <input class="security-input" value={rcSummary()} onInput={(event) => setRCSummary(event.currentTarget.value)} />
                        </label>
                        <label class="security-field">
                          <span>{at("debug.mechanism")}</span>
                          <textarea class="security-input security-textarea" rows="3" value={rcMechanism()} onInput={(event) => setRCMechanism(event.currentTarget.value)} />
                        </label>
                        <div class="security-grid">
                          <label class="security-field">
                            <span>{at("debug.category")}</span>
                            <input class="security-input" value={rcCategory()} onInput={(event) => setRCCategory(event.currentTarget.value)} />
                          </label>
                          <label class="security-field">
                            <span>{at("debug.file")}</span>
                            <input class="security-input" value={rcFile()} onInput={(event) => setRCFile(event.currentTarget.value)} />
                          </label>
                          <label class="security-field">
                            <span>{at("debug.line")}</span>
                            <input class="security-input" type="number" min="0" value={rcLine()} onInput={(event) => setRCLine(event.currentTarget.value)} />
                          </label>
                          <label class="security-field">
                            <span>{at("debug.function")}</span>
                            <input class="security-input" value={rcFunction()} onInput={(event) => setRCFunction(event.currentTarget.value)} />
                          </label>
                          <label class="security-field">
                            <span>{at("debug.commit")}</span>
                            <input class="security-input" value={rcCommit()} onInput={(event) => setRCCommit(event.currentTarget.value)} />
                          </label>
                        </div>
                        <label class="security-field">
                          <span>{at("debug.causalChain")}</span>
                          <textarea class="security-input security-textarea" rows="3" value={rcChain()} onInput={(event) => setRCChain(event.currentTarget.value)} />
                        </label>
                        <label class="security-check">
                          <input type="checkbox" checked={rcConfirmed()} onChange={(event) => setRCConfirmed(event.currentTarget.checked)} />
                          <span>
                            <strong>{at("debug.confirmed")}</strong>
                          </span>
                        </label>
                        <p class="security-note">{at("debug.evidencePick")}</p>
                        <EvidencePicker caseData={c()} selected={rcEvidence()} onToggle={toggleRCEvidence} />
                        <button type="button" class="security-btn security-btn-primary" disabled={savingRC()} onClick={() => void saveRootCause()}>
                          {savingRC() ? at("debug.saving") : at("debug.saveRootCause")}
                        </button>
                      </div>
                    </Show>
                  </section>

                  <section class="security-section">
                    <h3 class="security-heading">{at("debug.hypotheses")}</h3>
                    <p class="security-note">{at("debug.hypothesesHint")}</p>
                    <Show when={(c().hypotheses ?? []).length > 0} fallback={<p class="security-note">{at("debug.noHypotheses")}</p>}>
                      <For each={c().hypotheses ?? []}>
                        {(hyp) => (
                          <HypothesisCard workspaceID={props.workspaceID} caseData={c()} item={hyp} onChanged={() => refreshAll(c().id)} />
                        )}
                      </For>
                    </Show>
                    <div class="debug-editor">
                      <label class="security-field">
                        <span>{at("debug.hypothesisStatement")}</span>
                        <input class="security-input" value={hypStatement()} onInput={(event) => setHypStatement(event.currentTarget.value)} />
                      </label>
                      <div class="security-grid">
                        <label class="security-field">
                          <span>{at("debug.hypothesisPrediction")}</span>
                          <input class="security-input" value={hypPrediction()} onInput={(event) => setHypPrediction(event.currentTarget.value)} />
                        </label>
                        <label class="security-field">
                          <span>{at("debug.hypothesisTestPlan")}</span>
                          <input class="security-input" value={hypTestPlan()} onInput={(event) => setHypTestPlan(event.currentTarget.value)} />
                        </label>
                      </div>
                      <button
                        type="button"
                        class="security-btn"
                        disabled={addingHyp() || !hypStatement().trim()}
                        onClick={() => void addHypothesis()}
                      >
                        {addingHyp() ? at("debug.saving") : at("debug.addHypothesis")}
                      </button>
                    </div>
                  </section>

                  <section class="security-section">
                    <h3 class="security-heading">{at("debug.evidence")}</h3>
                    <p class="security-note">{at("debug.evidenceHint")}</p>
                    <Show when={(c().evidence ?? []).length > 0} fallback={<p class="security-note">{at("debug.noEvidence")}</p>}>
                      <For each={c().evidence ?? []}>
                        {(ev) => (
                          <details class="debug-evidence">
                            <summary>
                              <code>{ev.id}</code> [{ev.kind}] {ev.summary}{" "}
                              <span class="debug-meta">sha256 {ev.sha256.slice(0, 12)}…</span>
                            </summary>
                            <div class="debug-meta">
                              {ev.source ? `source: ${ev.source} · ` : ""}
                              {ev.run_id ? `run: ${ev.run_id} · ` : ""}
                              {ev.artifact ? `artifact: ${ev.artifact}` : ""}
                            </div>
                            <Show when={ev.excerpt}>
                              <pre class="debug-pre">{ev.excerpt}</pre>
                            </Show>
                          </details>
                        )}
                      </For>
                    </Show>
                    <div class="debug-editor">
                      <div class="security-grid">
                        <label class="security-field">
                          <span>{at("debug.evidenceKind")}</span>
                          <select class="security-input" value={evKind()} onChange={(event) => setEvKind(event.currentTarget.value)}>
                            <For each={evidenceKinds}>{(value) => <option value={value}>{value}</option>}</For>
                          </select>
                        </label>
                        <label class="security-field">
                          <span>{at("debug.evidenceSource")}</span>
                          <input class="security-input" value={evSource()} onInput={(event) => setEvSource(event.currentTarget.value)} />
                        </label>
                      </div>
                      <label class="security-field">
                        <span>{at("debug.evidenceSummary")}</span>
                        <input class="security-input" value={evSummary()} onInput={(event) => setEvSummary(event.currentTarget.value)} />
                      </label>
                      <label class="security-field">
                        <span>{at("debug.evidenceExcerpt")}</span>
                        <textarea class="security-input security-textarea" rows="3" value={evExcerpt()} onInput={(event) => setEvExcerpt(event.currentTarget.value)} />
                      </label>
                      <button
                        type="button"
                        class="security-btn"
                        disabled={addingEvidence() || (!evSummary().trim() && !evExcerpt().trim())}
                        onClick={() => void addEvidence()}
                      >
                        {addingEvidence() ? at("debug.saving") : at("debug.addEvidence")}
                      </button>
                    </div>
                  </section>

                  <section class="security-section">
                    <h3 class="security-heading">{at("debug.runs")}</h3>
                    <p class="security-note">{at("debug.runsHint")}</p>
                    <div class="debug-editor">
                      <div class="security-grid">
                        <label class="security-field">
                          <span>{at("debug.runKind")}</span>
                          <select class="security-input" value={runKind()} onChange={(event) => setRunKind(event.currentTarget.value)}>
                            <For each={runKinds}>{(value) => <option value={value}>{value}</option>}</For>
                          </select>
                        </label>
                        <Show when={runKind() === "analyze" || runKind() === "logs" || runKind() === "symbolize" || runKind() === "minidump"}>
                          <label class="security-field">
                            <span>{at("debug.runFile")}</span>
                            <input class="security-input" value={runFile()} onInput={(event) => setRunFile(event.currentTarget.value)} />
                          </label>
                        </Show>
                        <Show when={runKind() === "symbolize"}>
                          <label class="security-field">
                            <span>{at("debug.runAddresses")}</span>
                            <input class="security-input" value={runAddresses()} onInput={(event) => setRunAddresses(event.currentTarget.value)} />
                          </label>
                          <label class="security-field">
                            <span>{at("debug.runBase")}</span>
                            <input class="security-input" value={runBase()} onInput={(event) => setRunBase(event.currentTarget.value)} />
                          </label>
                        </Show>
                        <Show when={runKind() === "symbolize" || runKind() === "minidump" || runKind() === "dap"}>
                          <label class="security-field">
                            <span>{at("debug.runPaths")}</span>
                            <input class="security-input" value={runPaths()} onInput={(event) => setRunPaths(event.currentTarget.value)} />
                          </label>
                        </Show>
                        <Show when={runKind() === "repro" || runKind() === "command" || runKind() === "verify"}>
                          <label class="security-field">
                            <span>{at("debug.runExpectedExit")}</span>
                            <input class="security-input" type="number" value={runExpectedExit()} onInput={(event) => setRunExpectedExit(event.currentTarget.value)} />
                          </label>
                        </Show>
                        <Show when={runKind() === "bisect"}>
                          <label class="security-field">
                            <span>{at("debug.runGood")}</span>
                            <input class="security-input" value={runGood()} onInput={(event) => setRunGood(event.currentTarget.value)} />
                          </label>
                          <label class="security-field">
                            <span>{at("debug.runBad")}</span>
                            <input class="security-input" value={runBad()} onInput={(event) => setRunBad(event.currentTarget.value)} />
                          </label>
                        </Show>
                        <Show when={runKind() === "scan"}>
                          <label class="security-field">
                            <span>{at("debug.runCategories")}</span>
                            <input class="security-input" value={runCategories()} onInput={(event) => setRunCategories(event.currentTarget.value)} />
                          </label>
                        </Show>
                        <Show when={runKind() === "dap"}>
                          <label class="security-field">
                            <span>{at("debug.runInvestigation")}</span>
                            <select class="security-input" value={runInvestigation()} onChange={(event) => setRunInvestigation(event.currentTarget.value)}>
                              <option value="">—</option>
                              <For each={dapList() ?? []}>
                                {(inv) => (
                                  <option value={inv.id}>
                                    {inv.id} — {inv.title}
                                  </option>
                                )}
                              </For>
                            </select>
                          </label>
                        </Show>
                      </div>
                      <Show when={runKind() === "analyze" || runKind() === "logs" || runKind() === "symbolize"}>
                        <label class="security-field">
                          <span>{at("debug.runText")}</span>
                          <textarea class="security-input security-textarea" rows="5" value={runText()} onInput={(event) => setRunText(event.currentTarget.value)} />
                        </label>
                      </Show>
                      <Show when={runKind() === "repro" || runKind() === "command" || runKind() === "verify" || runKind() === "bisect"}>
                        <label class="security-field">
                          <span>{at("debug.runShell")}</span>
                          <input class="security-input" value={runShell()} onInput={(event) => setRunShell(event.currentTarget.value)} />
                        </label>
                      </Show>
                      <Show when={runKind() === "repro" || runKind() === "verify"}>
                        <label class="security-field">
                          <span>{at("debug.runFailureMarker")}</span>
                          <input class="security-input" value={runFailureMarker()} onInput={(event) => setRunFailureMarker(event.currentTarget.value)} />
                        </label>
                      </Show>
                      <button type="button" class="security-btn security-btn-primary" disabled={running()} onClick={() => void runDiagnostic()}>
                        {running() ? at("debug.running") : at("debug.runButton")}
                      </button>
                    </div>

                    <div class="security-runs">
                      <Show when={(runs() ?? []).length > 0} fallback={<p class="security-note">{at("debug.noRuns")}</p>}>
                        <For each={runs() ?? []}>
                          {(run) => (
                            <button
                              type="button"
                              class={`security-run-row ${runOutcome()?.run.id === run.id ? "debug-case-row-active" : ""}`}
                              onClick={() => void openRun(run.id)}
                            >
                              <span class="security-run-main">
                                <strong>{run.kind}</strong> · {run.status} · {run.duration_ms}ms
                                <span class="debug-meta"> {run.summary}</span>
                              </span>
                              <Show when={loadingRun() === run.id}>
                                <span class="debug-meta">…</span>
                              </Show>
                            </button>
                          )}
                        </For>
                      </Show>
                    </div>
                    <Show when={runOutcome()}>
                      {(outcome) => (
                        <div class="debug-run-result">
                          <h4 class="security-heading">{at("debug.runResult")}</h4>
                          <RunDetail run={outcome().run} />
                        </div>
                      )}
                    </Show>
                  </section>

                  <section class="security-section">
                    <h3 class="security-heading">{at("debug.fix")}</h3>
                    <Show when={c().fix}>
                      {(fx) => (
                        <div class="security-finding">
                          <div class="security-finding-head">
                            <span class="security-finding-title">{fx().summary}</span>
                            <span class="security-severity">{fx().applied ? "applied" : "proposed"}</span>
                          </div>
                          <Show when={fx().description}>
                            <p class="security-finding-desc">{fx().description}</p>
                          </Show>
                          <div class="security-finding-meta">
                            <Show when={(fx().files ?? []).length > 0}>files: {(fx().files ?? []).join(", ")} · </Show>
                            <Show when={fx().commit}>commit: <code>{fx().commit}</code> · </Show>
                            <Show when={fx().regression_test}>regression: {fx().regression_test}</Show>
                          </div>
                        </div>
                      )}
                    </Show>
                    <button type="button" class="security-btn" onClick={() => setFixOpen(!fixOpen())}>
                      {at("debug.saveFix")}
                    </button>
                    <Show when={fixOpen()}>
                      <div class="debug-editor">
                        <label class="security-field">
                          <span>{at("debug.fixSummary")}</span>
                          <input class="security-input" value={fixSummary()} onInput={(event) => setFixSummary(event.currentTarget.value)} />
                        </label>
                        <label class="security-field">
                          <span>{at("debug.fixDescription")}</span>
                          <textarea class="security-input security-textarea" rows="2" value={fixDescription()} onInput={(event) => setFixDescription(event.currentTarget.value)} />
                        </label>
                        <div class="security-grid">
                          <label class="security-field">
                            <span>{at("debug.fixFiles")}</span>
                            <input class="security-input" value={fixFiles()} onInput={(event) => setFixFiles(event.currentTarget.value)} />
                          </label>
                          <label class="security-field">
                            <span>{at("debug.commit")}</span>
                            <input class="security-input" value={fixCommit()} onInput={(event) => setFixCommit(event.currentTarget.value)} />
                          </label>
                        </div>
                        <label class="security-field">
                          <span>{at("debug.fixRegression")}</span>
                          <input class="security-input" value={fixRegression()} onInput={(event) => setFixRegression(event.currentTarget.value)} />
                        </label>
                        <label class="security-check">
                          <input type="checkbox" checked={fixApplied()} onChange={(event) => setFixApplied(event.currentTarget.checked)} />
                          <span>
                            <strong>{at("debug.fixApplied")}</strong>
                          </span>
                        </label>
                        <button type="button" class="security-btn security-btn-primary" disabled={savingFix() || !fixSummary().trim()} onClick={() => void saveFix()}>
                          {savingFix() ? at("debug.saving") : at("debug.saveFix")}
                        </button>
                      </div>
                    </Show>
                  </section>

                  <section class="security-section">
                    <h3 class="security-heading">{at("debug.dap")}</h3>
                    <p class="security-note">{at("debug.dapHint")}</p>
                    <Show when={(dapList() ?? []).length > 0} fallback={<p class="security-note">{at("debug.noDap")}</p>}>
                      <For each={dapList() ?? []}>
                        {(inv) => (
                          <div class="security-run-row">
                            <span class="security-run-main">
                              <code>{inv.id}</code> {inv.title}{" "}
                              <span class="debug-meta">
                                {inv.status} · {inv.outcome || "-"} · {inv.updated_at}
                              </span>
                            </span>
                            <button type="button" class="security-btn" disabled={running()} onClick={() => void importDap(inv.id)}>
                              {at("debug.dapImport")}
                            </button>
                          </div>
                        )}
                      </For>
                    </Show>
                  </section>

                  <section class="security-section">
                    <h3 class="security-heading">{at("debug.notes")}</h3>
                    <Show when={(c().notes ?? []).length > 0}>
                      <ul class="debug-list-plain">
                        <For each={c().notes ?? []}>{(note) => <li>{note}</li>}</For>
                      </ul>
                    </Show>
                    <div class="security-add-row">
                      <input
                        class="security-input"
                        value={noteDraft()}
                        placeholder={at("debug.notePlaceholder")}
                        aria-label={at("debug.notePlaceholder")}
                        onInput={(event) => setNoteDraft(event.currentTarget.value)}
                        onKeyDown={(event) => {
                          if (event.key === "Enter") {
                            event.preventDefault()
                            void addNote()
                          }
                        }}
                      />
                      <button type="button" class="security-btn" disabled={addingNote() || !noteDraft().trim()} onClick={() => void addNote()}>
                        {at("debug.addNote")}
                      </button>
                    </div>
                  </section>

                  <Show when={(c().artifacts ?? []).length > 0}>
                    <section class="security-section">
                      <h3 class="security-heading">{at("debug.artifacts")}</h3>
                      <div class="security-finding-meta">
                        <For each={c().artifacts ?? []}>
                          {(art) => (
                            <div>
                              <code>{art.path}</code> · {art.size} bytes · sha256 {art.sha256.slice(0, 12)}…
                            </div>
                          )}
                        </For>
                      </div>
                    </section>
                  </Show>

                  <Show when={(c().timeline ?? []).length > 0}>
                    <section class="security-section">
                      <h3 class="security-heading">{at("debug.timeline")}</h3>
                      <ul class="debug-list-plain">
                        <For each={(c().timeline ?? []).slice(-25)}>
                          {(event) => (
                            <li>
                              <code>{event.time}</code> <strong>{event.kind}</strong> {event.summary}
                            </li>
                          )}
                        </For>
                      </ul>
                    </section>
                  </Show>
                </>
              )}
            </Show>
          </main>
        </div>
      </div>
    </>
  )
}
