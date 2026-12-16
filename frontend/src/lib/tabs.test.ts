// @vitest-environment jsdom
import { beforeEach, describe, it, expect, vi } from 'vitest'
import { loadActiveTab } from './store.svelte'

describe('loadActiveTab', () => {
  beforeEach(() => localStorage.clear())

  it('should open Wiki when the saved tab was memory', () => {
    localStorage.setItem('stratus-active-tab', 'memory')
    expect(loadActiveTab()).toBe('wiki')
  })

  it('should open Wiki when the saved tab was retrieval', () => {
    localStorage.setItem('stratus-active-tab', 'retrieval')
    expect(loadActiveTab()).toBe('wiki')
  })

  it('should open Tím when the saved tab was comms', () => {
    localStorage.setItem('stratus-active-tab', 'comms')
    expect(loadActiveTab()).toBe('team')
  })

  it('should keep a saved tab that still exists', () => {
    localStorage.setItem('stratus-active-tab', 'settings')
    expect(loadActiveTab()).toBe('settings')
  })

  it('should fall back to Overview for an unknown saved tab', () => {
    localStorage.setItem('stratus-active-tab', 'guardian')
    expect(loadActiveTab()).toBe('overview')
  })

  it('should fall back to Overview when storage is unavailable', () => {
    const spy = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('storage disabled')
    })
    try {
      expect(loadActiveTab()).toBe('overview')
    } finally {
      spy.mockRestore()
    }
  })
})
