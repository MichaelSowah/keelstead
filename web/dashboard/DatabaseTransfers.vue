<script setup>
// Progress and results stay with the site when the dialog closes.
import { computed } from 'vue'
import DatabaseProgress from './DatabaseProgress.vue'
import { useDashboard } from './context.js'
const { curr, s } = useDashboard()
const flow = s.flow
const transfers = computed(() =>
  s.page === 'Database' ? flow.transfers.filter((t) => t.siteId === curr.value?.id) : []
)
</script>
<template>
  <div v-for="t in transfers" :key="t.id" class="flowBanner card transferStatus" role="status">
    <Icon
      :name="t.running ? 'loader' : t.warning ? 'triangle-alert' : 'circle-check'"
      :class="{ spin: t.running }"
    />
    <div class="transferText">
      <strong>{{ t.name }} · {{ t.message }}</strong>
      <p>{{ t.detail }}</p>
      <DatabaseProgress v-if="t.running && t.total" :label="t.detail" :value="t.current" :max="t.total" />
    </div>
    <UButton
      v-if="!t.running"
      variant="link"
      class="ic"
      :aria-label="'Dismiss result for ' + t.name"
      @click="flow.transfers.splice(flow.transfers.indexOf(t), 1)"
      ><Icon name="x"
    /></UButton>
  </div>
</template>

<style scoped>
.transferStatus .transferText {
  min-width: 0;
  flex: 1;
}
</style>
