<script setup>
import FlowSelect from './FlowSelect.vue'
defineProps({ mysql: Object, label: { type: String, default: 'Database engine' } })
const engine = defineModel()
</script>
<template>
  <FlowSelect
    v-model="engine"
    :label="label"
    :items="[
      { label: 'PostgreSQL 16', value: 'postgresql' },
      {
        label: mysql?.available ? 'MySQL 8.0' : 'MySQL 8.0 · ' + (mysql?.reason || 'Not connected yet'),
        value: 'mysql',
        disabled: !mysql?.available
      }
    ]"
  />
  <small v-if="mysql && !mysql.available">
    MySQL is {{ mysql.reason.toLowerCase() }}.
    <template v-if="mysql.command"
      >An administrator can install it once on the server. <code>{{ mysql.command }}</code></template
    >
    <template v-else>Start it in Services first.</template>
  </small>
</template>
