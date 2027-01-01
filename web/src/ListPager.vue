<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  kind: 'Job' | 'Site' | 'Migration' | 'Variable' | 'Group'
  number: number
  size: number
  total: number
  disabled?: boolean
  more?: boolean
  partial?: boolean
}>()
const emit = defineEmits<{ go: [page: number]; resize: [size: number] }>()
const pages = computed(() => Math.max(1, Math.ceil(props.total / props.size)))
// Jobs need a cursor to move forward. Only offer pages we can actually reach.
const reachable = computed(() => props.kind !== 'Job' ? pages.value : props.number + Number(props.more))
</script>

<template>
  <div class="pages">
    <span class="pageSummary" role="status">
      Page {{ number }} of {{ pages }} · {{ total }} {{ partial ? 'loaded ' : '' }}{{ kind.toLowerCase() }}{{ total === 1 ? '' : 's' }}
    </span>
    <div class="pageControls">
      <span class="pageSize">
        <span>Rows per page</span>
        <USelect :model-value="size" :items="[25, 50, 100]" :aria-label="kind + 's per page'"
          :disabled="disabled" variant="none" size="sm" class="sizeSelect"
          :content="{ side: 'top', align: 'end' }" :ui="{ content: 'ksChoices' }"
          @update:model-value="(value: number) => emit('resize', value)" />
      </span>
      <UPagination :aria-label="kind + ' pages'" :page="number" :total="reachable" :items-per-page="1"
        :sibling-count="1" :show-edges="false" :disabled="disabled" color="neutral" variant="ghost"
        active-color="primary" active-variant="soft" size="sm" :ui="{ first: 'hidden!', last: 'hidden!' }"
        @update:page="(page: number) => { if (page !== props.number) emit('go', page) }" />
    </div>
  </div>
</template>
