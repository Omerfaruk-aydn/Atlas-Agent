/** pcmWav encodes mono Float32 PCM blocks into a 16-bit PCM RIFF/WAVE buffer. */
export function pcmWav(blocks: Float32Array[], rate: number): ArrayBuffer {
  const length = blocks.reduce((n, block) => n + block.length, 0)
  const out = new ArrayBuffer(44 + length * 2)
  const view = new DataView(out)
  const text = (at: number, value: string) => {
    for (let i = 0; i < value.length; i++) view.setUint8(at + i, value.charCodeAt(i))
  }
  text(0, "RIFF")
  view.setUint32(4, 36 + length * 2, true)
  text(8, "WAVE")
  text(12, "fmt ")
  view.setUint32(16, 16, true)
  view.setUint16(20, 1, true)
  view.setUint16(22, 1, true)
  view.setUint32(24, rate, true)
  view.setUint32(28, rate * 2, true)
  view.setUint16(32, 2, true)
  view.setUint16(34, 16, true)
  text(36, "data")
  view.setUint32(40, length * 2, true)
  let at = 44
  for (const block of blocks) {
    for (const value of block) {
      const clamped = Math.max(-1, Math.min(1, value))
      view.setInt16(at, Math.round(clamped * (clamped < 0 ? 32768 : 32767)), true)
      at += 2
    }
  }
  return out
}
