<script setup lang="ts">
// Page numbers for cursor-paged lists. The API gives no total, so the pager
// shows the pages visited so far and, when there is one, the next page.
const props = defineProps<{ number: number; more: boolean; disabled: boolean }>()
const emit = defineEmits<{ go: [page: number] }>()
</script>

<template>
  <div class="pages">
    <span>Page {{ number }}</span>
    <UPagination aria-label="Job pages" :page="number" :total="number + (more ? 1 : 0)" :items-per-page="1" :sibling-count="1" :show-edges="false"
      :disabled="disabled" color="neutral" variant="ghost" active-color="primary" active-variant="soft" size="sm" :ui="{ first: 'hidden!', last: 'hidden!' }"
      @update:page="(page: number) => { if (page !== props.number) emit('go', page) }" />
  </div>
</template>
