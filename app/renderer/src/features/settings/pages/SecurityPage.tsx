import { useCallback, useEffect, useState } from "react";
import { http } from "../../../api/http";
import { t } from "../../../lib/i18n";
import { Picker } from "../../../primitives/Picker";
import { Switch } from "../../../primitives/ui";
import { useApp } from "../../../stores/app";
import { Card, Empty, Note, Section, State, errorText, useWorkspaceId, wsApi } from "../common";

interface Playbook {
  id: string;
  title: string;
  description?: string;
  category: string;
  phase: string;
  source?: string;
  version?: number;
  based_on?: string;
  rationale?: string;
  adapters?: string[];
  cwes?: string[];
  tags?: string[];
  checks?: string[];
  validation?: string[];
  probes?: string[];
}

interface PlaybookStat {
  trials: number;
  wins: number;
  no_findings: number;
  refuted: number;
  false_positives: number;
  last_result?: string;
}

interface EvaluationCheck {
  name: string;
  passed: boolean;
  detail?: string;
}

interface PlaybookCandidate {
  id: string;
  status: string;
  playbook: Playbook;
  suggestion?: { kind?: string; reason?: string };
  evaluation: { passed: boolean; score: number; checks?: EvaluationCheck[] };
  promoted_version?: number;
  rejection_reason?: string;
}

interface PlaybookSelection {
  playbook: Playbook;
  score: number;
  mean_reward: number;
  exploration: number;
  context_boost: number;
  trials: number;
  wins: number;
  reason: string;
}

interface EvolutionSuggestion {
  kind: string;
  playbook_id?: string;
  suggested_id?: string;
  category?: string;
  cwes?: string[];
  reason: string;
  trials?: number;
  wins?: number;
  failures?: number;
  evidence?: string[];
}

interface OpplanObjective {
  id: string;
  phase: string;
  title: string;
  description?: string;
  status: string;
  playbook_id?: string;
  target?: string;
  adapters?: string[];
  evidence?: string[];
  manual?: boolean;
}

interface OpplanNextAction {
  objective_id: string;
  phase: string;
  title: string;
  target?: string;
  playbook_id?: string;
  adapters?: string[];
  reason?: string;
}

interface Opplan {
  goal: string;
  status: string;
  roe: { authorized: boolean; reference?: string; allow_active: boolean; rate_limit?: number; expires_at?: string };
  objectives: OpplanObjective[] | null;
  progress: { current_phase?: string; completed: number; total: number; blocked: number; next?: OpplanNextAction[]; warnings?: string[] };
}

interface AttackChain {
  id: string;
  title: string;
  severity: string;
  confidence?: string;
  impact?: string;
  steps?: string[];
  evidence?: string[];
}

interface ChainGraph {
  chains: AttackChain[] | null;
  correlations?: { kind: string; key: string; summary: string; max_severity: string }[];
  blast_radius?: { asset_id: string; value: string; reachable_assets: number; confirmed_findings: number; max_severity: string }[];
  stats: { findings: number; confirmed: number; assets: number; chains: number };
}

interface PlaybookLibrary {
  library: Playbook[];
  stats: Record<string, PlaybookStat>;
  candidates: PlaybookCandidate[];
}

interface AuditEvent {
  time: string;
  event: string;
  status?: string;
  adapter?: string;
  run_id?: string;
  finding_key?: string;
  target?: string;
  detail?: string;
}

interface KillSwitchState {
  active: boolean;
  path: string;
}

const PHASES = ["recon", "mapping", "testing", "validation", "reporting"];
const ASSET_TYPES = ["web", "api", "mobile", "source", "network", "cloud", "other"];

function formatWhen(value: string): string {
  if (!value) return "";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString(undefined, { dateStyle: "short", timeStyle: "short" });
}

