<script>
import { useDashboard } from './context.js'
export default { setup: useDashboard }
</script>
<template>
  <template v-if="s.page === 'Logs'">
    <div class="row wrap">
      <UButton
        variant="link"
        color="neutral"
        class="btn"
        @click="
          download(
            'sample.log',
            logs(curr)
              .map((x) => x.join(' '))
              .join('\n')
          )
        "
      >
        <Icon name="download" />
        Export logs
      </UButton>
      <label class="find">
        <Icon name="search" />
        <UInput variant="none" class="controlField" v-model="s.search" placeholder="Search logs" type="search" />
      </label>
      <USelect
        v-model="s.log"
        :items="['All', 'Application', 'Access', 'Caddy', 'Worker']"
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
      <p v-if="!logs(curr).length">No matching logs.</p>
    </div>
  </template>
</template>
