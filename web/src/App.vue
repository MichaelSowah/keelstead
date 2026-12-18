<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import BackupDialog from './BackupDialog.vue'
import mark from './mark.svg'
import { useConsole } from './console'
import { age, human, jobResult, statusLabel, pending, statusKind, typeIcon, typeName, utc, waitReasons } from './presentation'
import { stateIcons } from './icons'

const revision = import.meta.env.VITE_REVISION
const source = import.meta.env.VITE_SOURCE
const { backup, confirmBackup, session, canLogin, password, expires, login, logout, menu, refresh, notice, busy,
  page, site, job, cursors, cooldown, now, paused } = useConsole()
const { intent, issue, blocked, wait, sending, refreshed } = backup
const unconfirmed = computed(() => !!intent.value && !intent.value.jobId && !blocked.value)
</script>

<template>
  <UApp :toaster="null">
    <header class="bar">
      <component :is="session ? RouterLink : 'div'" class="brand" :to="session ? '/environments' : undefined">
        <img :src="mark" alt="Keelstead" width="32" height="32"><span aria-hidden="true">Keelstead</span>
      </component>
      <template v-if="session">
        <RouterLink class="nav" to="/environments"><UIcon name="i-lucide-layers" />Sites</RouterLink>
        <UPopover v-model:open="menu" :content="{ align: 'end', sideOffset: 10 }" :ui="{ content: 'rounded-xl' }">
          <button class="account" aria-label="Account">
            <UAvatar class="avatar" text="OP" color="primary" aria-hidden="true" />
            <span class="operator">Operator</span>
            <UIcon name="i-lucide-chevron-down" />
          </button>
          <template #content>
            <div class="profile">
              <strong>Operator</strong>
              <time :datetime="expires">Session expires at {{ utc(expires) }}</time>
              <UButton variant="ghost" icon="i-lucide-log-out" @click="logout">Sign out</UButton>
            </div>
          </template>
        </UPopover>
      </template>
    </header>
    <main class="frame" tabindex="-1" :class="{ entry: !session }">
      <section v-if="!session" class="card login">
        <div class="symbol"><UIcon name="i-lucide-lock-keyhole" /></div>
        <h1>Operator sign-in</h1>
        <p v-if="notice" class="alert" role="alert">{{ notice }}</p>
        <form v-if="canLogin" @submit.prevent="login">
          <label for="password">Password</label>
          <UInput id="password" v-model="password" type="password" autocomplete="current-password" required size="xl" />
          <UButton block type="submit" size="xl" :disabled="busy || !password || !!cooldown">Sign in<UIcon name="i-lucide-arrow-right" /></UButton>
        </form>
        <p v-else-if="busy" role="status">Checking session…</p>
        <UButton v-else block size="lg" :disabled="!!cooldown" @click="refresh()">Check session</UButton>
        <p v-if="cooldown">Try again in {{ cooldown }}s.</p>
      </section>
      <template v-else>
        <RouterLink v-if="$route.name !== 'sites'" to="/environments" class="back"><UIcon name="i-lucide-arrow-left" />Sites</RouterLink>
        <div v-if="notice" class="alert flexline" role="alert">
          <span>{{ notice }} {{ cooldown ? 'Try again in ' + cooldown + 's.' : '' }}</span>
          <UButton variant="outline" :disabled="busy || !!cooldown" @click="refresh()">Try again</UButton>
        </div>
        <template v-if="page">
          <div class="title"><h1>Sites</h1><span class="count">{{ page.items.length }} on this page</span></div>
          <div class="card">
            <table v-if="page.items.length" class="sites" aria-label="Sites">
              <thead><tr><th>Domain</th><th>Application</th><th>Live revision</th><th aria-label="Open"></th></tr></thead>
              <tbody><tr v-for="item in page.items" :key="item.id">
                <td><RouterLink class="domain" :to="'/environments/' + item.id">
                  <span class="symbol" :data-type="item.type"><UIcon :name="typeIcon(item.type)" /></span>{{ item.domain }}
                </RouterLink></td>
                <td>{{ typeName(item.type) }}</td>
                <td><span class="revision"><UIcon name="i-lucide-git-commit-horizontal" />r{{ item.revision }}</span></td>
                <td><UIcon name="i-lucide-chevron-right" /></td>
              </tr></tbody>
            </table>
            <p v-else class="empty">No sites on this page.</p>
            <div class="pages" v-if="page.nextCursor || cursors.length > 1">
              <UButton variant="outline" :disabled="busy || !!cooldown || cursors.length < 2" @click="refresh(cursors.slice(0,-1))">Previous</UButton>
              <span>Page {{ cursors.length }}</span>
              <UButton variant="outline" :disabled="busy || !!cooldown || !page.nextCursor" @click="refresh([...cursors, page.nextCursor])">Next</UButton>
            </div>
          </div>
        </template>
        <template v-else-if="site">
          <div class="title">
            <span class="symbol hero" :data-type="site.type"><UIcon :name="typeIcon(site.type)" /></span>
            <div><h1>{{ site.domain }}</h1><p>{{ typeName(site.type) }} · Live revision r{{ site.revision }}</p></div>
            <span class="status" :title="site.state" :data-state="statusKind(site.state)"><UIcon :name="stateIcons[statusKind(site.state)]" />{{ statusLabel(site.state) }}</span>
            <div class="backup-action" v-if="!blocked && !intent">
              <BackupDialog :site="site" :disabled="busy || !!cooldown || !!wait || !!notice" @confirm="confirmBackup" />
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
          <div class="tabs"><span aria-current="page">Overview</span></div>
          <div class="columns">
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
            <span class="symbol"><UIcon name="i-lucide-archive" /></span><h1>Backup job</h1>
            <span role="status" aria-atomic="true" class="status" :title="job.state" :data-state="statusKind(job.state)"><UIcon :name="stateIcons[statusKind(job.state)]" />{{ statusLabel(job.state) }}</span>
          </div>
          <p class="backup-note" v-if="issue" role="alert">{{ issue }}</p>
          <section class="card job">
            <h2>Job details</h2>
            <dl>
              <div><dt>Job ID</dt><dd class="identifier">{{ job.id }}</dd></div>
              <div><dt>Environment</dt><dd class="identifier"><RouterLink :to="'/environments/' + job.environmentId">{{ job.environmentId }}</RouterLink></dd></div>
              <div><dt>Requested revision</dt><dd>r{{ job.revision }}</dd></div>
              <div><dt>Result</dt><dd>{{ jobResult(job.state, job.resultCode) }}</dd></div>
              <div v-if="job.state === 'succeeded'"><dt>Last site backup</dt>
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
    <footer class="frame"><span>Keelstead</span>
      <a v-if="revision && source" :href="source" rel="noreferrer">Source · {{ revision.slice(0, 12) }}</a>
    </footer>
  </UApp>
</template>
