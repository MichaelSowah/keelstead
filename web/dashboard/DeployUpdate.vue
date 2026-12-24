<script setup>
import { useDashboard } from './context.js'
import { versions } from './data.js'
import FlowSelect from './FlowSelect.vue'
import ReviewPassword from './ReviewPassword.vue'
const { s, go, clone } = useDashboard()
const flow = s.flow
const plan = flow.plan
const a = plan.a
function stage() {
  clone(a, null, plan.source + ' · ' + plan.title, plan.migration)
}
</script>
<template>
  <div class="flowNarrow">
    <UButton
      class="link backLink"
      variant="link"
      @click="go(plan.origin === 'Deployments' ? 'Deployments' : 'Overview', a)"
    >
      <Icon name="arrow-left" /> {{ a.name }}
    </UButton>
    <h1>Deploy update</h1>
    <p v-if="a.stopped">After private checks pass, the new release will start this site again.</p>
    <p v-else>
      We’ll test this version privately before switching
      {{ a.privatePreview ? 'the preview' : 'visitors' }} to it.
    </p>
    <form class="card" @submit.prevent="flow.deploy()" @input="plan.error = ''">
      <template v-if="plan.kind === 'git'">
        <h2 class="row"><Icon name="git-branch" />{{ plan.source }} · {{ a.repo.Branch }}</h2>
        <ul class="flowCommits">
          <li v-for="(change, i) in plan.changes" :key="change">
            <Icon name="git-commit-horizontal" /> {{ change }}
            <small>{{ i ? '1 hr ago' : '20 min ago' }}</small>
          </li>
        </ul>
      </template>
      <template v-else>
        <h2>New release</h2>
        <label>Release label<UInput variant="none" class="controlField" v-model="plan.title" /></label>
        <label v-if="plan.kind === 'files'" class="flowUpload">
          <Icon name="cloud-upload" :size="25" />
          <strong>{{ plan.source || 'Choose a ZIP archive' }}</strong>
          <small>Review only · The file stays on this device.</small>
          <input
            aria-label="Choose ZIP archive"
            type="file"
            accept=".zip"
            @change="plan.source = $event.target.files[0]?.name || ''"
          />
        </label>
        <label v-else
          >{{ plan.kind === 'proxy' ? 'Upstream URL' : 'Release image' }}
          <UInput variant="none" class="controlField" v-model.trim="plan.source" />
        </label>
        <FlowSelect
          v-if="versions[a.kind]"
          label="Runtime version"
          v-model="plan.version"
          :items="a.type === 5 ? ['26', '24'] : versions[a.kind]"
        />
      </template>
      <template v-if="plan.migration">
        <h3>Database change</h3>
        <p>
          This update needs a gift cards table. Running migrations adds it. Rolling back the code keeps the
          table and its data.
        </p>
      </template>
      <template v-if="a.db.length && a.settings['Build preset'] === 'Laravel'">
        <UCheckbox v-model="plan.migrate" label="Run database migrations" />
        <small
          >Changes your existing tables. Some migrations remove data. A verified backup runs first.</small
        >
      </template>
      <template v-if="plan.migrate">
        <p class="row" role="status">
          <Icon name="lock-keyhole" /> Back up before updating · Required for migrations
        </p>
        <ReviewPassword />
      </template>
      <UCheckbox v-else-if="a.db.length" v-model="plan.backup" label="Back up the site before updating" />
      <p v-if="a.stage">Your existing staging copy will need refreshing after deployment.</p>
      <p v-if="a.restartRequired">The new release will use your saved variables.</p>
      <p v-if="plan.error" class="red" role="alert">{{ plan.error }}</p>
      <div class="row wrap flowButtons">
        <UButton type="submit" class="primary" variant="link"><Icon name="rocket" /> Deploy update</UButton>
        <UButton v-if="plan.kind === 'git'" class="btn" variant="link" @click="stage">
          <Icon name="git-branch" /> Try in staging
        </UButton>
      </div>
    </form>
  </div>
</template>
