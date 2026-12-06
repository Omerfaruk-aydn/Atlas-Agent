// Microphone dictation control for the web composer. Captures 16 kHz mono PCM
// through an AudioWorklet ("/pcm-capture.js"), encodes a WAV payload, and posts
// it to the gateway's offline speech endpoint.

import { createEffect, createSignal, onCleanup, Show, type Accessor } from "solid-js"
import { Icon } from "@atlas/ui/icon"
import { IconButton } from "@atlas/ui/icon-button"
import { Tooltip } from "@atlas/ui/tooltip"
import { useLanguage } from "@/runtime/i18n/language"
import { api, ApiError } from "../api/client"
import { showToast } from "./toast"
import { pcmWav } from "./voice-wav"

export { pcmWav }

export type VoicePhase = "idle" | "starting" | "recording" | "transcribing"

export function isVoiceCaptureSupported(): boolean {
  return (
    typeof navigator !== "undefined" &&
    typeof navigator.mediaDevices?.getUserMedia === "function" &&
    typeof AudioContext !== "undefined"
  )
}

function MicIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <rect x="5.75" y="1.75" width="4.5" height="8" rx="2.25" fill="currentColor" stroke="none" />
      <path d="M3.75 7.5v.75a4.25 4.25 0 0 0 8.5 0V7.5M8 12.5v1.75M5.75 14.25h4.5" stroke-width="1.35" />
    </svg>
  )
}

interface Capture {
  stream: MediaStream
  context: AudioContext
  node: AudioWorkletNode
  analyser: AnalyserNode
  blocks: Float32Array[]
}

