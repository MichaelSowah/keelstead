<script setup>
import { computed } from 'vue'
import ActionResults from './ActionResults.vue'
import { changes } from './flow.js'
import { useDashboard } from '../dashboard/context.js'
defineProps({ overview: Boolean })
const { curr, s, deploy, rollback } = useDashboard()
const flow = s.flow
const update = computed(() => curr.value.sourceKind === 'git' && !curr.value.updated && !curr.value.stopped)
const pending = computed(() => flow.pending(curr.value))
const rollbackReason = computed(() => flow.rollbackReason(curr.value))
</script>
<template>
  <template v-if="overview">
    <div v-if="!pending && (update || curr.privatePreview)" class="flowBanner card">
      <Icon :name="curr.privatePreview ? 'lock-keyhole' : 'git-branch'" :size="19" />
      <div>
        <strong>{{
          curr.privatePreview ? 'Only you can open this site' : '2 changes ready to deploy'
        }}</strong>
        <p>
          {{
            curr.privatePreview
              ? 'Check the private preview before you put it online.'
              : curr.repo.Repository + ' · ' + curr.repo.Branch + ' · ' + changes(curr)[0]
          }}
        </p>
      </div>
      <UButton
        v-if="curr.privatePreview"
        class="btn"
        variant="link"
        :disabled="curr.stopped"
        @click="flow.visit(curr)"
        >Open preview</UButton
      >
      <UButton v-else class="btn" variant="link" :disabled="s.rights.readOnly" :title="s.rights.readOnly?'Your role cannot do this.':undefined" @click="deploy(curr)"
        >Review update <Icon name="arrow-right"
      /></UButton>
    </div>
  </template>
  <template v-else>
    <div class="row wrap flowActions">
      <UButton
        v-if="s.page === 'Overview' && curr.releases.length > 1"
        variant="link"
        class="btn"
        :disabled="s.rights.readOnly || !!rollbackReason"
        :title="s.rights.readOnly?'Your role cannot do this.':rollbackReason || undefined"
        :aria-description="rollbackReason || undefined"
        @click="rollback(curr)"
        >Roll back</UButton
      >
      <UButton
        v-if="s.page === 'Overview'"
        variant="link"
        class="btn"
        :disabled="s.rights.readOnly || !!pending" :title="s.rights.readOnly?'Your role cannot do this.':undefined"
        @click="deploy(curr)"
        ><Icon name="rocket" /> Deploy</UButton
      >
      <UButton
        v-if="s.page === 'Overview' && !curr.stopped"
        variant="link"
        class="primary"
        :disabled="curr.privatePreview&&!s.rights.manage"
        @click="curr.privatePreview ? flow.publish(curr) : flow.visit(curr)"
      >
        <Icon :name="curr.privatePreview ? 'globe' : 'arrow-up-right'" />{{
          curr.privatePreview ? 'Put online' : 'Visit site'
        }}
      </UButton>
      <template v-if="s.page==='Overview' && curr.wp && !curr.wp.project && !curr.stopped">
        <UButton variant="link" class="btn" :disabled="!s.rights.manage" @click="flow.visit(curr,true)">Open wp-admin</UButton>
        <UButton variant="link" class="btn" :disabled="!s.rights.manage" @click="flow.visit(curr,true)">Log in to WordPress</UButton>
      </template>
    </div>
    <ActionResults />
  </template>
</template>
