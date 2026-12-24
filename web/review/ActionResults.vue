<script setup>
import { computed, ref, watch } from 'vue'
import { useDashboard } from '../dashboard/context.js'
const { curr, s, note } = useDashboard()
const flow = s.flow
const key = computed(() => (curr.value?.id || 0) + '/' + s.page)
const runs = computed(() => flow.runs.filter((r) => !curr.value || r.a.id === curr.value.id))
// If an edit was made low on a long page, also show the result in the viewport.
const resultBar = ref(null)
watch(
  () => flow.results[key.value],
  (text) => {
    if (text && resultBar.value?.getBoundingClientRect().bottom < 60) note(text)
  },
  { flush: 'post' }
)
</script>
<template>
  <div v-if="runs.length || flow.results[key]" class="reviewResults">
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
        <p v-if="curr && curr.releases.length > 1 && ['Overview', 'Deployments'].includes(s.page) && r.status !== 'done'">
          {{ flow.rollbackReason(curr) }}
        </p>
      </div>
      <UButton variant="link" class="link" @click="r.status === 'done' ? flow.openResult(r) : flow.progress(r)">
        {{ r.status === 'running' ? 'View progress' : r.status === 'done' ? 'Open result' : 'Review problem' }}
      </UButton>
    </div>
    <div v-if="flow.results[key]" class="reviewResult" ref="resultBar" role="status">
      <Icon :name="flow.results[key].endsWith('…') ? 'loader' : 'info'" :size="17" />
      <span>{{ flow.results[key] }}</span>
      <UButton variant="link" class="ic" aria-label="Dismiss result" @click="delete flow.results[key]"
        ><Icon name="x" :size="15"
      /></UButton>
    </div>
  </div>
  <Teleport v-if="curr?.container && s.page === 'Settings'" defer to="#environment">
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
