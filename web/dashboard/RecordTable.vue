<script setup>
import { computed } from 'vue'
import { statuses } from './data.js'
import KeptFiles from './KeptFiles.vue'
const props = defineProps({ records: Object, editIndex: Number })
const fields = computed(() =>
  props.records.headers.map((header, index) => ({
    id: 'field' + index,
    slot: 'field' + index + '-cell',
    header,
    meta: { style: { td: { '--field': JSON.stringify(header) } } }
  }))
)
const columns = computed(() =>
  props.records.rows.some((row) => row.actions.length)
    ? [...fields.value, { id: 'actions', header: 'Actions' }]
    : fields.value
)
</script>
<template>
  <UTable
    class="records"
    :columns="columns"
    :data="records.rows"
    :empty="records.empty"
    :expanded="editIndex >= 0 ? { [editIndex]: true } : {}"
  >
    <template v-for="(field, i) in fields" :key="field.id" #[field.slot]="{ row }">
      <template v-for="v in [row.original.cells[i]]">
        <UBadge
          v-if="v?.pill"
          class="badge"
          variant="soft"
          :class="{
            neutral: !statuses.includes(v.pill) && !['Live', 'Connected'].includes(v.pill) && !v.pill.startsWith('In use'),
            warn: ['Review', 'Attention', 'Pending', 'Waiting', 'Expiring soon', 'Invalid', 'Setup incomplete', 'Application password unfinished', 'Recovery required', 'Restart required', 'Removal unfinished', 'Restarting', 'Missing', 'Check failed', 'Failed', 'Not applied'].includes(v.pill)
          }"
        >
          {{ v.pill }}
        </UBadge>
        <span v-else-if="v?.name">
          <strong>{{ v.name }}</strong>
          <small>{{ v.sub }}</small>
          <KeptFiles v-if="v.kept?.length" :lines="v.kept" />
        </span>
        <span v-else>{{ v }}</span>
      </template>
    </template>
    <template #actions-cell="{ row }">
      <div class="row wrap">
        <UButton
          v-for="action in row.original.actions"
          :key="action.name"
          variant="link"
          color="neutral"
          class="link"
          v-bind="action.attrs"
          @click="!action.attrs?.disabled && $emit('action', action, row.index)"
        >
          {{ action.name }}
        </UButton>
      </div>
    </template>
    <template #expanded><slot /></template>
  </UTable>
</template>
