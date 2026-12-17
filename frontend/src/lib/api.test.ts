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
})
