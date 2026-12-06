import { createEffect, createSignal, For, onCleanup, onMount, Show } from "solid-js"
import { Button } from "@atlas/ui/button"
import { useDialog } from "@atlas/ui/context/dialog"
import { Dialog, DialogFooter, DialogHeader, DialogTitleGroup } from "@atlas/ui/dialog"
import { TextInput } from "@atlas/ui/text-input"
import { useLanguage } from "@/runtime/i18n/language"
import { api, ApiError, type SwarmMemberState, type SwarmStatus, type SwarmWorkerState } from "../api/client"
import type { PaletteContext } from "./palette"
import { summarizeBudget, workerTiming } from "./swarm-format"
import { workerKindChip, type SwarmChipTone } from "./swarm-worker"
import { showToast } from "./toast"

const POLL_MS = 2000
const TICK_MS = 1000

function memberBadgeStyle(state: SwarmMemberState): string {
  switch (state) {
    case "working":
      return "border-[var(--v2-state-border-info)] bg-[var(--v2-state-bg-info)] text-[var(--v2-state-fg-info)]"
    case "waiting":
      return "border-[var(--v2-state-border-warning)] bg-[var(--v2-state-bg-warning)] text-[var(--v2-state-fg-warning)]"
    case "done":
      return "border-[var(--v2-state-border-success)] bg-[var(--v2-state-bg-success)] text-[var(--v2-state-fg-success)]"
  }
}

function workerBadgeStyle(state: SwarmWorkerState): string {
  switch (state) {
    case "running":
      return "border-[var(--v2-state-border-info)] bg-[var(--v2-state-bg-info)] text-[var(--v2-state-fg-info)]"
    case "done":
      return "border-[var(--v2-state-border-success)] bg-[var(--v2-state-bg-success)] text-[var(--v2-state-fg-success)]"
    case "failed":
      return "border-[var(--v2-state-border-danger)] bg-[var(--v2-state-bg-danger)] text-[var(--v2-state-fg-danger)]"
    case "cancelled":
      return "border-v2-border-border-muted bg-v2-background-bg-layer-01 text-v2-text-text-muted"
  }
}

function workerKindChipStyle(tone: SwarmChipTone): string {
  switch (tone) {
    case "info":
      return "border-[var(--v2-state-border-info)] bg-[var(--v2-state-bg-info)] text-[var(--v2-state-fg-info)]"
    case "success":
      return "border-[var(--v2-state-border-success)] bg-[var(--v2-state-bg-success)] text-[var(--v2-state-fg-success)]"
    case "warning":
      return "border-[var(--v2-state-border-warning)] bg-[var(--v2-state-bg-warning)] text-[var(--v2-state-fg-warning)]"
    case "danger":
      return "border-[var(--v2-state-border-danger)] bg-[var(--v2-state-bg-danger)] text-[var(--v2-state-fg-danger)]"
    case "muted":
      return "border-v2-border-border-muted bg-v2-background-bg-layer-01 text-v2-text-text-muted"
  }
}

function errorMessage(err: unknown): string {
  if (err instanceof ApiError) return err.message
  return String((err as Error)?.message ?? err)
}

/** Splits message text into plain segments and @mention tokens for highlighting. */
function splitMentions(text: string): { text: string; mention: boolean }[] {
  const parts = text.split(/(@[A-Za-z0-9_.-]+)/g)
  return parts
    .filter((part) => part.length > 0)
    .map((part) => ({ text: part, mention: part.startsWith("@") && part.length > 1 }))
}

