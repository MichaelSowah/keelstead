<script>
import { useDashboard } from './context.js'
import { databaseBlock } from './database.js'
import { backupsNeedAttention, iconTabs, siteSwitch, tabTarget } from './sitePages.js'
import SectionTabs from './SectionTabs.vue'
import { staticShort } from './staticSite.js'
export default {
  components: { SectionTabs },
  setup: useDashboard,
  data: () => ({ iconTabs }),
  computed: {
    runtimeVersion() {
      const { type, project, version, php } = this.curr
      if (type === 1 && project) return version || '—'
      return php || type === 0 || ([5,6].includes(type) && project) ? version : ''
    },
    sides() {
      return siteSwitch(this.curr, this.s.page)
    },
    notes() {
      const site = this.curr
      if (this.unread || !backupsNeedAttention(site)) return {}
      return { Backups: site.backupFailed ? 'The last backup failed' : 'No backup yet' }
    },
    // Why a backup cannot start now.
    waits() {
      const { curr, s } = this
      if(s.rights?.readOnly)return 'Your role cannot do this.'
      return databaseBlock(curr) || (curr.capture && !curr.capture.done ? 'A backup is running.' : s.error?.site === curr.id ? 'Review the last backup first.' : '')
    }
  },
  methods: { tabTarget, staticShort }
}
</script>
<template>
  <div class="siteBack">
    <UButton variant="link" color="neutral" class="link backLink" @click="go()">
      <Icon name="arrow-left" :size="15" />
      Sites
    </UButton>
    <UButton variant="link" color="neutral" class="crumb switchSite" @click="utility('switch')">
      Switch site
      <Icon name="chevrons-up-down" :size="14" />
    </UButton>
  </div>
  <div class="between siteTitle wrap">
    <div class="row">
      <Mark :site="curr" />
      <div>
        <div class="row wrap">
          <h1>{{ curr.name }}</h1>
          <span class="badge" :class="{ warn: health(curr), neutral: curr.stopped || curr.registered }">
            <i class="dot"></i>
            {{ statusText(curr) }}
          </span>
        </div>
        <div class="row wrap siteFacts">
          <div class="siteSwitch" role="group" aria-label="Environment of this site">
            <UButton
              variant="link" color="neutral" :aria-pressed="!sides.staging" :disabled="!sides.production"
              :title="sides.production ? undefined : 'This copy has no production site.'"
              @click="go(...sides.production)"
            >Production</UButton>
            <UButton variant="link" color="neutral" :aria-pressed="sides.staging" @click="go(...sides.copy)">Staging</UButton>
          </div>
          <p>{{ curr.kind }} {{ runtimeVersion }} · {{ curr.registered ? 'Not deployed yet' : (curr.privatePreview ? 'Preview r' : 'Live revision r') + curr.rev }}</p>
        </div>
      </div>
    </div>
    <slot v-if="!unread" name="actions">
      <div class="row">
        <UButton variant="link" color="neutral" class="btn" v-if="s.live && s.page === 'Overview' && curr.rev > 0" @click="rollback(curr)">Roll back</UButton>
        <UButton variant="link" color="neutral" class="btn" v-if="s.page === 'Overview'" v-bind="off('deploy')"  @click="deploy(curr)">
          <Icon name="rocket" />
          Deploy{{s.live ? staticShort(curr) : ''}}
        </UButton>
      </div>
    </slot>
  </div>
  <p v-if="s.rights?.readOnly&&!s.rights.hiddenTabs.includes(s.page)" class="banner">Your role cannot do this.</p>
  <SectionTabs label="Site" :items="tabs" :icons="iconTabs" :notes="notes" :current="s.page" @change="go($event, tabTarget(curr, s.page))" />
  <div v-if="s.page !== 'Overview'" class="sectionLead between wrap">
    <div>
      <h2>{{ s.page }}</h2>
      <p v-if="curr.type===2 && s.page==='Files & SSH'">{{ curr.staging ? 'Browse the files of this copy. Change them on the production site, then choose Try in staging.' : 'Browse and edit the files of this site, here or with SFTP. Visitors see a change after you publish it.' }}</p>
      <p v-else-if="description">{{ description }}</p>
    </div>
    <UButton
      v-if="s.page === 'Backups' && !unread" variant="link" color="neutral" class="primary"
      :disabled="!!waits" :title="waits || undefined" @click="backup(curr)"
    >
      <Icon name="cloud-upload" /> {{ curr.capture && !curr.capture.done ? 'Backup in progress' : 'Back up' }}
    </UButton>
  </div>
</template>
