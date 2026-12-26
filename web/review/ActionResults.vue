<script setup>
import { databaseBlock, unfinishedDatabase } from '../dashboard/database.js'
import DatabaseProgress from '../dashboard/DatabaseProgress.vue'
import SiteResult from '../dashboard/SiteResult.vue'
import { computed } from 'vue'
import { useDashboard } from '../dashboard/context.js'
const { curr, s, go, dbAction } = useDashboard()
const flow = s.flow
const unfinished = computed(() => unfinishedDatabase(curr.value))
const transfers = computed(() =>
  s.page === 'Database' ? flow.transfers.filter((t) => t.siteId === curr.value?.id) : []
)
const runs = computed(() => flow.runs.filter((r) => !curr.value || r.a.id === curr.value.id))
</script>
<template>
  <div v-if="runs.length" class="reviewResults">
    <div v-for="r in runs" :key="r.task.id" class="flowBanner card" role="status">
      <Icon
        :name="r.status === 'running' ? 'loader' : r.status === 'done' ? 'circle-check' : 'triangle-alert'"
        :class="{ spin: r.status === 'running' }"
      />
      <div>
        <strong>{{ r.a.name }}</strong>
        <p>
          {{
            r.status === 'running'
              ? r.steps[r.step][0] + '…'
              : r.status === 'done'
                ? r.message
                : 'Update stopped. Review the failed check.'
          }}
        </p>
        <p
          v-if="
            curr &&
            curr.releases.length > 1 &&
            ['Overview', 'Deployments'].includes(s.page) &&
            r.status !== 'done'
          "
        >
          {{ flow.rollbackReason(curr) }}
        </p>
      </div>
      <UButton
        variant="link"
        class="link"
        @click="r.status === 'done' ? flow.openResult(r) : flow.progress(r)"
      >
        {{
          r.status === 'running' ? 'View progress' : r.status === 'done' ? 'Open result' : 'Review problem'
        }}
      </UButton>
    </div>
  </div>
  <div v-if="unfinished || transfers.length || curr?.protection" class="reviewResults">
    <div v-if="unfinished" class="flowBanner card databaseNotice" role="status">
      <Icon name="triangle-alert" />
      <div>
        <strong>{{ databaseBlock(curr) }}</strong>
        <p>
          Database creation, imports, variable changes, staging copies, retirement and backups are unavailable
          until then.
        </p>
        <p v-if="s.page === 'Database' && unfinished.removing">
          Choose Connect on {{ unfinished.name }} to copy the command.
        </p>
      </div>
      <UButton v-if="s.page !== 'Database'" variant="link" class="link" @click="go('Database', curr)"
        >Open Database</UButton
      >
      <UButton
        v-else-if="!unfinished.removing && unfinished.status === 'incomplete'"
        variant="link"
        class="link"
        :disabled="!!curr.protection || !!curr.importing"
        :aria-label="'Continue setup for ' + unfinished.name"
        @click="dbAction('database-create', curr, unfinished)"
        >Continue setup</UButton
      >
    </div>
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
    <div class="flowBanner card" v-if="curr?.protection" role="alert">
      <Icon name="triangle-alert" />
      <div>
        <strong>Database recovery required · {{ curr.protection.database }}</strong>
        <p>
          Site stopped. Database access is blocked. Restore verified backup #{{ curr.protection.backup }} in
          the terminal and check it before reopening access.
        </p>
      </div>
    </div>
  </div>
  <SiteResult />
  <Teleport :key="curr?.id" v-if="curr?.container && s.page === 'Settings'" defer to="#environment">
    <div v-if="curr.environmentMessage || curr.restartRequired" class="reviewEnvironment" role="status">
      <div>
        <strong v-if="curr.restartRequired">{{
          curr.stopped ? 'Waiting for site start' : 'Restart required'
        }}</strong>
        <p>{{ curr.environmentMessage }}</p>
        <p v-if="curr.restartRequired && flow.deploying(curr)">Restart after this deployment finishes.</p>
      </div>
      <UButton
        v-if="curr.restartRequired && !curr.stopped"
        variant="link"
        class="btn"
        :disabled="flow.deploying(curr)"
        @click="flow.restart(curr)"
        >Restart now</UButton
      >
      <UButton
        v-else-if="!curr.restartRequired"
        variant="link"
        class="ic"
        aria-label="Dismiss variable result"
        @click="curr.environmentMessage = ''"
        ><Icon name="x"
      /></UButton>
    </div>
  </Teleport>
</template>

<style scoped>
.transferStatus .transferText {
  min-width: 0;
  flex: 1;
}
</style>