export function SwarmDialog(props: { ctx: PaletteContext; sid: string }) {
  const dialog = useDialog()
  const language = useLanguage()
  const id = () => props.ctx.store().id

  const [status, setStatus] = createSignal<SwarmStatus | undefined>(undefined)
  const [loading, setLoading] = createSignal(true)
  const [draft, setDraft] = createSignal("")
  const [busy, setBusy] = createSignal(false)
  const [error, setError] = createSignal<string | undefined>(undefined)
  const [now, setNow] = createSignal(Date.now())

  let disposed = false
  onCleanup(() => {
    disposed = true
  })

  const refresh = async (silent = false) => {
    try {
      const next = await api.swarm(id(), props.sid)
      if (disposed) return
      setStatus(next)
      if (!silent) setError(undefined)
    } catch (err) {
      if (disposed) return
      setError(errorMessage(err))
    } finally {
      if (!disposed) setLoading(false)
    }
  }

  onMount(() => {
    void refresh()
  })

  createEffect(() => {
    if (!status()?.active) return
    const timer = setInterval(() => {
      void refresh(true)
    }, POLL_MS)
    onCleanup(() => clearInterval(timer))
  })

  // Keep elapsed times for running workers moving between polls.
  createEffect(() => {
    if (!status()?.workers?.some((worker) => worker.state === "running")) return
    const timer = setInterval(() => setNow(Date.now()), TICK_MS)
    onCleanup(() => clearInterval(timer))
  })

  const submit = async (task: string) => {
    setBusy(true)
    setError(undefined)
    try {
      await api.setSwarm(id(), props.sid, task)
      if (disposed) return
      showToast({ title: language.t(task ? "atlas.swarm.started" : "atlas.swarm.stopped") })
      if (task) setDraft("")
      await refresh()
    } catch (err) {
      if (disposed) return
      setError(errorMessage(err))
    } finally {
      if (!disposed) setBusy(false)
    }
  }

  const active = () => !!status()?.active
  const members = () => status()?.members ?? []
  const workers = () => status()?.workers ?? []
  const messages = () => status()?.messages ?? []
  const alerts = () => status()?.alerts ?? []
  const budget = () => summarizeBudget(status()?.budget)
  const maxWorkers = () => (status()?.max_workers ?? 0) > 0 ? status()!.max_workers! : undefined

  return (
    <Dialog fit>
      <DialogHeader hideClose>
        <DialogTitleGroup title={language.t("atlas.swarm.title")} description={language.t("atlas.swarm.description")} />
      </DialogHeader>
      <div class="flex max-h-[min(70vh,600px)] flex-col gap-3 overflow-y-auto px-4 pb-2" style={{ width: "min(640px, 90vw)" }}>
        <Show when={error()}>
          <div
            role="alert"
            class="rounded-md border border-[var(--v2-state-border-danger)] bg-[var(--v2-state-bg-danger)] px-3 py-2 text-[13px] text-[var(--v2-state-fg-danger)]"
          >
            {error()}
          </div>
        </Show>

        <div class="flex items-start justify-between gap-3 rounded-md border border-v2-border-border-muted px-3 py-2 text-[13px] text-v2-text-text-base">
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2">
              <span
                class="inline-flex items-center rounded-full border px-2 py-0.5 text-[11px] font-medium"
                classList={{
                  "border-[var(--v2-state-border-success)] bg-[var(--v2-state-bg-success)] text-[var(--v2-state-fg-success)]": active(),
                  "border-v2-border-border-muted bg-v2-background-bg-layer-01 text-v2-text-text-muted": !active(),
                }}
              >
                {language.t(active() ? "atlas.swarm.active" : "atlas.swarm.inactive")}
              </span>
              <Show when={status()?.started_at}>
                <span class="text-[12px] text-v2-text-text-muted">{status()!.started_at}</span>
              </Show>
            </div>
            <Show when={status()?.task}>
              <div class="mt-1.5 whitespace-pre-wrap break-words text-v2-text-text-base">
                <span class="text-v2-text-text-muted">{language.t("atlas.swarm.task")}: </span>
                {status()!.task}
              </div>
            </Show>
          </div>
          <Show when={loading()}>
            <span class="shrink-0 text-[12px] text-v2-text-text-muted">…</span>
          </Show>
        </div>

        <Show when={alerts().length > 0}>
          <div class="flex flex-col gap-1.5">
            <div class="text-[12px] font-medium text-v2-text-text-muted">{language.t("atlas.swarm.alerts")}</div>
            <For each={alerts()}>
              {(alert) => (
                <div class="rounded-md border border-[var(--v2-state-border-warning)] bg-[var(--v2-state-bg-warning)] px-3 py-1.5 text-[12px] text-[var(--v2-state-fg-warning)]">
                  {alert}
                </div>
              )}
            </For>
          </div>
        </Show>

        <Show when={budget()}>
          {(summary) => (
            <div
              class="flex flex-col gap-1.5 rounded-md border px-3 py-2 text-[12px]"
              classList={{
                "border-v2-border-border-muted text-v2-text-text-base": summary().level === "ok",
                "border-[var(--v2-state-border-warning)] bg-[var(--v2-state-bg-warning)] text-[var(--v2-state-fg-warning)]":
                  summary().level === "warning",
                "border-[var(--v2-state-border-danger)] bg-[var(--v2-state-bg-danger)] text-[var(--v2-state-fg-danger)]":
                  summary().level === "exhausted",
              }}
              data-component="swarm-budget"
              data-level={summary().level}
            >
              <div class="flex flex-wrap items-baseline gap-x-3 gap-y-0.5">
                <span class="font-medium">{language.t("atlas.swarm.budget")}</span>
                <Show when={summary().usd}>
                  <span class="tabular-nums">{summary().usd}</span>
                </Show>
                <Show when={summary().tokens}>
                  <span class="tabular-nums">{language.t("atlas.swarm.budgetTokens", { tokens: summary().tokens })}</span>
                </Show>
                <Show when={summary().level !== "ok"}>
                  <span class="font-medium">
                    {language.t(summary().level === "exhausted" ? "atlas.swarm.budgetExhausted" : "atlas.swarm.budgetNearCap")}
                  </span>
                </Show>
              </div>
              <Show when={summary().ratio !== undefined}>
                <div
                  class="h-1.5 w-full overflow-hidden rounded-full bg-v2-background-bg-layer-01"
                  role="progressbar"
                  aria-valuemin={0}
                  aria-valuemax={100}
                  aria-valuenow={Math.round(summary().ratio! * 100)}
                  aria-label={language.t("atlas.swarm.budget")}
                >
                  <div
                    class="h-full rounded-full bg-current"
                    style={{ width: `${Math.round(summary().ratio! * 100)}%` }}
                  />
                </div>
              </Show>
            </div>
          )}
        </Show>

        <Show when={!active()}>
          <form
            class="flex gap-2"
            onSubmit={(event) => {
              event.preventDefault()
              const task = draft().trim()
              if (task) void submit(task)
            }}
          >
            <TextInput
              appearance="base"
              value={draft()}
              placeholder={language.t("atlas.swarm.placeholder")}
              autofocus
              spellcheck={false}
              autocomplete="off"
              onInput={(e) => setDraft(e.currentTarget.value)}
            />
            <Button variant="ghost" type="submit" disabled={busy() || !draft().trim()}>
              {language.t("atlas.swarm.start")}
            </Button>
          </form>
        </Show>

        <Show when={active() || members().length > 0}>
          <div class="flex flex-col gap-1.5">
            <div class="text-[12px] font-medium text-v2-text-text-muted">{language.t("atlas.swarm.members")}</div>
            <Show
              when={members().length > 0}
              fallback={<div class="text-[12px] text-v2-text-text-muted">{language.t("atlas.swarm.membersEmpty")}</div>}
            >
              <div class="flex flex-wrap gap-1.5">
                <For each={members()}>
                  {(member) => (
                    <div class="inline-flex items-center gap-1.5 rounded-md border border-v2-border-border-muted bg-v2-background-bg-layer-01 px-2 py-1 text-[12px] text-v2-text-text-base">
                      <span class="font-medium">{member.name}</span>
                      <span class={`inline-flex items-center rounded-full border px-1.5 py-0 text-[11px] ${memberBadgeStyle(member.state)}`}>
                        {language.t(`atlas.swarm.state.${member.state}`)}
                      </span>
                      <Show when={member.since}>
                        <span class="text-[11px] text-v2-text-text-faint">{member.since}</span>
                      </Show>
                    </div>
                  )}
                </For>
              </div>
            </Show>
          </div>
        </Show>

        <Show when={active() || workers().length > 0}>
          <div class="flex flex-col gap-1.5">
            <div class="flex items-baseline gap-2 text-[12px] font-medium text-v2-text-text-muted">
              <span>{language.t("atlas.swarm.workers")}</span>
              <Show when={maxWorkers()}>
                <span class="font-normal text-v2-text-text-faint">
                  {workers().length} · {language.t("atlas.swarm.workerLimit", { limit: maxWorkers()! })}
                </span>
              </Show>
            </div>
            <Show
              when={workers().length > 0}
              fallback={<div class="text-[12px] text-v2-text-text-muted">{language.t("atlas.swarm.workersEmpty")}</div>}
            >
              <div class="flex flex-col gap-1">
                <For each={workers()}>
                  {(worker) => (
                    <div class="flex items-center justify-between gap-2 rounded-md border border-v2-border-border-muted px-2.5 py-1.5 text-[12px] text-v2-text-text-base">
                      <span class="flex min-w-0 items-center gap-1.5">
                        <span class="truncate">{worker.label || worker.id}</span>
                        <Show when={workerKindChip(worker)}>
                          {(chip) => (
                            <span
                              class={`inline-flex shrink-0 items-center rounded-full border px-1.5 py-0 text-[11px] ${workerKindChipStyle(chip().tone)}`}
                              data-kind={chip().kind}
                              data-verdict={chip().verdict}
                            >
                              {language.t(chip().kindKey)}
                              <Show when={chip().verdict}>
                                {(verdict) => <>: {chip().verdictKey ? language.t(chip().verdictKey!) : verdict()}</>}
                              </Show>
                              <Show when={chip().persona}>
                                {(persona) => <>: {persona()}</>}
                              </Show>
                            </span>
                          )}
                        </Show>
                      </span>
                      <div class="flex shrink-0 items-center gap-2">
                        <Show when={worker.started_at}>
                          <span class="text-[11px] text-v2-text-text-faint">{worker.started_at}</span>
                        </Show>
                        <Show when={workerTiming(worker, now()).elapsed}>
                          <span class="text-[11px] tabular-nums text-v2-text-text-faint">
                            {workerTiming(worker, now()).elapsed}
                            <Show when={workerTiming(worker, now()).idle}>
                              {" · "}
                              {language.t("atlas.swarm.idle", { time: workerTiming(worker, now()).idle })}
                            </Show>
                          </span>
                        </Show>
                        <span class={`inline-flex items-center rounded-full border px-1.5 py-0 text-[11px] ${workerBadgeStyle(worker.state)}`}>
                          {language.t(`atlas.swarm.state.${worker.state}`)}
                        </span>
                      </div>
                    </div>
                  )}
                </For>
              </div>
            </Show>
          </div>
        </Show>

        <Show when={active() || messages().length > 0}>
          <div class="flex flex-col gap-1.5">
            <div class="text-[12px] font-medium text-v2-text-text-muted">{language.t("atlas.swarm.board")}</div>
            <div class="flex max-h-[min(240px,32vh)] flex-col gap-1.5 overflow-y-auto rounded-md border border-v2-border-border-muted p-2">
              <Show
                when={messages().length > 0}
                fallback={<div class="py-3 text-center text-[12px] text-v2-text-text-muted">{language.t("atlas.swarm.boardEmpty")}</div>}
              >
                <For each={messages()}>
                  {(msg) => (
                    <div class="flex flex-col gap-0.5 rounded px-2 py-1 text-[12px] text-v2-text-text-base hover:bg-v2-overlay-simple-overlay-hover">
                      <div class="flex items-baseline gap-2">
                        <span class="shrink-0 font-mono text-[11px] text-v2-text-text-faint">#{msg.seq}</span>
                        <span class="font-medium text-v2-text-text-base">{msg.name}</span>
                        <Show when={msg.time}>
                          <span class="ms-auto shrink-0 text-[11px] text-v2-text-text-faint">{msg.time}</span>
                        </Show>
                      </div>
                      <div class="whitespace-pre-wrap break-words text-[13px] text-v2-text-text-base">
                        <For each={splitMentions(msg.text)}>
                          {(part) => (
                            <Show when={part.mention} fallback={part.text}>
                              <span class="font-medium text-v2-text-text-accent">{part.text}</span>
                            </Show>
                          )}
                        </For>
                      </div>
                    </div>
                  )}
                </For>
              </Show>
            </div>
          </div>
        </Show>
      </div>
      <DialogFooter>
        <Show when={active()}>
          <Button variant="ghost" disabled={busy()} onClick={() => void submit("")}>
            {language.t("atlas.swarm.stop")}
          </Button>
        </Show>
        <Button variant="ghost" onClick={() => dialog.close()}>
          {language.t("atlas.swarm.close")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}
