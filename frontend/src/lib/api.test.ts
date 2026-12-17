import { describe, it, expect, afterEach, vi } from 'vitest'
import { uploadTerminalFile } from './api'

describe('uploadTerminalFile', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('should say the file is too large when the server answers 413', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 413 }))
    await expect(uploadTerminalFile(new Blob(['x']), 'big.bin')).rejects.toThrow('súbor je väčší ako 100 MB')
  })

  it('should keep the status in the error for other failures', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 500 }))
    await expect(uploadTerminalFile(new Blob(['x']), 'a.txt')).rejects.toThrow('Upload error: 500')
  })

  it('should refuse a file over 100 MiB without calling fetch', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    const big = { size: 100 * 1024 * 1024 + 1 } as Blob
    await expect(uploadTerminalFile(big, 'big.bin')).rejects.toThrow('súbor je väčší ako 100 MB')
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('should post a file of exactly 100 MiB', async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ path: '/p', filename: 'f' }) })
    vi.stubGlobal('fetch', fetchMock)
    const edge = new Blob(['x'])
    Object.defineProperty(edge, 'size', { value: 100 * 1024 * 1024 })
    await expect(uploadTerminalFile(edge, 'f')).resolves.toEqual({ path: '/p', filename: 'f' })
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })
})
