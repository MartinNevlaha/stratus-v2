<script lang="ts">
  let { id }: { id: string; active: boolean; onGone: () => void } = $props()
  export function sendKeys(_data: string): void {}
</script>

<div data-terminal={id}></div>
