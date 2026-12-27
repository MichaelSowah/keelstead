<script>
import { useDashboard } from './context.js'
export default { setup: useDashboard }
</script>
<template>
  <template v-if="s.page === 'Logs'">
    <div class="row wrap logFilters">
      <UButton
        variant="link"
        color="neutral"
        class="btn"
        v-bind="off('exportLogs')"
        @click="exportLogs(curr)"
      >
        <Icon name="download" />
        Export logs
      </UButton>
      <label class="find">
        <Icon name="search" />
        <UInput variant="none" class="controlField" v-model="s.search" aria-label="Search logs" placeholder="Search logs" type="search" />
      </label>
      <USelect
        v-model="s.log"
        :items="[...(s.logSources ?? ['All', 'Application', 'Access', 'Caddy', 'Worker']), ...(curr.ops?.cron?[{label:'Cron jobs',value:'Cron jobs',disabled:!!curr.ops.cron.locked}]:[])]"
        class="ksSelect"
        :selected-icon="checkmark"
        :ui="{ content: 'ksChoices' }"
      >
        <template #trailing><Icon name="chevron-down" :size="15" /></template>
      </USelect>
      <USelect
        v-model="s.day"
        :items="['Today', 'Yesterday']"
        class="ksSelect"
        :selected-icon="checkmark"
        :ui="{ content: 'ksChoices' }"
      >
        <template #trailing><Icon name="chevron-down" :size="15" /></template>
      </USelect>
      <USelect
        v-model="s.limit"
        :items="[5, 10, 100, 500, 1000, 10000].map((n) => ({ label: n + ' lines', value: String(n) }))"
        class="ksSelect"
        :selected-icon="checkmark"
        :ui="{ content: 'ksChoices' }"
      >
        <template #trailing><Icon name="chevron-down" :size="15" /></template>
      </USelect>
    </div>
    <div class="logs">
      <div v-for="[time, src, status, msg] in logs(curr)">
        <span>{{ time }} UTC</span>
        <strong>{{ src }}</strong>
        <b>{{ status }}</b>
        <span class="logMessage">{{ msg }}</span>
      </div>
      <p v-if="s.live && s.log === 'All' && curr.ops?.cron && !curr.ops.cron.locked">Cron jobs have their own source.</p>
      <p v-if="s.logNote">{{ s.logNote }}</p>
      <p v-else-if="!logs(curr).length">No matching logs.</p>
    </div>
    <!-- A source that pages its logs offers the lines before these. -->
    <UButton v-if="s.logOlder" variant="link" color="neutral" class="btn" @click="olderLogs(curr)">
      Show older lines
    </UButton>
  </template>
</template>
