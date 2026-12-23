// @vitest-environment jsdom
import { it, expect, vi } from 'vitest'
import { flushSync, mount, unmount } from 'svelte'
import ProjectRow from './ProjectRow.svelte'
import type { ProjectView } from './appApi'

function project(over: Partial<ProjectView> = {}): ProjectView {
  return {
    root: '/p/alfa', name: 'alfa', running: true, starting: false, error: '', port: 41777, version: '0.26.0',
    outdated: false, working: 0, waiting: 0, failed: 0, sessions: [], ...over,
  }
}

function render(p: ProjectView, props: Record<string, unknown> = {}) {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const onSelect = vi.fn()
  const onRemove = vi.fn()
  const onOpenFolder = vi.fn()
  const app = mount(ProjectRow, { target, props: { project: p, selected: false, onSelect, onRemove, onOpenFolder, ...props } })
  flushSync()
  return { target, app, onSelect, onRemove, onOpenFolder }
}

it('should show the waiting badge and subtitle', () => {
  const { target, app } = render(project({ waiting: 3, working: 2 }))
  try {
    expect(target.querySelector('.badge')?.textContent).toBe('3')
    expect(target.textContent).toContain('2 agenti pracujú')
    expect(target.textContent).toContain('alfa')
  } finally {
    unmount(app)
  }
})

it('should show no badge when nothing waits', () => {
  const { target, app } = render(project())
  try {
    expect(target.querySelector('.badge')).toBeNull()
  } finally {
    unmount(app)
  }
})

it('should select the project when the row is clicked', () => {
  const { target, app, onSelect } = render(project())
  try {
    ;(target.querySelector('.select') as HTMLButtonElement).click()
    expect(onSelect).toHaveBeenCalledOnce()
  } finally {
    unmount(app)
  }
})

it('should open the folder without selecting or removing the project', () => {
  const { target, app, onSelect, onRemove, onOpenFolder } = render(project({ running: false }))
  try {
    const btn = target.querySelector('button[aria-label="Otvoriť priečinok"]') as HTMLButtonElement
    expect(btn.title).toBe('Otvoriť priečinok /p/alfa')
    btn.click()
    expect(onOpenFolder).toHaveBeenCalledOnce()
    expect(onSelect).not.toHaveBeenCalled()
    expect(onRemove).not.toHaveBeenCalled()
  } finally {
    unmount(app)
  }
})

it('should remove the project only after confirmation', () => {
  const { target, app, onRemove, onSelect } = render(project())
  const confirm = vi.spyOn(window, 'confirm')
  try {
    const btn = target.querySelector('button[aria-label="Odobrať projekt"]') as HTMLButtonElement
    confirm.mockReturnValueOnce(false)
    btn.click()
    expect(onRemove).not.toHaveBeenCalled()
    confirm.mockReturnValueOnce(true)
    btn.click()
    expect(confirm).toHaveBeenLastCalledWith('Odobrať projekt alfa zo zoznamu? Server a relácie bežia ďalej.')
    expect(onRemove).toHaveBeenCalledOnce()
    expect(onSelect).not.toHaveBeenCalled()
  } finally {
    confirm.mockRestore()
    unmount(app)
  }
})
