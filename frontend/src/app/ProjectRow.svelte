<script lang="ts">
  import type { ProjectView } from './appApi'
  import { projectSubtitle } from './format'

  interface Props {
    project: ProjectView
    selected: boolean
    onSelect: () => void
    onRemove: () => void
  }
  let { project, selected, onSelect, onRemove }: Props = $props()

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
  <button type="button" class="remove" aria-label="Odobrať projekt" onclick={remove}>×</button>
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
  .remove {
    flex: none;
    width: 24px;
    margin-right: 4px;
    background: none;
    border: none;
    color: #8b949e;
    font-size: 16px;
    cursor: pointer;
    visibility: hidden;
  }
  .row:hover .remove,
  .remove:focus-visible {
    visibility: visible;
  }
  .remove:hover { color: #f85149; }
</style>
