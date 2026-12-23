<script lang="ts">
  import type { ProjectView } from './appApi'
  import { projectSubtitle } from './format'

  interface Props {
    project: ProjectView
    selected: boolean
    onSelect: () => void
    onRemove: () => void
    onOpenFolder: () => void
  }
  let { project, selected, onSelect, onRemove, onOpenFolder }: Props = $props()

  const state = $derived(project.error ? 'error' : project.running ? 'running' : 'stopped')

  function remove() {
    if (window.confirm(`Odobrať projekt ${project.name} zo zoznamu? Server a relácie bežia ďalej.`)) onRemove()
  }
</script>

<div class="row" class:selected>
  <button type="button" class="select" onclick={onSelect}>
    <span class="dot {state}"></span>
    <span class="text">
      <span class="name">{project.name}</span>
      <span class="sub">{projectSubtitle(project)}</span>
    </span>
    {#if project.waiting > 0}<span class="badge">{project.waiting}</span>{/if}
  </button>
  <button
    type="button"
    class="action folder"
    aria-label="Otvoriť priečinok"
    title="Otvoriť priečinok {project.root}"
    onclick={onOpenFolder}
  >
    <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round" aria-hidden="true">
      <path d="M1.75 3.25h4.5l1.5 2h6.5v7.5H1.75z" />
    </svg>
  </button>
  <button type="button" class="action remove" aria-label="Odobrať projekt" onclick={remove}>×</button>
</div>

<style>
  .row {
    display: flex;
    align-items: center;
    border-radius: 6px;
  }
  .row:hover,
  .row.selected {
    background: #21262d;
  }
  .select {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 6px 8px 10px;
    background: none;
    border: none;
    color: #c9d1d9;
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .dot {
    flex: none;
    width: 9px;
    height: 9px;
    border-radius: 50%;
  }
  .dot.running { background: #3fb950; }
  .dot.stopped { border: 2px solid #8b949e; }
  .dot.error { background: #f85149; }
  .text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .name {
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sub {
    font-size: 12px;
    color: #8b949e;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .badge {
    flex: none;
    background: #9e6a03;
    color: #fff;
    font-size: 12px;
    font-weight: 700;
    border-radius: 10px;
    padding: 0 7px;
  }
  .action {
    flex: none;
    width: 24px;
    background: none;
    border: none;
    color: #8b949e;
    font-size: 16px;
    cursor: pointer;
    visibility: hidden;
  }
  .row:hover .action,
  .row:focus-within .action {
    visibility: visible;
  }
  .folder svg { vertical-align: middle; }
  .folder:hover { color: #c9d1d9; }
  .remove { margin-right: 4px; }
  .remove:hover { color: #f85149; }
</style>
