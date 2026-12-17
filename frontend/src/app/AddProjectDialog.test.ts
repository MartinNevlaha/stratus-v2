// @vitest-environment jsdom
import { it, expect, vi, beforeEach } from 'vitest'
import { flushSync, mount, unmount } from 'svelte'

const api = vi.hoisted(() => ({ addProject: vi.fn(), listKnown: vi.fn(), pickFolder: vi.fn() }))
vi.mock('./appApi', () => api)

import AddProjectDialog from './AddProjectDialog.svelte'

beforeEach(() => Object.values(api).forEach((f) => f.mockReset()))

function render() {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const onClose = vi.fn()
  const app = mount(AddProjectDialog, { target, props: { onClose } })
  flushSync()
  return { target, app, onClose }
}

const button = (t: HTMLElement, label: string) =>
  [...t.querySelectorAll('button')].find((b) => b.textContent === label) as HTMLButtonElement

it('should stay open after an add and reload the known list', async () => {
  api.listKnown.mockResolvedValueOnce([{ root: '/p/a', name: 'a' }, { root: '/p/b', name: 'b' }])
  api.listKnown.mockResolvedValueOnce([{ root: '/p/b', name: 'b' }])
  api.addProject.mockResolvedValue(undefined)
  const { target, app, onClose } = render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('/p/a'))
    button(target, 'Pridať').click()
    await vi.waitFor(() => expect(target.textContent).not.toContain('/p/a'))
    expect(api.addProject).toHaveBeenCalledWith('/p/a')
    expect(target.textContent).toContain('/p/b')
    expect(onClose).not.toHaveBeenCalled()
    button(target, 'Zavrieť').click()
    expect(onClose).toHaveBeenCalledOnce()
  } finally {
    unmount(app)
  }
})

it('should say when there is nothing else to add', async () => {
  api.listKnown.mockResolvedValue([])
  const { target, app } = render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('Žiadne ďalšie známe projekty.'))
  } finally {
    unmount(app)
  }
})

it('should show the API error of a failed add', async () => {
  api.listKnown.mockResolvedValue([{ root: '/p/a', name: 'a' }])
  api.addProject.mockRejectedValue(new Error('V priečinku nie je Stratus'))
  const { target, app } = render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('/p/a'))
    button(target, 'Pridať').click()
    await vi.waitFor(() => expect(target.textContent).toContain('V priečinku nie je Stratus'))
  } finally {
    unmount(app)
  }
})

it('should add the picked folder and ignore a cancelled dialog', async () => {
  api.listKnown.mockResolvedValue([])
  api.addProject.mockResolvedValue(undefined)
  api.pickFolder.mockResolvedValueOnce(null).mockResolvedValueOnce('/p/new')
  const { target, app } = render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('Žiadne'))
    button(target, 'Vybrať priečinok…').click()
    await vi.waitFor(() => expect(api.pickFolder).toHaveBeenCalledTimes(1))
    expect(api.addProject).not.toHaveBeenCalled()
    await vi.waitFor(() => expect(button(target, 'Vybrať priečinok…').disabled).toBe(false))
    button(target, 'Vybrať priečinok…').click()
    await vi.waitFor(() => expect(api.addProject).toHaveBeenCalledWith('/p/new'))
  } finally {
    unmount(app)
  }
})
