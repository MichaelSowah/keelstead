<script setup>
import WordPressPackages from '../dashboard/WordPressPackages.vue'
import WordPressUpdate from '../dashboard/WordPressUpdate.vue'
import { computed, ref, watch } from 'vue'
import { useDashboard } from '../dashboard/context.js'
import CommandResults from '../dashboard/CommandResults.vue'
import ActionResults from './ActionResults.vue'
import DeployUpdate from '../dashboard/DeployUpdate.vue'
import DatabaseDialog from '../dashboard/DatabaseDialog.vue'
import ReviewPassword from '../dashboard/ReviewPassword.vue'
import VariableEditor from '../dashboard/VariableEditor.vue'
import CreateSite from '../dashboard/CreateSite.vue'
import '../dashboard/styles/flow.css'

const { s, go } = useDashboard()
const flow = s.flow
const r = computed(() => flow.run)
const a = computed(() => flow.target)
const wp = computed(()=>a.value?.ops?.wordpress)
const sample = ref('')
watch(
  () => flow.run,
  () => {
    sample.value = ''
  }
)
function retry() {
  if (!sample.value.trim()) return
  sample.value = ''
  flow.retry()
}
</script>
<template>
  <DatabaseDialog v-if="flow.database" :model="flow.database" @close="flow.database = null">
    <template #password><ReviewPassword /></template>
  </DatabaseDialog>
  <VariableEditor v-if="flow.variable">
    <template #password><ReviewPassword /></template>
  </VariableEditor>
  <div class="guide" v-if="flow.page">
    <CreateSite :flow="flow" v-if="['new', 'configure'].includes(flow.page)">
      <template #notice>Design review only. Nothing is published.</template>
      <template #repositories>
        <div class="row flowHint wrap">
          GitHub samples
          <UButton
            v-for="repo in ['northline/shop', 'northline/customer-portal', 'northline/docs']"
            :key="repo"
            class="link"
            variant="link"
            @click="[0,2].includes(flow.form.type)?flow.form.repository=repo:flow.form.repo=repo"
          >
            {{ repo.split('/')[1] }}
          </UButton>
        </div>
      </template>
    </CreateSite>
    <div v-else-if="flow.page === 'progress'" class="flowNarrow">
      <UButton class="link backLink" variant="link" @click="go()"><Icon name="arrow-left" /> Sites</UButton>
      <CommandResults :result="r.task.commandResult" @backup="go('Backups',r.a)"/>
      <template v-if="r.status==='commands'">
       <h1>Deployment stopped</h1><p>Check the output before trying again. Commands run again from the first.</p>
       <UButton class="btn" variant="link" @click="r.creating?go():flow.openResult(r)">Return</UButton>
      </template>
      <template v-else-if="r.status === 'missing'">
        <h1>The update didn’t go online</h1>
        <p>No traffic was switched.</p>
        <form class="card" @submit.prevent="retry">
          <h2 class="row"><Icon name="triangle-alert" /> The new version needs STRIPE_KEY</h2>
          <p>The private check stopped because the payment key was missing. Add a sample value to try again.</p>
          <label
            >STRIPE_KEY<UInput
              class="controlField"
              variant="none"
              v-model="sample"
              autocomplete="new-password"
              type="password"
              placeholder="Sample value only"
          /></label>
          <div class="row wrap flowButtons">
            <UButton variant="link" class="primary" type="submit" :disabled="!sample.trim()"
              >Save and try again</UButton
            >
            <UButton variant="link" class="btn" @click="flow.openResult(r)">Keep current version</UButton>
          </div>
        </form>
      </template>
      <template v-else-if="r.status === 'migration'">
        <h1>MySQL migration stopped</h1>
        <p>No traffic was switched. MySQL may have kept some table changes. Check the database before deploying again.</p>
        <p>Verified backup <strong>#{{ r.backupID }}</strong> is available in Backups.</p>
        <UButton class="btn" variant="link" @click="flow.openResult(r)">Return to overview</UButton>
      </template>
      <template v-else-if="r.status === 'health'">
        <h1>The private health check failed</h1>
        <p>No traffic was switched.</p>
        <div class="row wrap flowButtons">
          <UButton class="primary" variant="link" @click="flow.retry()">Try again</UButton>
          <UButton class="btn" variant="link" @click="flow.openResult(r)">Keep current version</UButton>
        </div>
      </template>
      <template v-else-if="r.status === 'changed'">
        <h1>The site changed during the update</h1>
        <p>No version was switched. Check the site before trying again.</p>
        <UButton class="btn" variant="link" @click="flow.openResult(r)">Return to overview</UButton>
      </template>
      <template v-else>
        <h1>{{ r.status === 'done' ? 'Ready' : r.creating ? 'Creating' : 'Updating' }} {{ r.a.name }}</h1>
        <p>
          {{
            r.creating
              ? 'You can return to Sites while we finish setting things up.'
              : 'The current version stays in place until all checks pass.'
          }}
        </p>
        <section class="card flowSteps">
          <div
            class="flowTrack"
            role="progressbar"
            aria-label="Deployment progress"
            :aria-valuenow="r.step"
            :aria-valuemax="r.steps.length"
          >
            <div :style="{ width: ((r.step + 0.4) / r.steps.length) * 100 + '%' }"></div>
          </div>
          <ol aria-live="polite">
            <li v-for="([label], i) in r.steps" :key="label" :class="{ complete: i < r.step, current: i === r.step }">
              <Icon
                :name="i < r.step ? 'circle-check' : i === r.step ? 'loader' : 'circle'"
                :class="{ spin: i === r.step }"
                :size="19"
              />
              {{ label }} <small>{{ i < r.step ? 'Done' : i === r.step ? 'Working…' : '' }}</small>
            </li>
          </ol>
          <details>
            <summary>Technical details</summary>
            <code v-for="[label, detail] in r.steps.slice(0, r.step + 1)" :key="label">{{ detail }}</code>
          </details>
        </section>
        <UButton v-if="r.status === 'done'" class="primary" variant="link" @click="flow.openResult(r)"
          >Open overview</UButton
        >
      </template>
    </div>
    <WordPressPackages v-else-if="flow.page==='packages'" :model="wp" :group="wp.group" :version="a.wp.version" :php="a.version" :staging="!!(a.staging || a.stagingOf)"
      @back="wp.back()" @search="wp.search($event)" @choose="wp.choose($event)" @upload="wp.upload($event)"/>
    <WordPressUpdate v-else-if="flow.page==='wp-update'" :model="wp" :site="a"
      @back="wp.back()" @apply="wp.action('apply')" @stage="wp.stage()" @remove="wp.remove($event)" @activate="(...args)=>wp.activate(...args)"/>
    <DeployUpdate v-else-if="flow.page === 'update'" :key="a.id">
      <template #password><ReviewPassword /></template>
    </DeployUpdate>
    <div v-else-if="flow.page === 'visit'" class="flowNarrow">
      <UButton class="link backLink" variant="link" @click="go('Overview', a)"
        ><Icon name="arrow-left" /> Overview</UButton
      >
      <div class="card flowVisit">
        <div class="row"><Icon :name="a.privatePreview ? 'lock-keyhole' : 'globe'" />{{ a.name }}</div>
        <h1>{{ flow.admin ? 'wp-admin' : a.releases[0].title }}</h1>
        <p>{{ a.kind }} · r{{ a.rev }} · {{ a.privatePreview ? 'Private preview' : 'Online' }}</p>
        <small>Sample page for design review. No external site was opened.</small>
      </div>
    </div>
  </div>
  <ActionResults v-else-if="s.area === 'sites'" />
</template>