export function SecurityPage() {
  const wsId = useWorkspaceId();
  const toast = useApp((s) => s.toast);
  const [playbooks, setPlaybooks] = useState<PlaybookLibrary | null>(null);
  const [plan, setPlan] = useState<Opplan | null>(null);
  const [chains, setChains] = useState<ChainGraph | null>(null);
  const [suggestions, setSuggestions] = useState<EvolutionSuggestion[]>([]);
  const [audit, setAudit] = useState<AuditEvent[]>([]);
  const [killSwitch, setKillSwitch] = useState<KillSwitchState | null>(null);
  const [selection, setSelection] = useState<PlaybookSelection[]>([]);
  const [phase, setPhase] = useState("testing");
  const [assetType, setAssetType] = useState("web");
  const [target, setTarget] = useState("");
  const [showAllPlaybooks, setShowAllPlaybooks] = useState(false);
  const [busy, setBusy] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState("");

  const load = useCallback(async (isCancelled?: () => boolean) => {
    if (!wsId) return;
    setBusy(true);
    const [libraryRes, opplanRes, chainRes, killRes, evolveRes, eventsRes] = await Promise.allSettled([
      http.get<PlaybookLibrary>(wsApi("/security/playbooks", wsId)),
      http.get<Opplan>(wsApi("/security/opplan", wsId)),
      http.get<ChainGraph>(wsApi("/security/chains", wsId)),
      http.get<KillSwitchState>(wsApi("/security/kill-switch", wsId)),
      http.get<EvolutionSuggestion[]>(wsApi("/security/playbooks/evolve?limit=6", wsId)),
      http.get<AuditEvent[]>(wsApi("/security/audit?limit=8", wsId)),
    ]);
    if (isCancelled?.()) return;
    const errors: string[] = [];
    if (libraryRes.status === "fulfilled") setPlaybooks(libraryRes.value);
    else errors.push(errorText(libraryRes.reason));
    if (opplanRes.status === "fulfilled") setPlan(opplanRes.value);
    else errors.push(errorText(opplanRes.reason));
    if (chainRes.status === "fulfilled") setChains(chainRes.value);
    else errors.push(errorText(chainRes.reason));
    if (killRes.status === "fulfilled") setKillSwitch(killRes.value);
    else errors.push(errorText(killRes.reason));
    if (evolveRes.status === "fulfilled") setSuggestions(evolveRes.value ?? []);
    if (eventsRes.status === "fulfilled") setAudit(eventsRes.value ?? []);
    setLoaded(true);
    setError(errors[0] ?? "");
    setBusy(false);
  }, [wsId]);

  useEffect(() => {
    let cancelled = false;
    void load(() => cancelled);
    return () => {
      cancelled = true;
    };
  }, [load]);

  const run = useCallback(
    async (action: () => Promise<string | void>) => {
      setBusy(true);
      setError("");
      try {
        const message = await action();
        if (message) toast(message);
      } catch (err) {
        const msg = errorText(err);
        setError(msg);
        toast(msg, "danger");
      } finally {
        setBusy(false);
      }
    },
    [toast],
  );

  const toggleKillSwitch = (active: boolean) =>
    run(async () => {
      const next = await http.post<KillSwitchState>(wsApi("/security/kill-switch", wsId), { active });
      setKillSwitch(next);
      await load();
      return active ? t("security.killSwitchEngaged") : t("security.killSwitchReleased");
    });

  const selectPlaybooks = () =>
    run(async () => {
      const result = await http.post<{ selections: PlaybookSelection[] }>(wsApi("/security/playbooks/select", wsId), {
        phase,
        asset_type: assetType,
        target: target.trim(),
        tags: [],
        limit: 3,
      });
      setSelection(result.selections ?? []);
    });

  const recordOutcome = (id: string, result: string) =>
    run(async () => {
      await http.post(wsApi("/security/playbooks/feedback", wsId), {
        playbook_id: id,
        result,
        target: target.trim(),
        asset_type: assetType,
        phase,
      });
      await load();
      return t("security.saved");
    });

  const updateObjective = (objectiveId: string, status: string) =>
    run(async () => {
      await http.post(wsApi("/security/opplan/update", wsId), {
        objective_id: objectiveId,
        status,
        evidence: status === "done" ? "marked done from Security settings" : "",
      });
      await load();
      return t("security.saved");
    });

  const promoteCandidate = (id: string) =>
    run(async () => {
      await http.post(wsApi(`/security/playbooks/candidates/${encodeURIComponent(id)}/promote`, wsId), {});
      await load();
      return t("security.promoted");
    });

  const rejectCandidate = (id: string) =>
    run(async () => {
      await http.post(wsApi(`/security/playbooks/candidates/${encodeURIComponent(id)}/reject`, wsId), { reason: "rejected from Security settings" });
      await load();
      return t("security.saved");
    });

  const objectives = plan?.objectives ?? [];
  const nextActions = plan?.progress?.next ?? [];
  const chainList = chains?.chains ?? [];
  const candidates = (playbooks?.candidates ?? []).filter((candidate) => candidate.status === "candidate");
  const allTried = (playbooks?.library ?? []).filter((pb) => (playbooks?.stats?.[pb.id]?.trials ?? 0) > 0 || pb.source !== "builtin");
  const tried = showAllPlaybooks ? allTried : allTried.slice(0, 8);

  return (
    <>
      {error && <Note tone="danger">{error}</Note>}

      <Section
        title={t("security.planTitle")}
        hint={t("security.planHint")}
        action={
          <button type="button" className="button" disabled={busy} onClick={() => void load()}>
            {t("security.refresh")}
          </button>
        }
      >
        {plan === null ? (
          <Empty>{loaded || !error ? t("security.loading") : t("security.loadFailed")}</Empty>
        ) : (
          <Card>
            <div className="setting">
              <div className="setting-text">
                <div>{plan.goal || t("security.planTitle")}</div>
                <div className="setting-hint">
                  {t("security.phase")}: {plan.progress?.current_phase || "—"} · {plan.progress?.completed ?? 0}/{plan.progress?.total ?? 0} ·{" "}
                  {plan.roe?.authorized ? t("security.authorized") : t("security.unauthorized")}
                  {plan.roe?.authorized ? ` · ${t("security.activeScans")}: ${plan.roe.allow_active ? t("security.allowed") : t("security.blocked")}` : ""}
                  {plan.roe?.rate_limit ? ` · ${plan.roe.rate_limit}/s` : ""}
                  {plan.roe?.expires_at ? ` · ${t("security.expires")} ${formatWhen(plan.roe.expires_at)}` : ""}
                  {plan.roe?.reference ? ` · ${plan.roe.reference}` : ""}
                </div>
              </div>
              <div className="setting-control">
                <State value={plan.status} />
              </div>
            </div>
            {(plan.progress?.warnings ?? []).map((warning, wi) => (
              <div key={`${wi}-${warning}`} className="setting">
                <div className="setting-text">
                  <Note tone="warning">{warning}</Note>
                </div>
              </div>
            ))}
            {objectives.map((objective) => (
              <div key={objective.id} className="setting">
                <div className="setting-text">
                  <div>{objective.title}</div>
                  <div className="setting-hint">
                    {objective.id} · {objective.phase}
                    {objective.playbook_id ? ` · ${objective.playbook_id}` : ""}
                    {objective.target ? ` · ${objective.target}` : ""}
                    {objective.manual ? ` · ${t("security.manual")}` : ""}
                  </div>
                  {(objective.evidence ?? []).slice(-2).map((item, ei) => (
                    <div key={`${ei}-${item}`} className="setting-hint">
                      • {item}
                    </div>
                  ))}
                </div>
                <div className="setting-control">
                  <div className="settings-inline-actions">
                    <State value={objective.status} />
                    {objective.status !== "done" && objective.status !== "skipped" && (
                      <>
                        <button type="button" className="button" disabled={busy} onClick={() => void updateObjective(objective.id, "done")}>
                          {t("security.markDone")}
                        </button>
                        <button type="button" className="button" disabled={busy} onClick={() => void updateObjective(objective.id, "skipped")}>
                          {t("security.skip")}
                        </button>
                      </>
                    )}
                  </div>
                </div>
              </div>
            ))}
            {nextActions.length > 0 && (
              <div className="setting">
                <div className="setting-text">
                  <div>{t("security.nextActions")}</div>
                  {nextActions.map((action) => (
                    <div key={action.objective_id} className="setting-hint">
                      {action.objective_id} · {action.title}
                      {action.playbook_id ? ` · ${action.playbook_id}` : ""}
                      {action.adapters?.length ? ` · ${action.adapters.join(", ")}` : ""}
                    </div>
                  ))}
                </div>
              </div>
            )}
          </Card>
        )}
      </Section>

      <Section title={t("security.playbooksTitle")} hint={t("security.playbooksHint")}>
        {playbooks === null ? (
          <Empty>{t("security.loading")}</Empty>
        ) : (
          <Card>
            <div className="security-filter-bar">
              <input
                className="input security-target-input"
                value={target}
                placeholder="https://app.example"
                aria-label={t("security.target")}
                onChange={(event) => setTarget(event.target.value)}
              />
              <Picker
                label={t("security.phase")}
                value={phase}
                options={PHASES.map((item) => ({ value: item, label: item }))}
                onChange={setPhase}
              />
              <Picker
                label={t("security.assetType")}
                value={assetType}
                options={ASSET_TYPES.map((item) => ({ value: item, label: item }))}
                onChange={setAssetType}
              />
              <button type="button" className="button" data-variant="primary" disabled={busy} onClick={() => void selectPlaybooks()}>
                {t("security.select")}
              </button>
            </div>

            {selection.map((item) => (
              <div key={item.playbook.id} className="setting">
                <div className="setting-text">
                  <div>
                    {item.playbook.title} <span className="setting-hint">({item.playbook.id})</span>
                  </div>
                  <div className="setting-hint">
                    {item.playbook.category} · {item.playbook.phase} · {item.reason} · {t("security.score")} {item.score.toFixed(2)} ·{" "}
                    {t("security.trials")} {item.trials} · {t("security.wins")} {item.wins}
                  </div>
                  {(item.playbook.adapters ?? []).length > 0 && (
                    <div className="setting-hint">{t("security.adapters")}: {(item.playbook.adapters ?? []).join(", ")}</div>
                  )}
                  {(item.playbook.checks ?? []).slice(0, 3).map((check, ci) => (
                    <div key={`${ci}-${check}`} className="setting-hint">
                      • {check}
                    </div>
                  ))}
                  {(item.playbook.validation ?? []).slice(0, 2).map((step, si) => (
                    <div key={`${si}-${step}`} className="setting-hint">
                      ✓ {step}
                    </div>
                  ))}
                </div>
                <div className="setting-control">
                  <div className="settings-inline-actions">
                    <button
                      type="button"
                      className="button"
                      disabled={busy}
                      onClick={() => void recordOutcome(item.playbook.id, "confirmed")}
                    >
                      {t("security.confirmed")}
                    </button>
                    <button
                      type="button"
                      className="button"
                      disabled={busy}
                      onClick={() => void recordOutcome(item.playbook.id, "no_finding")}
                    >
                      {t("security.noFinding")}
                    </button>
                    <button type="button" className="button" disabled={busy} onClick={() => void recordOutcome(item.playbook.id, "refuted")}>
                      {t("security.refuted")}
                    </button>
                    <button
                      type="button"
                      className="button"
                      disabled={busy}
                      onClick={() => void recordOutcome(item.playbook.id, "false_positive")}
                    >
                      {t("security.falsePositive")}
                    </button>
                  </div>
                </div>
              </div>
            ))}

            {suggestions.length > 0 && (
              <div className="setting">
                <div className="setting-text">
                  <div>{t("security.evolve")}</div>
                  {suggestions.map((suggestion) => (
                    <div key={`${suggestion.kind}-${suggestion.playbook_id ?? suggestion.suggested_id}`} className="setting-hint">
                      [{suggestion.kind}] {suggestion.playbook_id ?? suggestion.suggested_id} · {suggestion.reason}
                      {suggestion.evidence?.length ? ` · ${suggestion.evidence[0]}` : ""}
                    </div>
                  ))}
                </div>
              </div>
            )}

            {candidates.length > 0 && (
              <>
                <div className="setting">
                  <div className="setting-text">
                    <div>{t("security.candidates")}</div>
                    <div className="setting-hint">{t("security.candidatesHint")}</div>
                  </div>
                </div>
                {candidates.map((candidate) => {
                  const failed = (candidate.evaluation?.checks ?? []).filter((check) => !check.passed);
                  return (
                    <div key={candidate.id} className="setting">
                      <div className="setting-text">
                        <div>{candidate.playbook?.title ?? candidate.id}</div>
                        <div className="setting-hint">
                          {candidate.id} · {t("security.evaluation")}{" "}
                          {candidate.evaluation?.passed ? t("security.passed") : t("security.failed")} ({Math.round((candidate.evaluation?.score ?? 0) * 100)}
                          %)
                        </div>
                        {candidate.playbook?.rationale && <div className="setting-hint">{candidate.playbook.rationale}</div>}
                        {failed.map((check) => (
                          <div key={check.name} className="setting-hint">
                            ✗ {check.name}: {check.detail || t("security.failed")}
                          </div>
                        ))}
                      </div>
                      <div className="setting-control">
                        <div className="settings-inline-actions">
                          <button
                            type="button"
                            className="button"
                            disabled={busy || !candidate.evaluation?.passed}
                            onClick={() => void promoteCandidate(candidate.id)}
                          >
                            {t("security.promote")}
                          </button>
                          <button type="button" className="button" disabled={busy} onClick={() => void rejectCandidate(candidate.id)}>
                            {t("security.reject")}
                          </button>
                        </div>
                      </div>
                    </div>
                  );
                })}
              </>
            )}

            <div className="setting">
              <div className="setting-text">
                <div>{t("security.library")}</div>
                <div className="setting-hint">{t("security.libraryHint")}</div>
              </div>
              <div className="setting-control">
                <State value={t("security.libraryCount").replace("{count}", String((playbooks.library ?? []).length))} />
              </div>
            </div>
            {tried.length === 0 ? (
              <div className="setting">
                <div className="setting-text">
                  <Empty>{t("security.libraryEmpty")}</Empty>
                </div>
              </div>
            ) : (
              <>
                {tried.map((pb) => {
                  const stat = playbooks.stats?.[pb.id];
                  const failures = (stat?.no_findings ?? 0) + (stat?.refuted ?? 0) + (stat?.false_positives ?? 0);
                  return (
                    <div key={pb.id} className="setting">
                      <div className="setting-text">
                        <div>
                          {pb.title} <span className="setting-hint">({pb.id})</span>
                        </div>
                        <div className="setting-hint">
                          {pb.category} · {pb.phase} · v{pb.version ?? 1} · {t("security.trials")} {stat?.trials ?? 0} · {t("security.wins")}{" "}
                          {stat?.wins ?? 0}
                          {failures > 0 ? ` · ${t("security.failures")} ${failures}` : ""}
                          {pb.rationale ? ` · ${pb.rationale}` : ""}
                        </div>
                      </div>
                      <div className="setting-control">
                        <State value={pb.source ?? "builtin"} />
                      </div>
                    </div>
                  );
                })}
                {allTried.length > 8 && (
                  <div className="setting">
                    <button type="button" className="link-button" onClick={() => setShowAllPlaybooks((v) => !v)}>
                      {showAllPlaybooks ? t("security.showLess") : `${t("security.showAll")} (${allTried.length})`}
                    </button>
                  </div>
                )}
              </>
            )}
          </Card>
        )}
      </Section>

      <Section title={t("security.chainsTitle")} hint={t("security.chainsHint")}>
        {chains === null ? (
          <Empty>{t("security.loading")}</Empty>
        ) : (
          <Card>
            <div className="setting">
              <div className="setting-text">
                <div>{t("security.chainSummary")}</div>
                <div className="setting-hint">
                  {chains.stats?.findings ?? 0} {t("security.findings")} · {chains.stats?.confirmed ?? 0} {t("security.confirmedFindings")} ·{" "}
                  {chains.stats?.assets ?? 0} {t("security.assets")} · {chains.stats?.chains ?? 0} {t("security.chains")}
                </div>
              </div>
            </div>
            {chainList.length === 0 ? (
              <div className="setting">
                <div className="setting-text">
                  <Empty>{t("security.noChains")}</Empty>
                </div>
              </div>
            ) : (
              chainList.map((chain) => (
                <div key={chain.id} className="setting">
                  <div className="setting-text">
                    <div>{chain.title}</div>
                    <div className="setting-hint">
                      {chain.id} · {chain.confidence ?? "confirmed"}
                      {chain.impact ? ` · ${chain.impact}` : ""}
                    </div>
                    {(chain.steps ?? []).map((step, si) => (
                      <div key={`${si}-${step}`} className="setting-hint">
                        • {step}
                      </div>
                    ))}
                    {(chain.evidence ?? []).length > 0 && (
                      <div className="setting-hint">
                        {t("security.evidence")}: {(chain.evidence ?? []).join(", ")}
                      </div>
                    )}
                  </div>
                  <div className="setting-control">
                    <State value={chain.severity} tone={/critical|high/i.test(chain.severity) ? "danger" : /medium/i.test(chain.severity) ? "warning" : undefined} />
                  </div>
                </div>
              ))
            )}
            {(chains.correlations ?? []).map((correlation) => (
              <div key={`${correlation.kind}-${correlation.key}`} className="setting">
                <div className="setting-text">
                  <div>{correlation.summary}</div>
                  <div className="setting-hint">
                    {correlation.kind} · {t("security.maxSeverity")} {correlation.max_severity}
                  </div>
                </div>
              </div>
            ))}
            {(chains.blast_radius ?? []).map((blast) => (
              <div key={blast.asset_id} className="setting">
                <div className="setting-text">
                  <div>{blast.value}</div>
                  <div className="setting-hint">
                    {blast.confirmed_findings} {t("security.confirmedFindings")} · {blast.reachable_assets} {t("security.reachableAssets")} ·{" "}
                    {blast.max_severity}
                  </div>
                </div>
              </div>
            ))}
          </Card>
        )}
      </Section>

      <Section title={t("security.auditTitle")} hint={t("security.auditHint")}>
        {!loaded ? (
          <Empty>{t("security.loading")}</Empty>
        ) : audit.length === 0 ? (
          <Empty>{t("security.noAudit")}</Empty>
        ) : (
          <Card>
            {audit.map((event, index) => (
              <div key={`${event.time}-${index}`} className="setting">
                <div className="setting-text">
                  <div>{event.event}</div>
                  <div className="setting-hint">
                    {formatWhen(event.time)}
                    {event.status ? ` · ${event.status}` : ""}
                    {event.adapter ? ` · ${event.adapter}` : ""}
                    {event.target ? ` · ${event.target}` : ""}
                    {event.finding_key ? ` · ${event.finding_key}` : ""}
                    {event.detail ? ` · ${event.detail}` : ""}
                  </div>
                </div>
              </div>
            ))}
          </Card>
        )}
      </Section>

      <Section title={t("security.killSwitch")} hint={t("security.killSwitchHint")}>
        <Card>
          <div className="setting">
            <div className="setting-text">
              <div>{t("security.killSwitchRow")}</div>
              <div className="setting-hint">{killSwitch?.path ?? ".atlas/security/KILL"}</div>
            </div>
            <div className="setting-control">
              <Switch label={t("security.killSwitch")} checked={killSwitch?.active ?? false} disabled={busy || killSwitch === null} onChange={(next) => void toggleKillSwitch(next)} />
            </div>
          </div>
          {killSwitch?.active && (
            <div className="setting">
              <div className="setting-text">
                <Note tone="danger">{t("security.killSwitchActive")}</Note>
              </div>
            </div>
          )}
        </Card>
      </Section>
    </>
  );
}
