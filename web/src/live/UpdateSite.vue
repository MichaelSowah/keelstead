<script setup>
// The approved Deploy update form and its progress page, on the server's own
// stages. Closing the page leaves the job running.
import { computed, watch } from 'vue'
import { useDashboard } from '../../dashboard/context.js'
import DeployUpdate from '../../dashboard/DeployUpdate.vue'
import { releaseDigest } from '../update'
import CommandResults from '../../dashboard/CommandResults.vue'
import OperatorPassword from './OperatorPassword.vue'
import '../../dashboard/styles/flow.css'

const { curr, s, go } = useDashboard()
const flow = computed(() => s.update)
const v = computed(() => flow.value.view)
// Show what a typed tag means. Only this site's own repository is looked up.
watch(() => flow.value.plan && releaseDigest(flow.value.plan.source, flow.value.plan.repository).image, (image) => flow.value.image.type(image), { immediate: true })
// The text above already has the sentence of the server about a push.
const commands = computed(() => {
  const x = v.value?.commands
  return x?.push?.message && v.value.text.startsWith(x.push.message) ? { ...x, push: { ...x.push, message: '' } } : x
})
const labels = { continue: 'Continue', keep: 'Keep current version', again: 'Try again', job: 'View job' }
const label = (action) => labels[action] || (v.value.actions.includes('again') ? 'Keep current version' : 'Return to ' + flow.value.origin)
const icons = { done: 'circle-check', running: 'loader', failed: 'circle-alert', unknown: 'circle-question-mark' }
</script>
<template>
  <div class="guide">
    <DeployUpdate v-if="!flow.job && flow.plan" :key="flow.plan.a.id" :flow="flow">
      <template #password><OperatorPassword v-if="!flow.plan.retry" v-model="flow.plan.password" /></template>
    </DeployUpdate>
    <div v-else class="flowNarrow">
      <UButton v-if="curr" class="link backLink" variant="link" @click="go(flow.origin, curr)">
        <Icon name="arrow-left" /> {{ curr.name }}
      </UButton>
      <p v-if="!v && !flow.problem" role="status">Loading…</p>
      <template v-if="v">
        <h1>{{ v.title }}</h1>
        <p role="status">{{ v.text }}</p>
        <section v-if="v.steps.length" class="card flowSteps">
          <div class="flowTrack" role="progressbar" aria-label="Deployment progress" :aria-valuenow="v.done" :aria-valuemax="v.steps.length">
            <div :style="{ width: ((v.done + (v.kind === 'working' ? 0.4 : 0)) / v.steps.length) * 100 + '%' }"></div>
          </div>
          <ol aria-live="polite">
            <li v-for="step in v.steps" :key="step.id" :class="{ complete: step.state === 'done', current: step.state === 'running' }">
              <Icon :name="icons[step.state] || 'circle'" :class="{ spin: step.state === 'running', red: step.state === 'failed' }" :size="19" />
              {{ step.label }} <small>{{ step.note }}</small>
            </li>
          </ol>
          <details>
            <summary>Technical details</summary>
            <code>Job {{ v.job }}</code>
            <code v-if="v.code">Result {{ v.code }}</code>
          </details>
        </section>
        <CommandResults v-if="commands" class="card pad" :result="commands" :ci="!!s.ci" @switch="s.ci.open(curr, true)" @migration="go('Deployments', curr, 'Migrations')" @backup="go('Backups', curr)" />
        <div v-if="v.actions.length" class="row wrap flowButtons">
          <UButton v-for="(action, i) in v.actions" :key="action" :class="i ? 'btn' : 'primary'" variant="link" :disabled="flow.busy" @click="flow.choose(action)">
            {{ label(action) }}
          </UButton>
        </div>
      </template>
      <p v-if="flow.problem" class="red" role="alert">{{ flow.problem }}</p>
    </div>
  </div>
</template>
