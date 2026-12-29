<script>
import { useDashboard } from './context.js'
import TaskDialog from './TaskDialog.vue'
const sources = ['All', 'Application', 'Access', 'Caddy', 'Worker', 'Cron jobs', 'Error logs']
export default {
  components: { TaskDialog },
  setup: useDashboard,
  data: () => ({ exporting: false, format: 'Text' }),
  computed: {
    reader() {
      return this.curr.ops?.logs
    },
    available() {
      return sources.map((label) => ({
        label,
        value: label,
        disabled:
          !this.reader &&
          !this.s.logSources?.includes(label) &&
          !(label === 'Cron jobs' && this.curr.ops?.cron && !this.curr.ops.cron.locked)
      }))
    },
    offSource() {
      return this.reader?.sources[this.s.log] === 0
    },
    days() {
      if (!this.reader) return ['Today', 'Yesterday']
      const n = this.reader.sources[this.s.log] ?? Math.max(...Object.values(this.reader.sources))
      return Array.from({ length: Math.max(n, 1) }, (_, i) =>
        i === 0
          ? 'Today'
          : i === 1
            ? 'Yesterday'
            : new Date(Date.now() - 86400000 * i).toISOString().slice(0, 10)
      )
    },
    query() {
      return { source: this.s.log, day: Math.max(0, this.days.indexOf(this.s.day)), search: this.s.search }
    },
    visible() {
      return this.reader ? this.reader.read(this.query).slice(0, +this.s.limit) : this.logs(this.curr)
    }
  },
  watch: {
    days() {
      if (!this.days.includes(this.s.day)) this.s.day = 'Today'
    }
  },
  methods: {
    begin() {
      this.reader.reset()
      this.exporting = true
    }
  }
}
</script>
<template>
  <template v-if="s.page === 'Logs'">
    <div class="row wrap logFilters">
      <UButton
        variant="link"
        color="neutral"
        class="btn"
        v-bind="reader ? { disabled: reader.loading || reader.busy || !visible.length } : off('exportLogs')"
        @click="reader ? begin() : exportLogs(curr)"
      >
        <Icon name="download" />
        Export logs
      </UButton>
      <label class="find">
        <Icon name="search" />
        <UInput
          variant="none"
          class="controlField"
          v-model="s.search"
          aria-label="Search logs"
          placeholder="Search logs"
          type="search"
        />
      </label>
      <USelect
        v-model="s.log"
        aria-label="Log source"
        :items="available"
        class="ksSelect"
        :selected-icon="checkmark"
        :ui="{ content: 'ksChoices' }"
      >
        <template #trailing><Icon name="chevron-down" :size="15" /></template>
      </USelect>
      <USelect
        v-model="s.day"
        aria-label="Day in UTC"
        :items="days"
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
    <small v-if="!reader">More sources, earlier days and export · Not connected yet</small>
    <p v-if="reader?.loading" role="status">Reading logs…</p>
    <p v-else-if="reader?.readError" class="red" role="alert">{{ reader.readError }}</p>
    <p v-else-if="offSource" class="banner">
      {{ s.log === 'Access' ? 'Access logs' : s.log }} are off.
      <UButton class="link" variant="link" @click="go('Routing', curr)">Routing</UButton>
    </p>
    <div v-else class="logs">
      <div v-for="[time, src, status, msg] in visible">
        <span>{{ time }} UTC</span>
        <strong>{{ src }}</strong>
        <b>{{ status }}</b>
        <span class="logMessage">{{ msg }}</span>
      </div>
      <p v-if="s.live && s.log === 'All' && curr.ops?.cron && !curr.ops.cron.locked">
        Cron jobs have their own source.
      </p>
      <p v-if="s.logNote">{{ s.logNote }}</p>
      <p v-else-if="!visible.length">No matching logs.</p>
    </div>
    <TaskDialog
      v-if="reader && exporting"
      title="Export logs"
      :busy="reader.busy"
      :error="reader.error"
      :done="reader.done"
      submit="Export"
      @close="exporting = false"
      @submit="reader.start({ ...query, format })"
    >
      <p>
        {{ query.source }} · {{ s.day }} UTC ·
        {{ query.search ? 'Search “' + query.search + '”' : 'All matching lines' }}
      </p>
      <label class="taskField"
        >Format<select v-model="format" :disabled="reader.busy" class="taskInput">
          <option>Text</option>
          <option>JSON</option>
        </select></label
      >
      <div v-if="reader.busy" class="taskRow" role="status">
        <span>{{ reader.progress }} of {{ reader.total }} MB</span>
        <UButton variant="link" class="link" @click="reader.cancel()">Cancel export</UButton>
      </div>
    </TaskDialog>
    <!-- A source that pages its logs offers the lines before these. -->
    <UButton v-if="s.logOlder" variant="link" color="neutral" class="btn" @click="olderLogs(curr)">
      Show older lines
    </UButton>
  </template>
</template>
