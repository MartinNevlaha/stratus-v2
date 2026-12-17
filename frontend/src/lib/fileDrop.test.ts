// @vitest-environment jsdom
import { describe, it, expect, afterEach } from 'vitest'
import { shellQuote, blockStrayFileDrops } from './fileDrop'

describe('shellQuote', () => {
  it('should keep a plain path unchanged', () => {
    expect(shellQuote('/a/b-1_c.png')).toBe('/a/b-1_c.png')
    expect(shellQuote('/a+b,c:d@e%f.txt')).toBe('/a+b,c:d@e%f.txt')
  })
  it('should quote a path with a space', () => {
    expect(shellQuote('/c/d e.pdf')).toBe("'/c/d e.pdf'")
  })
  it('should escape a single quote', () => {
    expect(shellQuote("/x/it's")).toBe("'/x/it'\\''s'")
  })
})

describe('blockStrayFileDrops', () => {
  let remove: (() => void) | null = null
  afterEach(() => {
    remove?.()
    remove = null
  })

  // jsdom has no DragEvent or DataTransfer.
  function dragEvent(type: 'dragover' | 'drop', types: string[]) {
    const dataTransfer = { types, dropEffect: 'copy' }
    const e = new Event(type, { bubbles: true, cancelable: true })
    Object.defineProperty(e, 'dataTransfer', { value: dataTransfer })
    return { e, dataTransfer }
  }

  it('should prevent a file drop nothing else handled', () => {
    remove = blockStrayFileDrops(window)
    const over = dragEvent('dragover', ['Files'])
    document.body.dispatchEvent(over.e)
    expect(over.e.defaultPrevented).toBe(true)
    expect(over.dataTransfer.dropEffect).toBe('none')

    const drop = dragEvent('drop', ['Files'])
    document.body.dispatchEvent(drop.e)
    expect(drop.e.defaultPrevented).toBe(true)
  })

  it('should leave a drop a handler already prevented to that handler', () => {
    const el = document.createElement('div')
    document.body.appendChild(el)
    el.addEventListener('dragover', (e) => e.preventDefault())
    remove = blockStrayFileDrops(window)

    const over = dragEvent('dragover', ['Files'])
    el.dispatchEvent(over.e)
    expect(over.e.defaultPrevented).toBe(true)
    expect(over.dataTransfer.dropEffect).toBe('copy')
    el.remove()
  })

  it('should ignore drags without files', () => {
    remove = blockStrayFileDrops(window)
    const over = dragEvent('dragover', ['text/plain'])
    document.body.dispatchEvent(over.e)
    expect(over.e.defaultPrevented).toBe(false)

    const bare = new Event('drop', { bubbles: true, cancelable: true })
    document.body.dispatchEvent(bare)
    expect(bare.defaultPrevented).toBe(false)
  })

  it('should stop blocking once the remover ran', () => {
    remove = blockStrayFileDrops(window)
    remove()
    remove = null
    const drop = dragEvent('drop', ['Files'])
    document.body.dispatchEvent(drop.e)
    expect(drop.e.defaultPrevented).toBe(false)
  })
})
