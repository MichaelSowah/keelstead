<script setup>
// The approved site buttons, with the running change and its result below.
import DatabaseNotice from '../../dashboard/DatabaseNotice.vue'
import { unfinishedDatabase } from '../../dashboard/database.js'
import SiteResult from '../../dashboard/SiteResult.vue'
import { computed } from 'vue'
import WordPressLogin from './WordPressLogin.vue'
import { useDashboard } from '../../dashboard/context.js'
import { denied } from '../../dashboard/team.js'
import '../../dashboard/styles/flow.css'

const { curr, s, deploy, rollback, off, openSite, openAdmin, openLogin, publishSite } = useDashboard()
const result = computed(() => s.update.results[curr.value.id])
const working = computed(() => result.value?.kind === 'working')
const reason = computed(() => (working.value ? 'Wait for the running change to finish.' : undefined))
const look = computed(() => !!s.rights?.readOnly)
const manage = computed(() => s.rights?.manage !== false)
const preview = computed(() => !!(curr.value?.staging || curr.value?.privateRecovery))
</script>
<template>
  <div class="row wrap flowActions">
    <template v-if="s.page === 'Overview'">
      <UButton v-if="curr.rev > 0" variant="link" color="neutral" class="btn" :disabled="working || look" :title="look ? denied : reason" @click="rollback(curr)">Roll back</UButton>
      <UButton variant="link" color="neutral" :class="curr.stopped || curr.registered ? 'primary' : 'btn'" v-bind="off('deploy')"
        :disabled="working || off('deploy').disabled" :title="look ? denied : reason" @click="deploy(curr)"><Icon name="rocket" /> Deploy</UButton>
      <UButton v-if="curr.privatePreview && !curr.registered" variant="link" color="neutral" class="primary"
        :disabled="working || curr.stopped || !manage" :title="!manage ? denied : reason || (curr.stopped ? 'Start the site first.' : undefined)" @click="publishSite(curr)">
        <Icon name="globe" /> Put online
      </UButton>
      <UButton v-else-if="!curr.stopped && !curr.registered" variant="link" color="neutral" class="primary"
        :disabled="preview && look" :title="preview && look ? denied : undefined" @click="openSite(curr)">
        <Icon name="arrow-up-right" /> {{ preview ? 'Open preview' : 'Visit site' }}
      </UButton>
      <template v-if="curr.wp && !curr.wp.project">
        <UButton class="btn" variant="link" :disabled="curr.stopped || !curr.rev || !manage" :title="manage ? undefined : denied" @click="openAdmin(curr)">Open wp-admin</UButton>
        <WordPressLogin :key="curr.id" :site="curr" :model="curr.ops?.wordpress" :disabled="working || curr.stopped || !curr.rev || !manage" :reason="manage ? reason : denied" @login="openLogin(curr, $event)" />
      </template>
    </template>
  </div>
  <div v-if="unfinishedDatabase(curr)" class="reviewResults"><DatabaseNotice /></div>
  <SiteResult />
</template>
