import { describe, it, expect } from 'vitest'
import { encodeWav } from './wav'

function ascii(view: DataView, offset: number): string {
  return String.fromCharCode(
    view.getUint8(offset),
    view.getUint8(offset + 1),
    view.getUint8(offset + 2),
    view.getUint8(offset + 3),
  )
}

describe('encodeWav', () => {
  it('should write a 44-byte RIFF header for 16 kHz mono 16-bit PCM', () => {
    const n = 5
    const buf = encodeWav([new Float32Array(n)], 16000)
    const v = new DataView(buf)
    expect(buf.byteLength).toBe(44 + 2 * n)
    expect(ascii(v, 0)).toBe('RIFF')
    expect(v.getUint32(4, true)).toBe(36 + 2 * n)
    expect(ascii(v, 8)).toBe('WAVE')
    expect(ascii(v, 12)).toBe('fmt ')
    expect(v.getUint32(16, true)).toBe(16)
    expect(v.getUint16(20, true)).toBe(1)
    expect(v.getUint16(22, true)).toBe(1)
    expect(v.getUint32(24, true)).toBe(16000)
    expect(v.getUint32(28, true)).toBe(32000)
    expect(v.getUint16(32, true)).toBe(2)
    expect(v.getUint16(34, true)).toBe(16)
    expect(ascii(v, 36)).toBe('data')
    expect(v.getUint32(40, true)).toBe(2 * n)
  })

  it('should clamp and scale samples', () => {
    const v = new DataView(encodeWav([Float32Array.of(1.5, -1.5, 0.5, 0)], 16000))
    const out = [0, 1, 2, 3].map((i) => v.getInt16(44 + 2 * i, true))
    expect(out).toEqual([32767, -32768, 16383, 0])
  })

  it('should keep chunk order', () => {
    const v = new DataView(encodeWav([Float32Array.of(0.5), Float32Array.of(-0.5)], 16000))
    expect([v.getInt16(44, true), v.getInt16(46, true)]).toEqual([16383, -16384])
  })
})
