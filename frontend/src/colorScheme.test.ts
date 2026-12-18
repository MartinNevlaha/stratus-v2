import { describe, expect, it } from 'vitest'
import html from '../index.html?raw'

describe('index.html', () => {
  it('should declare the dark color scheme so WebKit draws select boxes dark', () => {
    expect(html).toMatch(/<meta name="color-scheme" content="dark" \/>/)
  })
})