export function VoiceInput(props: { workspaceID: Accessor<string>; onText: (text: string) => void; disabled?: boolean }) {
  const language = useLanguage()
  const [phase, setPhase] = createSignal<VoicePhase>("idle")
  const [seconds, setSeconds] = createSignal(0)
  const supported = isVoiceCaptureSupported()

  let capture: Capture | null = null
  let canvas: HTMLCanvasElement | undefined
  let request: AbortController | null = null
  let alive = true
  let finishing = false

  const release = () => {
    const current = capture
    capture = null
    if (!current) return
    current.stream.getTracks().forEach((track) => track.stop())
    current.node.disconnect()
    void current.context.close()
  }

  onCleanup(() => {
    alive = false
    request?.abort()
    request = null
    release()
  })

  const finish = async (keep: boolean) => {
    if (finishing) return
    finishing = true
    const current = capture
    if (!current || !keep) {
      request?.abort()
      request = null
      release()
      if (alive) setPhase("idle")
      finishing = false
      return
    }
    setPhase("transcribing")
    try {
      await new Promise<void>((resolve) => {
        const timeout = setTimeout(resolve, 300)
        const flushed = (event: MessageEvent) => {
          if (event.data !== "flushed") return
          clearTimeout(timeout)
          current.node.port.removeEventListener("message", flushed)
          resolve()
        }
        current.node.port.addEventListener("message", flushed)
        current.node.port.postMessage("flush")
      })
      const wav = pcmWav(current.blocks, current.context.sampleRate)
      release()
      const controller = new AbortController()
      request = controller
      const data = await api.transcribeSpeech(props.workspaceID(), language.intl(), wav, controller.signal)
      if (!alive) return
      const transcript = data?.text?.trim()
      if (transcript) {
        props.onText(transcript)
      } else {
        showToast({ variant: "error", title: language.t("atlas.voice.noSpeech") })
      }
    } catch (err) {
      if (alive && !(err instanceof DOMException && err.name === "AbortError")) {
        const message = err instanceof ApiError ? err.message : err instanceof Error ? err.message : String(err)
        showToast({ variant: "error", title: message })
      }
    } finally {
      request = null
      release()
      if (alive) setPhase("idle")
      finishing = false
    }
  }

  createEffect(() => {
    const currentPhase = phase()
    if (currentPhase !== "recording" && currentPhase !== "starting") return
    const escape = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault()
        event.stopPropagation()
        void finish(false)
      }
    }
    document.addEventListener("keydown", escape, true)
    onCleanup(() => document.removeEventListener("keydown", escape, true))

    if (currentPhase !== "recording") return
    const started = performance.now()
    const timer = setInterval(() => {
      const value = Math.floor((performance.now() - started) / 1000)
      setSeconds(value)
      if (value >= 120) void finish(true)
    }, 200)
    let frame = 0
    const levels = Array<number>(36).fill(0)
    const draw = () => {
      const source = capture
      const el = canvas
      if (source && el) {
        const samples = new Uint8Array(source.analyser.fftSize)
        source.analyser.getByteTimeDomainData(samples)
        const level = Math.sqrt(samples.reduce((sum, v) => sum + ((v - 128) / 128) ** 2, 0) / samples.length)
        levels.push(Math.min(1, level * 7))
        levels.shift()
        const ctx = el.getContext("2d")
        if (ctx) {
          const dpr = window.devicePixelRatio || 1
          const width = Math.max(1, el.clientWidth)
          const height = 22
          el.width = Math.max(1, Math.round(width * dpr))
          el.height = Math.round(height * dpr)
          ctx.scale(dpr, dpr)
          ctx.fillStyle = getComputedStyle(el).color
          for (let i = 0; i < levels.length; i++) {
            const h = Math.max(2, levels[i] * (height - 4))
            ctx.globalAlpha = 0.35 + (i / levels.length) * 0.65
            ctx.fillRect((i / levels.length) * width, (height - h) / 2, 2, h)
          }
        }
      }
      frame = requestAnimationFrame(draw)
    }
    frame = requestAnimationFrame(draw)
    onCleanup(() => {
      clearInterval(timer)
      cancelAnimationFrame(frame)
    })
  })

  const start = async () => {
    if (phase() !== "idle" || !supported || props.disabled) return
    setPhase("starting")
    setSeconds(0)
    let stream: MediaStream | null = null
    let context: AudioContext | null = null
    const controller = new AbortController()
    request = controller
    try {
      await api.speechStatus(props.workspaceID(), language.intl(), controller.signal)
      if (!alive || controller.signal.aborted) return
      stream = await navigator.mediaDevices.getUserMedia({
        audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true },
        video: false,
      })
      if (!alive || controller.signal.aborted) {
        stream.getTracks().forEach((track) => track.stop())
        return
      }
      context = new AudioContext({ sampleRate: 16000 })
      await context.audioWorklet.addModule("/pcm-capture.js")
      if (!alive || controller.signal.aborted) {
        stream.getTracks().forEach((track) => track.stop())
        await context.close()
        return
      }
      const node = new AudioWorkletNode(context, "atlas-pcm")
      const analyser = context.createAnalyser()
      analyser.fftSize = 256
      const blocks: Float32Array[] = []
      node.port.onmessage = (event) => {
        if (event.data instanceof Float32Array) blocks.push(event.data)
      }
      const source = context.createMediaStreamSource(stream)
      source.connect(analyser)
      source.connect(node)
      const mute = context.createGain()
      mute.gain.value = 0
      node.connect(mute).connect(context.destination)
      capture = { stream, context, node, analyser, blocks }
      await context.resume()
      request = null
      if (alive) setPhase("recording")
    } catch (err) {
      request = null
      stream?.getTracks().forEach((track) => track.stop())
      if (context && context.state !== "closed") void context.close()
      if (!alive) return
      setPhase("idle")
      if (err instanceof DOMException && err.name === "AbortError") return
      if (err instanceof DOMException && (err.name === "NotAllowedError" || err.name === "PermissionDeniedError")) {
        showToast({ variant: "error", title: language.t("atlas.voice.permissionDenied") })
        return
      }
      if (err instanceof DOMException) {
        showToast({ variant: "error", title: language.t("atlas.voice.micError") })
        return
      }
      const message = err instanceof ApiError ? err.message : err instanceof Error ? err.message : String(err)
      showToast({ variant: "error", title: message })
    }
  }

  return (
    <Show
      when={phase() !== "idle"}
      fallback={
        <Tooltip placement="top" value={language.t(supported ? "atlas.voice.record" : "atlas.voice.unsupported")}>
          <span class="inline-flex">
            <IconButton
              type="button"
              data-action="composer-voice"
              variant="ghost-muted"
              size="small"
              disabled={!supported || props.disabled}
              aria-label={language.t("atlas.voice.record")}
              icon={<MicIcon />}
              onClick={() => void start()}
            />
          </span>
        </Tooltip>
      }
    >
      <div
        data-component="voice-capture"
        data-phase={phase()}
        class="me-1 flex h-7 items-center gap-1.5 rounded-lg border border-v2-border-border-weak bg-v2-surface-surface-base px-2 text-[12px] text-v2-text-text-base"
      >
        <Show
          when={phase() === "recording"}
          fallback={
            <span class="max-w-[200px] truncate text-v2-text-text-muted" role="status">
              {language.t(phase() === "starting" ? "atlas.voice.starting" : "atlas.voice.transcribing")}
            </span>
          }
        >
          <canvas
            ref={canvas}
            class="h-[22px] w-[72px] shrink-0 text-v2-text-text-base"
            aria-label={language.t("atlas.voice.recording")}
          />
          <span class="tabular-nums text-v2-text-text-muted" role="timer">
            {Math.floor(seconds() / 60)}:{String(seconds() % 60).padStart(2, "0")}
          </span>
        </Show>
        <IconButton
          type="button"
          data-action="composer-voice-discard"
          variant="ghost-muted"
          size="small"
          disabled={phase() === "transcribing"}
          aria-label={language.t("atlas.voice.discard")}
          icon={<Icon name="close" size="small" />}
          onClick={() => void finish(false)}
        />
        <Show when={phase() === "recording"}>
          <IconButton
            type="button"
            data-action="composer-voice-confirm"
            variant="submit"
            size="small"
            aria-label={language.t("atlas.voice.confirm")}
            icon={<Icon name="check" size="small" />}
            onClick={() => void finish(true)}
          />
        </Show>
      </div>
    </Show>
  )
}
