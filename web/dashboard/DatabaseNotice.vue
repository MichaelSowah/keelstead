<script setup>
// A database that did not finish holds back other changes to its site.
import { computed } from 'vue'
import { databaseBlock, unfinishedDatabase } from './database.js'
import { useDashboard } from './context.js'
const { curr, s, go, dbAction, dbBlocked } = useDashboard()
const unfinished = computed(() => unfinishedDatabase(curr.value))
const blocked = computed(() => s.rights?.manage===false ? 'Your role cannot do this.' : dbBlocked?.(curr.value, 'database-create') || '')
</script>
<template>
  <div v-if="unfinished" class="flowBanner card databaseNotice" role="status">
    <Icon name="triangle-alert" />
    <div>
      <strong>{{ databaseBlock(curr) }}</strong>
      <p>
        Database creation, variable changes, staging copies, retirement and backups are unavailable until
        then.
      </p>
      <p v-if="s.page === 'Database' && unfinished.removing">
        Choose Connect on {{ unfinished.name }} to copy the command.
      </p>
    </div>
    <UButton v-if="s.page !== 'Database'" variant="link" class="link" :disabled="s.rights?.manage===false" :title="s.rights?.manage===false?blocked:undefined" @click="go('Database', curr)"
      >Open Database</UButton
    >
    <UButton
      v-else-if="!unfinished.removing && unfinished.status === 'incomplete'"
      variant="link"
      class="link"
      :disabled="!!blocked"
      :title="blocked || undefined"
      :aria-label="'Continue setup for ' + unfinished.name"
      @click="dbAction('database-create', curr, unfinished)"
      >Continue setup</UButton
    >
  </div>
</template>
