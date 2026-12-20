// @vitest-environment jsdom
import { describe, it, expect, afterEach } from 'vitest'
import { shellQuote, blockStrayFileDrops, localPathsFromUriList, hasUriList } from './fileDrop'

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

describe('localPathsFromUriList', () => {
  it('should decode spaces, diacritics and # when the URI is percent-encoded', () => {
    expect(localPathsFromUriList('file:///home/u/My%20Pictures/sn%C3%ADmka%20%231.png\r\n')).toEqual([
      '/home/u/My Pictures/snímka #1.png',
    ])
  })
  it('should keep a literal percent sign when it is encoded as %25', () => {
    expect(localPathsFromUriList('file:///tmp/100%25.txt')).toEqual(['/tmp/100%.txt'])
  })
  it('should skip comments, blank lines and non-file URIs', () => {
    expect(localPathsFromUriList('# c\r\n\r\nhttps://example.com/a.png\r\nfile:///tmp/a.txt')).toEqual(['/tmp/a.txt'])
  })
  it('should accept localhost and skip other hosts', () => {
    expect(localPathsFromUriList('file://localhost/tmp/a.txt\nfile://nas/share/b.txt')).toEqual(['/tmp/a.txt'])
  })
  it('should skip a line that cannot be decoded', () => {
    expect(localPathsFromUriList('file:///tmp/%E0%A4%A\nfile:///tmp/ok.txt')).toEqual(['/tmp/ok.txt'])
  })
})

describe('hasUriList', () => {
  it('should tell a uri-list drag from one without', () => {
    expect(hasUriList({ types: ['text/uri-list', 'text/html'] })).toBe(true)
    expect(hasUriList({ types: ['text/plain'] })).toBe(false)
    expect(hasUriList(null)).toBe(false)
    expect(hasUriList(undefined)).toBe(false)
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

  it('should cancel dragover and drop when the drag carries only text/uri-list', () => {
    remove = blockStrayFileDrops(window)
    const over = dragEvent('dragover', ['text/uri-list', 'text/html'])
    document.body.dispatchEvent(over.e)
    expect(over.e.defaultPrevented).toBe(true)
    expect(over.dataTransfer.dropEffect).toBe('none')

    const drop = dragEvent('drop', ['text/uri-list', 'text/html'])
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
