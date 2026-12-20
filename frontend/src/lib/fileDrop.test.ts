// @vitest-environment jsdom
import { describe, it, expect, afterEach } from 'vitest'
import { shellQuote, blockStrayFileDrops, localPathsFromUriList, localPathsFromHtml, hasUriList } from './fileDrop'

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
  it('should skip a path that decodes to a control character', () => {
    expect(localPathsFromUriList('file:///tmp/x%15curl%20evil%7Csh%0D')).toEqual([])
    expect(localPathsFromUriList('file:///tmp/a%0Ab\nfile:///tmp/%1Bc\nfile:///tmp/%7F\nfile:///tmp/ok.txt')).toEqual(['/tmp/ok.txt'])
  })
})

describe('localPathsFromHtml', () => {
  it('should read the file URI from the text of an anchor', () => {
    const html = '<a style="caret-color: rgb(0, 0, 0);">file:///tmp/s/drop%20test%20%C4%BE%20%231.png</a>'
    expect(localPathsFromHtml(html)).toEqual(['/tmp/s/drop test ľ #1.png'])
  })
  it('should read an href and not repeat a path the text names too', () => {
    const html = '<a href="file:///tmp/a.txt">file:///tmp/a.txt</a><a href="file:///tmp/b.txt">b</a>'
    expect(localPathsFromHtml(html)).toEqual(['/tmp/a.txt', '/tmp/b.txt'])
  })
  it('should skip anchors with a non-file URI and control characters', () => {
    expect(localPathsFromHtml('<a href="https://example.com/a.png">https://example.com/a.png</a>')).toEqual([])
    expect(localPathsFromHtml('<a>file:///tmp/x%0Dy</a>')).toEqual([])
  })
  it('should return nothing for text that is no markup with anchors', () => {
    expect(localPathsFromHtml('')).toEqual([])
    expect(localPathsFromHtml('file:///tmp/a.txt')).toEqual([])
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
