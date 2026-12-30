<script>
import { useDashboard } from './context.js'
import { databaseBlock } from './database.js'
import { backupsNeedAttention, iconTabs, siteSwitch, tabTarget } from './sitePages.js'
import SectionTabs from './SectionTabs.vue'
export default {
  components: { SectionTabs },
  setup: useDashboard,
  data: () => ({ iconTabs }),
  computed: {
    currentTab() {
      return this.curr.type===2 && this.s.page==='Files & SSH'?'Files':this.s.page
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
      return databaseBlock(curr) || (curr.capture && !curr.capture.done ? 'A backup is running.' : s.error?.site === curr.id ? 'Review the last backup first.' : '')
    }
  },
  methods: { tabTarget }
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
          <p>{{ curr.kind }} {{ (curr.php || curr.type === 0 || curr.type===5 && curr.project) ? curr.version : '' }} · {{ curr.registered ? 'Not deployed yet' : (curr.privatePreview ? 'Preview r' : 'Live revision r') + curr.rev }}</p>
        </div>
      </div>
    </div>
    <slot v-if="!unread" name="actions">
      <div class="row">
        <UButton variant="link" color="neutral" class="btn" v-if="s.live && s.page === 'Overview' && curr.rev > 0" @click="rollback(curr)">Roll back</UButton>
        <UButton variant="link" color="neutral" class="btn" v-if="s.page === 'Overview'" v-bind="off('deploy')" :title="s.live && curr.type===2 && !curr.project?'Not connected yet':off('deploy').title" @click="deploy(curr)">
          <Icon name="rocket" />
          Deploy{{s.live && curr.type===2 && !curr.project?' · Not connected yet':''}}
        </UButton>
      </div>
    </slot>
  </div>
  <SectionTabs label="Site" :items="tabs" :icons="iconTabs" :notes="notes" :current="currentTab" @change="go($event==='Files'?'Files & SSH':$event, tabTarget(curr, s.page))" />
  <div v-if="s.page !== 'Overview'" class="sectionLead between wrap">
    <div>
      <h2>{{ currentTab }}</h2>
      <p v-if="currentTab==='Files'">Browse the published files.</p>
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
