<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import SitesList from './SitesList.vue'
import JobsList from './JobsList.vue'
import WorkspaceDialog from './WorkspaceDialog.vue'
import { mode, modes } from './display'
import type { Summary } from './api'
import BackupDialog from './BackupDialog.vue'
import mark from './mark.svg'
import { useConsole } from './console'
import { age, human, jobResult, jobTarget, jobName, serverSections, sourceName, statusLabel, pending, statusKind, typeIcon, typeName, utc, waitReasons } from './presentation'
import { jobIcons, stateIcons } from './icons'

const revision = import.meta.env.VITE_REVISION
const source = import.meta.env.VITE_SOURCE
const { backup, confirmBackup, session, canLogin, password, expires, login, logout, menu, refresh, notice, busy,
  page, site, lookupFailure, job, jobs, view, chooseView, moreJobs, cursors, cooldown, now, paused } = useConsole()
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
      <RouterLink class="brand" to="/environments">
        <img :src="mark" alt="Keelstead" width="28" height="28"><span aria-hidden="true">Keelstead</span>
      </RouterLink>
      <RouterLink class="nav" to="/environments" :class="{ current: section === 'sites' }" :aria-current="section === 'sites' ? 'page' : undefined">
        <UIcon name="i-lucide-layers" />Sites</RouterLink>
      <RouterLink class="nav" to="/server/activity" :class="{ current: section === 'server' }" :aria-current="section === 'server' ? 'page' : undefined">
        <UIcon name="i-lucide-server" />Server</RouterLink>
      <UPopover :content="{ align: 'start', sideOffset: 8 }">
        <button class="sections" aria-label="Server sections"><UIcon name="i-lucide-chevron-down" /></button>
        <template #content>
          <div class="actions">
            <RouterLink v-for="entry in serverSections" :key="entry.path" :to="entry.path"><UIcon :name="entry.icon" />{{ entry.name }}</RouterLink>
          </div>
        </template>
      </UPopover>
      <button class="command" aria-label="Search Keelstead" @click="workspace = 'Search Keelstead'">
        <UIcon name="i-lucide-search" /><span>Search…</span><kbd>⌘ K</kbd>
      </button>
      <button class="help" title="Quick guide" aria-label="Quick guide" @click="workspace = 'Quick guide'">
        <UIcon name="i-lucide-circle-help" />
      </button>
      <UPopover v-model:open="menu" :content="{ align: 'end', sideOffset: 10 }" :ui="{ content: 'rounded-xl' }">
        <button class="account" aria-label="Account">
          <UAvatar class="avatar" text="OP" color="primary" aria-hidden="true" />
        </button>
        <template #content>
          <div class="profile">
            <strong>Operator</strong>
            <time :datetime="expires">Session expires at {{ utc(expires) }}</time>
            <div class="appearance">
              <p>Appearance</p>
              <div class="segmented" role="group" aria-label="Appearance">
                <button v-for="choice in modes" :key="choice" :aria-pressed="mode === choice" @click="mode = choice">
                  <UIcon :name="choice === 'System' ? 'i-lucide-monitor' : choice === 'Light' ? 'i-lucide-sun' : 'i-lucide-moon'" />
                  {{ choice }}
                </button>
              </div>
            </div>
            <UButton variant="ghost" icon="i-lucide-log-out" @click="logout">Sign out</UButton>
          </div>
        </template>
      </UPopover>
    </header>
    <WorkspaceDialog v-if="session && workspace" :kind="workspace" :site="site" :page="page" :cursors="cursors"
      :cooldown="cooldown" @close="workspace = undefined" @failure="lookupFailure" />
    <aside v-if="session && section === 'server'" class="rail" aria-label="Server navigation">
      <template v-for="(entry, i) in serverSections" :key="entry.path">
        <h4 v-if="!i || serverSections[i - 1].group !== entry.group">{{ entry.group }}</h4>
        <RouterLink class="item" :to="entry.path" :aria-current="$route.path === entry.path || $route.name === 'job' && entry.name === 'Activity' ? 'page' : undefined">
          <UIcon :name="entry.icon" />{{ entry.name }}</RouterLink>
      </template>
    </aside>
    <main class="frame" tabindex="-1" :class="{ entry: !session, railed: session && section === 'server' }">
      <div v-if="!session" class="auth">
        <div class="brand"><img :src="mark" alt="" width="33" height="33">Keelstead</div>
        <section class="card login">
          <h1>Sign in</h1>
          <p>Operator access</p>
          <p v-if="notice" class="alert" role="alert">{{ notice }}</p>
          <form v-if="canLogin" @submit.prevent="login">
            <label for="password">Password</label>
            <div class="secret">
              <UInput id="password" v-model="password" :type="reveal ? 'text' : 'password'" autocomplete="current-password"
                required size="xl" :spellcheck="false" autocapitalize="none" />
              <button type="button" class="more" aria-controls="password" :aria-label="reveal ? 'Hide password' : 'Show password'" @click="reveal = !reveal">
                <UIcon :name="reveal ? 'i-lucide-eye-off' : 'i-lucide-eye'" />
              </button>
            </div>
            <UButton block type="submit" size="xl" :disabled="busy || !password || !!cooldown">Sign in<UIcon name="i-lucide-arrow-right" /></UButton>
          </form>
          <p v-else-if="busy" role="status">Checking session…</p>
          <UButton v-else block size="lg" icon="i-lucide-refresh-cw" :disabled="!!cooldown" @click="refresh()">Check session</UButton>
          <p v-if="cooldown">Try again in {{ cooldown }}s.</p>
        </section>
      </div>
      <template v-else>
        <div class="crumbs" v-if="$route.name !== 'sites' && $route.name !== 'activity'">
          <RouterLink v-if="$route.name === 'job'" to="/server/activity" class="back"><UIcon name="i-lucide-arrow-left" />Server activity</RouterLink>
          <RouterLink v-else to="/environments" class="back"><UIcon name="i-lucide-arrow-left" />Sites</RouterLink>
          <button v-if="site" class="back" @click="workspace = 'Switch site'">Switch site<UIcon name="i-lucide-chevrons-up-down" /></button>
        </div>
        <div v-if="notice" class="alert flexline" role="alert">
          <span>{{ notice }} {{ cooldown ? 'Try again in ' + cooldown + 's.' : '' }}</span>
          <UButton variant="outline" :disabled="busy || !!cooldown" @click="refresh()">Try again</UButton>
        </div>
        <SitesList v-if="page" :page="page" :number="cursors.length" :disabled="busy || !!cooldown"
          @failure="lookupFailure" @backup="review" @previous="refresh(cursors.slice(0,-1))"
          @next="refresh([...cursors, page.nextCursor])" />
        <JobsList v-else-if="jobs" :jobs="jobs" :view="view" :now="now" :disabled="busy || !!cooldown" @view="chooseView" @more="moreJobs" />
        <template v-else-if="site">
          <div class="title">
            <span class="symbol hero" :data-type="site.type"><UIcon :name="typeIcon(site.type)" /></span>
            <div><h1>{{ site.domain }}</h1><p>{{ typeName(site.type) }} · Live revision r{{ site.revision }}</p></div>
            <span class="status" :title="site.state" :data-state="statusKind(site.state)"><UIcon :name="stateIcons[statusKind(site.state)]" />{{ statusLabel(site.state) }}</span>
            <div class="backup-action" v-if="!blocked && !intent">
              <BackupDialog :key="site.id" :site="site" :initially-open="requested === site.id" :disabled="busy || !!cooldown || !!wait || !!notice" @confirm="confirmBackup" />
            </div>
          </div>
          <div v-if="sending" role="status" class="backup-note">Submitting backup request…</div>
          <div v-else-if="issue || intent || wait" class="backup-note flexline">
            <div :role="issue || wait || unconfirmed ? 'alert' : 'status'">
              <span v-if="issue">{{ issue }}</span>
              <span v-if="wait"> Try again in {{ wait }}s.</span>
              <p v-if="intent && !blocked">{{ intent.jobId ? 'Backup in progress or awaiting review' : 'Unconfirmed backup' }} · r{{ intent.revision }}</p>
              <p v-if="unconfirmed">We couldn’t confirm whether the server received this request. Retrying the same request won’t start a second backup.</p>
            </div>
            <UButton v-if="blocked" color="neutral" variant="outline" @click="backup.discard(site.id)">I checked history</UButton>
            <RouterLink v-else-if="intent?.jobId" :to="'/jobs/' + intent.jobId">View job</RouterLink>
            <BackupDialog v-else-if="intent" :site="site" :retry="intent" :disabled="busy || !!cooldown || !!wait || !!notice" @confirm="confirmBackup" />
          </div>
          <nav class="tabs" aria-label="Site sections">
            <RouterLink :to="route.path" :aria-current="backups ? 'false' : 'page'" :class="{ chosen: !backups }">Overview</RouterLink>
            <RouterLink :to="route.path + '#backups'" :aria-current="backups ? 'page' : 'false'" :class="{ chosen: backups }">Backups</RouterLink>
          </nav>
          <section v-if="backups" class="card">
            <h2>Site backups</h2>
            <dl>
              <div><dt>Last retained backup</dt><dd>{{ age(site.lastBackupAt, now) }}
                <time v-if="site.lastBackupAt" :datetime="site.lastBackupAt">{{ utc(site.lastBackupAt) }}</time>
                <small>Archive verification is separate.</small>
              </dd></div>
              <div><dt>Live revision</dt><dd>r{{ site.revision }}</dd></div>
              <div><dt>Environment ID</dt><dd class="identifier">{{ site.id }}</dd></div>
            </dl>
            <div class="pages">
              <UButton variant="outline" icon="i-lucide-refresh-cw" :disabled="busy || !!cooldown" @click="refresh()">Check again</UButton>
            </div>
          </section>
          <div v-else class="columns">
            <section class="card">
              <h2>Site details</h2>
              <dl>
                <div><dt>Environment ID</dt><dd class="identifier">{{ site.id }}</dd></div>
                <div><dt>Application</dt><dd>{{ typeName(site.type) }}</dd></div>
                <div><dt>Live revision</dt><dd>r{{ site.revision }}</dd></div>
                <div><dt>Scheduler</dt><dd>{{ human(site.schedulerState) }}</dd></div>
                <div><dt>Last site backup</dt><dd>{{ age(site.lastBackupAt, now) }}<time v-if="site.lastBackupAt" :datetime="site.lastBackupAt">{{ utc(site.lastBackupAt) }}</time></dd></div>
              </dl>
            </section>
            <section class="card">
              <h2>Worker groups</h2>
              <table v-if="site.workers.length" aria-label="Worker groups">
                <thead><tr><th>Group</th><th>Desired</th><th>Running</th></tr></thead>
                <tbody><tr v-for="group in site.workers" :key="group.group" :class="{ shortfall: group.running < group.desired }">
                  <td>{{ group.group }}</td><td>{{ group.desired }}</td><td>{{ group.running }}
                    <small v-if="group.running < group.desired">{{ group.desired - group.running }} below target</small>
                  </td>
                </tr></tbody>
              </table>
              <p v-else class="empty">No worker groups configured.</p>
            </section>
          </div>
        </template>
        <template v-else-if="job">
          <div class="title">
            <span class="symbol"><UIcon :name="job.operation === 'backup' ? jobIcons.backup : jobIcons.other" /></span>
            <h1>{{ jobName(job) }}</h1>
            <span role="status" aria-atomic="true" class="status" :title="job.state" :data-state="statusKind(job.state)"><UIcon :name="stateIcons[statusKind(job.state)]" />{{ statusLabel(job.state) }}</span>
          </div>
          <p class="backup-note" v-if="issue" role="alert">{{ issue }}</p>
          <section class="card job">
            <h2>Job details</h2>
            <dl>
              <div><dt>Job ID</dt><dd class="identifier">{{ job.id }}</dd></div>
              <div><dt>Site</dt><dd>
                <RouterLink v-if="job.siteActive" :to="'/environments/' + job.environmentId">{{ job.domain }}</RouterLink>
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
            <div v-if="!notice" class="pages">
              <span v-if="pending(job.state)">{{ paused ? 'Updates paused' : 'Updating automatically' }}</span>
              <UButton variant="outline" icon="i-lucide-refresh-cw" :disabled="busy || !!cooldown" @click="refresh()">Check again</UButton>
            </div>
          </section>
        </template>
        <p v-else-if="busy" role="status">Loading…</p>
      </template>
    </main>
    <footer class="frame" :class="{ railed: session && section === 'server' }"><span>Keelstead</span>
      <a v-if="revision && source" :href="source" rel="noreferrer">Source · {{ revision.slice(0, 12) }}</a>
    </footer>
  </UApp>
</template>
