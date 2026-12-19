<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { NavigationMenuItem, TableColumn, TabsItem } from '@nuxt/ui'
import SitesList from './SitesList.vue'
import JobsList from './JobsList.vue'
import WorkspaceDialog from './WorkspaceDialog.vue'
import { mode, modes } from './display'
import type { Environment, Summary } from './api'
type Worker = Environment['workers'][number]
import BackupDialog from './BackupDialog.vue'
import mark from './mark.svg'
import { useConsole } from './console'
import { age, human, jobResult, jobTarget, jobName, serverSections, sourceName, statusLabel, pending, statusKind, typeIcon, typeName, utc, waitReasons } from './presentation'
import { jobIcons, stateIcons } from './icons'

const revision = import.meta.env.VITE_REVISION
const source = import.meta.env.VITE_SOURCE
const { backup, confirmBackup, session, canLogin, password, expires, login, logout, menu, refresh, notice, busy,
  page, site, lookupFailure, job, jobs, view, chooseView, pageJobs, jobCursors, cursors, cooldown, now, paused } = useConsole()
const { intent, issue, blocked, wait, sending, refreshed } = backup
const unconfirmed = computed(() => !!intent.value && !intent.value.jobId && !blocked.value)
const route = useRoute()
const router = useRouter()
const workspace = ref<'Search Keelstead' | 'Switch site' | 'Quick guide'>()
const reveal = ref(false)
const requested = ref('')
const backups = computed(() => route.hash === '#backups')
// Single sites and jobs belong to their list's section.
const section = computed(() => /^\/(server|jobs)\//.test(route.path) ? 'server' : 'sites')
const mainNav = computed<NavigationMenuItem[]>(() => [
  { label: 'Sites', icon: 'i-lucide-layers', to: '/environments', active: section.value === 'sites' },
  { label: 'Server', icon: 'i-lucide-server', to: '/server/activity', active: section.value === 'server' }
])
// Group labels head each run of sections, as in the preview's rail.
const railNav = computed<NavigationMenuItem[]>(() => serverSections.flatMap((entry, i) => [
  ...(!i || serverSections[i - 1].group !== entry.group ? [{ label: entry.group, type: 'label' as const }] : []),
  { label: entry.name, icon: entry.icon, to: entry.path, active: route.path === entry.path || route.name === 'job' && entry.name === 'Activity' }
]))
const sectionMenu = serverSections.map(entry => ({ label: entry.name, icon: entry.icon, to: entry.path }))
const siteTabs: TabsItem[] = [{ label: 'Overview', value: 'overview' }, { label: 'Backups', value: 'backups' }]
const workerColumns: TableColumn<Worker>[] = [
  { accessorKey: 'group', header: 'Group' }, { accessorKey: 'desired', header: 'Desired' }, { accessorKey: 'running', header: 'Running' }
]
const shortfall = { class: { tr: (row: { original: Worker }) => row.original.running < row.original.desired ? 'shortfall' : '' } }
const modeIcons = { System: 'i-lucide-monitor', Light: 'i-lucide-sun', Dark: 'i-lucide-moon' }
function showTab(value: string | number) {
  void router.push(value === 'backups' ? route.path + '#backups' : route.path)
}
function goSites(n: number) {
  if (n <= cursors.value.length) void refresh(cursors.value.slice(0, n))
  else if (page.value?.nextCursor) void refresh([...cursors.value, page.value.nextCursor])
}

function review(item: Summary) {
  requested.value = item.id
  void router.push('/environments/' + item.id + '#backups')
}
function shortcut(event: KeyboardEvent) {
  if (!session.value || !(event.metaKey || event.ctrlKey) || event.key.toLowerCase() !== 'k') return
  event.preventDefault()
  if (!document.querySelector('[role=dialog]')) workspace.value = 'Search Keelstead'
}
watch([session, () => route.fullPath], () => {
  workspace.value = undefined
  if (!session.value || route.params.id !== requested.value) requested.value = ''
})
// Consume the menu shortcut once, even if the site has a pending backup.
watch(site, value => { if (value) requested.value = '' }, { flush: 'post' })
watch(canLogin, () => { reveal.value = false })
onMounted(() => document.addEventListener('keydown', shortcut))
onUnmounted(() => document.removeEventListener('keydown', shortcut))
</script>

<template>
  <UApp :toaster="null">
    <header v-if="session" class="bar">
      <ULink class="brand" to="/environments" active-class="" inactive-class="">
        <img :src="mark" alt="Keelstead" width="28" height="28"><span aria-hidden="true">Keelstead</span>
      </ULink>
      <UNavigationMenu class="main-nav" :items="mainNav" variant="link" aria-label="Main" :ui="{ link: 'nav' }" />
      <UDropdownMenu :items="sectionMenu" :content="{ align: 'start', sideOffset: 8 }" :ui="{ content: 'ks-choices' }">
        <UButton class="sections" icon="i-lucide-chevron-down" color="primary" variant="ghost" square aria-label="Server sections" />
      </UDropdownMenu>
      <UButton class="command" color="neutral" variant="outline" icon="i-lucide-search" aria-label="Search Keelstead" @click="workspace = 'Search Keelstead'">
        <span>Search…</span><UKbd value="⌘ K" />
      </UButton>
      <UButton class="help" color="neutral" variant="outline" icon="i-lucide-circle-help" square title="Quick guide" aria-label="Quick guide"
        @click="workspace = 'Quick guide'" />
      <UPopover v-model:open="menu" :content="{ align: 'end', sideOffset: 10 }" :ui="{ content: 'rounded-xl' }">
        <UButton class="account" color="neutral" variant="ghost" aria-label="Account">
          <UAvatar class="avatar" text="OP" aria-hidden="true" />
        </UButton>
        <template #content>
          <div class="profile">
            <strong>Operator</strong>
            <time :datetime="expires">Session expires at {{ utc(expires) }}</time>
            <div class="appearance">
              <p>Appearance</p>
              <UFieldGroup class="segmented" role="group" aria-label="Appearance">
                <UButton v-for="choice in modes" :key="choice" :icon="modeIcons[choice]" color="neutral" variant="ghost"
                  :aria-pressed="mode === choice" @click="mode = choice">{{ choice }}</UButton>
              </UFieldGroup>
            </div>
            <UButton variant="ghost" color="neutral" icon="i-lucide-log-out" @click="logout">Sign out</UButton>
          </div>
        </template>
      </UPopover>
    </header>
    <WorkspaceDialog v-if="session && workspace" :kind="workspace" :site="site" :page="page" :cursors="cursors"
      :cooldown="cooldown" @close="workspace = undefined" @failure="lookupFailure" />
    <aside v-if="session && section === 'server'" class="rail">
      <UNavigationMenu orientation="vertical" :items="railNav" aria-label="Server navigation" :ui="{ label: 'rail-group', link: 'item' }" />
    </aside>
    <main class="frame" tabindex="-1" :class="{ entry: !session, railed: session && section === 'server' }">
      <div v-if="!session" class="auth">
        <div class="brand"><img :src="mark" alt="" width="33" height="33">Keelstead</div>
        <UCard :ui="{ root: 'card login', body: 'login-body' }">
          <h1>Sign in</h1>
          <p>Operator access</p>
          <UAlert v-if="notice" class="alert" color="error" variant="subtle" role="alert" :title="notice" />
          <UForm v-if="canLogin" :state="{ password }" @submit="login">
            <UFormField label="Password" name="password">
              <UInput v-model="password" class="secret" :type="reveal ? 'text' : 'password'" autocomplete="current-password"
                required size="xl" :spellcheck="false" autocapitalize="none">
                <template #trailing>
                  <UButton color="neutral" variant="link" :icon="reveal ? 'i-lucide-eye-off' : 'i-lucide-eye'"
                    :aria-label="reveal ? 'Hide password' : 'Show password'" :aria-pressed="reveal" @click="reveal = !reveal" />
                </template>
              </UInput>
            </UFormField>
            <UButton class="submit" block type="submit" size="xl" trailing-icon="i-lucide-arrow-right" :disabled="busy || !password || !!cooldown">Sign in</UButton>
          </UForm>
          <p v-else-if="busy" role="status">Checking session…</p>
          <UButton v-else block size="lg" icon="i-lucide-refresh-cw" :disabled="!!cooldown" @click="refresh()">Check session</UButton>
          <p v-if="cooldown">Try again in {{ cooldown }}s.</p>
        </UCard>
      </div>
      <template v-else>
        <div class="crumbs" v-if="$route.name !== 'sites' && $route.name !== 'activity'">
          <UButton v-if="$route.name === 'job'" class="back" to="/server/activity" color="neutral" variant="link" icon="i-lucide-arrow-left">Server activity</UButton>
          <UButton v-else class="back" to="/environments" color="neutral" variant="link" icon="i-lucide-arrow-left">Sites</UButton>
          <UButton v-if="site" class="back" color="neutral" variant="link" trailing-icon="i-lucide-chevrons-up-down" @click="workspace = 'Switch site'">Switch site</UButton>
        </div>
        <UAlert v-if="notice" class="alert" color="error" variant="subtle" role="alert"
          :title="notice + (cooldown ? ' Try again in ' + cooldown + 's.' : '')">
          <template #actions><UButton variant="outline" color="neutral" :disabled="busy || !!cooldown" @click="refresh()">Try again</UButton></template>
        </UAlert>
        <SitesList v-if="page" :page="page" :number="cursors.length" :disabled="busy || !!cooldown"
          @failure="lookupFailure" @backup="review" @go="goSites" />
        <JobsList v-else-if="jobs" :jobs="jobs" :number="jobCursors.length" :view="view" :now="now" :disabled="busy || !!cooldown"
          @view="chooseView" @go="pageJobs" />
        <template v-else-if="site">
          <div class="title">
            <span class="symbol hero" :data-type="site.type"><UIcon :name="typeIcon(site.type)" /></span>
            <div><h1>{{ site.domain }}</h1><p>{{ typeName(site.type) }} · Live revision r{{ site.revision }}</p></div>
            <UBadge class="status" :title="site.state" :data-state="statusKind(site.state)" :icon="stateIcons[statusKind(site.state)]"
              color="neutral" variant="soft">{{ statusLabel(site.state) }}</UBadge>
            <div class="backup-action" v-if="!blocked && !intent">
              <BackupDialog :key="site.id" :site="site" :initially-open="requested === site.id" :disabled="busy || !!cooldown || !!wait || !!notice" @confirm="confirmBackup" />
            </div>
          </div>
          <UAlert v-if="sending" class="backup-note" color="primary" variant="subtle" role="status" title="Submitting backup request…" />
          <UAlert v-else-if="issue || intent || wait" class="backup-note" color="warning" variant="subtle">
            <template #description>
              <div :role="issue || wait || unconfirmed ? 'alert' : 'status'">
                <span v-if="issue">{{ issue }}</span>
                <span v-if="wait"> Try again in {{ wait }}s.</span>
                <p v-if="intent && !blocked">{{ intent.jobId ? 'Backup in progress or awaiting review' : 'Unconfirmed backup' }} · r{{ intent.revision }}</p>
                <p v-if="unconfirmed">We couldn’t confirm whether the server received this request. Retrying the same request won’t start a second backup.</p>
              </div>
            </template>
            <template #actions>
              <UButton v-if="blocked" color="neutral" variant="outline" @click="backup.discard(site.id)">I checked history</UButton>
              <UButton v-else-if="intent?.jobId" variant="link" :to="'/jobs/' + intent.jobId">View job</UButton>
              <BackupDialog v-else-if="intent" :site="site" :retry="intent" :disabled="busy || !!cooldown || !!wait || !!notice" @confirm="confirmBackup" />
            </template>
          </UAlert>
          <UTabs class="tabs" :items="siteTabs" :model-value="backups ? 'backups' : 'overview'" :content="false" variant="link"
            aria-label="Site sections" @update:model-value="showTab" />
          <UCard v-if="backups" :ui="{ root: 'card', header: 'card-head' }">
            <template #header><h2>Site backups</h2></template>
            <dl>
              <div><dt>Last retained backup</dt><dd>{{ age(site.lastBackupAt, now) }}
                <time v-if="site.lastBackupAt" :datetime="site.lastBackupAt">{{ utc(site.lastBackupAt) }}</time>
                <small>Archive verification is separate.</small>
              </dd></div>
              <div><dt>Live revision</dt><dd>r{{ site.revision }}</dd></div>
              <div><dt>Environment ID</dt><dd class="identifier">{{ site.id }}</dd></div>
            </dl>
            <template #footer>
              <div class="pages"><UButton variant="outline" color="neutral" icon="i-lucide-refresh-cw" :disabled="busy || !!cooldown" @click="refresh()">Check again</UButton></div>
            </template>
          </UCard>
          <div v-else class="columns">
            <UCard :ui="{ root: 'card', header: 'card-head' }">
              <template #header><h2>Site details</h2></template>
              <dl>
                <div><dt>Environment ID</dt><dd class="identifier">{{ site.id }}</dd></div>
                <div><dt>Application</dt><dd>{{ typeName(site.type) }}</dd></div>
                <div><dt>Live revision</dt><dd>r{{ site.revision }}</dd></div>
                <div><dt>Scheduler</dt><dd>{{ human(site.schedulerState) }}</dd></div>
                <div><dt>Last site backup</dt><dd>{{ age(site.lastBackupAt, now) }}<time v-if="site.lastBackupAt" :datetime="site.lastBackupAt">{{ utc(site.lastBackupAt) }}</time></dd></div>
              </dl>
            </UCard>
            <UCard :ui="{ root: 'card', header: 'card-head' }">
              <template #header><h2>Worker groups</h2></template>
              <UTable class="workers" :data="site.workers" :columns="workerColumns" :meta="shortfall" empty="No worker groups configured.">
                <template #running-cell="{ row: { original: group } }">{{ group.running }}
                  <small v-if="group.running < group.desired">{{ group.desired - group.running }} below target</small>
                </template>
              </UTable>
            </UCard>
          </div>
        </template>
        <template v-else-if="job">
          <div class="title">
            <span class="symbol"><UIcon :name="job.operation === 'backup' ? jobIcons.backup : jobIcons.other" /></span>
            <h1>{{ jobName(job) }}</h1>
            <UBadge role="status" aria-atomic="true" class="status" :title="job.state" :data-state="statusKind(job.state)"
              :icon="stateIcons[statusKind(job.state)]" color="neutral" variant="soft">{{ statusLabel(job.state) }}</UBadge>
          </div>
          <UAlert v-if="issue" class="backup-note" color="warning" variant="subtle" role="alert" :title="issue" />
          <UCard :ui="{ root: 'card job', header: 'card-head' }">
            <template #header><h2>Job details</h2></template>
            <dl>
              <div><dt>Job ID</dt><dd class="identifier">{{ job.id }}</dd></div>
              <div><dt>Site</dt><dd>
                <ULink v-if="job.siteActive" :to="'/environments/' + job.environmentId">{{ job.domain }}</ULink>
                <span v-else>{{ jobTarget(job) }}</span></dd></div>
              <div><dt>Source</dt><dd>{{ sourceName(job.source) }}</dd></div>
              <div v-if="job.scope === 'site' && job.revision > 0"><dt>Requested revision</dt><dd>r{{ job.revision }}</dd></div>
              <div><dt>Result</dt><dd>{{ jobResult(job.state, job.resultCode) }}<small v-if="job.acknowledged">Review acknowledged</small></dd></div>
              <div><dt>Submitted</dt><dd>{{ job.submittedAt ? utc(job.submittedAt) : 'Unknown' }}</dd></div>
              <div v-if="job.startedAt"><dt>Started</dt><dd>{{ utc(job.startedAt) }}</dd></div>
              <div v-if="job.finishedAt"><dt>Finished</dt><dd>{{ utc(job.finishedAt) }}</dd></div>
              <div v-if="job.state === 'succeeded' && job.operation === 'backup' && job.siteActive"><dt>Last site backup</dt>
                <dd>{{ refreshed?.lastBackupAt ? utc(refreshed.lastBackupAt) : refreshed ? 'No retained site backup' : 'Checking site details…' }}
                  <small>Archive verification is separate.</small>
                </dd>
              </div>
              <div><dt>Wait reason</dt><dd>{{ Object.hasOwn(waitReasons, job.waitCode) ? waitReasons[job.waitCode] : 'Unknown' }}
                <small v-if="job.holdId">Review hold {{ job.holdId }}</small></dd></div>
              <div><dt>Delays later changes</dt><dd>{{ job.blocksLaterChanges ? 'Yes' : 'No' }}</dd></div>
            </dl>
            <template v-if="!notice" #footer>
              <div class="pages">
                <span v-if="pending(job.state)">{{ paused ? 'Updates paused' : 'Updating automatically' }}</span>
                <UButton variant="outline" color="neutral" icon="i-lucide-refresh-cw" :disabled="busy || !!cooldown" @click="refresh()">Check again</UButton>
              </div>
            </template>
          </UCard>
        </template>
        <p v-else-if="busy" role="status">Loading…</p>
      </template>
    </main>
    <footer class="frame" :class="{ railed: session && section === 'server' }"><span>Keelstead</span>
      <ULink v-if="revision && source" :to="source" rel="noreferrer">Source · {{ revision.slice(0, 12) }}</ULink>
    </footer>
  </UApp>
</template>
