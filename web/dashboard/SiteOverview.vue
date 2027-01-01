<script>
import { useDashboard } from './context.js'
export default { setup: useDashboard }
</script>
<template>
  <template v-if="s.page === 'Overview'">
    <section v-if="curr.registered" class="card pad firstDeploy">
      <h2>Not deployed yet</h2>
      <p>Registered at revision 0. Review your source, deploy privately, then activate the verified candidate.</p>
      <UButton v-if="s.live && !curr.staging && !curr.privateRecovery" variant="link" color="neutral" class="btn" @click="go('Deployments', curr)">Open Deployments</UButton>
      <UButton v-if="s.live && curr.container && curr.detailLoaded && !curr.staging && !curr.privateRecovery && !curr.db.length"
        variant="link" color="neutral" class="btn" :disabled="s.rights?.manage===false" :title="s.rights?.manage===false?'Your role cannot do this.':undefined" @click="newDB(curr)">Create a database</UButton>
      <details><summary>Command-line alternative</summary>
      <template v-if="curr.container">
        <p>Authorize the repository and use a digest-pinned application image. To create a database first, run the optional database command.</p>
        <code>keelstead database create {{ curr.name }} app</code>
        <code>keelstead site authorize {{ curr.name }} --repository="$REPOSITORY"</code>
        <code>keelstead site deploy {{ curr.name }} --image="$IMAGE" --private --expected-revision=0</code>
      </template>
      <template v-else-if="curr.type === 2">
        <p>Prepare a static directory containing index.html and public assets only. Validate it before publishing.</p>
        <code>keelstead site deploy {{ curr.name }} --dir="$BUNDLE" --dry-run</code>
        <code>keelstead site deploy {{ curr.name }} --dir="$BUNDLE" --private --expected-revision=0</code>
      </template>
      <template v-else>
        <p>Approve the exact trusted upstream URL and check its pinned address.</p>
        <code>keelstead site authorize {{ curr.name }} --upstream="$UPSTREAM"</code>
        <code>keelstead site deploy {{ curr.name }} --upstream="$UPSTREAM" --private --expected-revision=0</code>
      </template>
      <p>After the private deployment succeeds, use the returned candidate ID to activate with the intended visibility and check the site.</p>
      <code>keelstead site activate {{ curr.name }} --candidate="$CANDIDATE" {{ curr.name.endsWith('.test') ? '--local' : '--public' }} --expected-revision=0</code>
      </details>
    </section>
    <div class="overview">
      <div class="card pad">
        <h2>Site details</h2>
        <dl>
          <div>
            <dt>{{ curr.registered ? 'Revision' : curr.privatePreview ? 'Preview revision' : 'Live revision' }}</dt>
            <dd>r{{ curr.rev }}</dd>
          </div>
          <div>
            <dt>Application</dt>
            <dd>{{ curr.kind }} {{ curr.php ? '· ' + curr.runtime + ' ' + curr.version : '' }}</dd>
          </div>
          <template v-if="s.live && curr.container && curr.settings['Configured memory']">
            <div v-for="field in ['Configured memory', 'Live limit']" :key="field">
              <dt>{{ field }}</dt><dd>{{ curr.settings[field] }}</dd>
            </div>
          </template>
          <div v-if="s.live && curr.rev && curr.type === 4">
            <dt>Upstream URL</dt>
            <dd><UButton class="link" variant="link" @click="showDestination(curr)">Show live destination</UButton></dd>
          </div>
          <div v-else-if="s.live && curr.container && curr.settings['HTTP port']">
            <dt>Application port</dt><dd>{{ curr.settings['HTTP port'] }}</dd>
          </div>
          <div v-else-if="destination(curr)">
            <dt>{{ directory.label }}</dt>
            <dd class="siteDestination">{{ destination(curr) }}</dd>
          </div>
          <div v-if="s.live && directory.live">
            <dt>{{ directory.label }}</dt>
            <dd class="siteDestination">{{ directory.live }}</dd>
          </div>
          <div v-if="![2,4].includes(curr.type)">
            <dt>Scheduler</dt>
            <dd>
              {{ curr.schedulerLabel || (curr.scheduler ? 'Running' : curr.container ? 'Disabled' : 'Not applicable') }}
            </dd>
          </div>
          <div>
            <dt>Last backup</dt>
            <dd>
              {{ when(curr.age) }}
              <small v-if="curr.age !== null">{{ stamp(curr.age) }}</small>
            </dd>
          </div>
        </dl>
      </div>
      <div class="stack">
        <UButton v-if="!curr.registered" variant="link" color="neutral" class="card feature stageLink" @click="go('Staging', curr)">
          <span class="row flag">
            <Icon name="git-branch" />
            Staging
          </span>
          <h2>
            {{
              !curr.stage
                ? 'Test a release in private'
                : curr.stage.baseline !== curr.rev
                  ? 'Production changed'
                  : curr.stage.testing
                    ? 'Running checks'
                    : curr.stage.migration === 'Incompatible migration'
                      ? 'Migration blocked'
                      : curr.stage.checks
                        ? 'Ready to promote'
                        : 'Checks required'
            }}
          </h2>
          <p>
            {{
              curr.stage
                ? curr.kind +
                  ' ' +
                  curr.version +
                  ' → ' +
                  curr.kind +
                  ' ' +
                  curr.stage.version +
                  ' · Based on r' +
                  curr.stage.baseline
                : curr.privatePreview ? 'Clone the preview with isolated data.' : 'Clone the live release with isolated data.'
            }}
          </p>
          <span class="link">
            {{ curr.stage ? 'Review staging' : 'Clone to staging' }}
            <Icon name="arrow-right" :size="15" />
          </span>
        </UButton>
        <div v-if="![2,4].includes(curr.type)" class="card">
          <div class="boxhead between"><h2>Worker groups</h2>
            <UButton v-if="s.live" class="link" variant="link" @click="go('Workers & Cron',curr)">Workers &amp; Cron</UButton>
          </div>
          <UTable
            class="records"
            v-if="curr.workers.length"
            :data="curr.workers"
            :columns="[
              { accessorKey: 'Group', header: 'Group' },
              { accessorKey: 'Replicas', header: 'Desired' },
              { accessorKey: 'Running', header: 'Running' }
            ]"
          >
            <template #Running-cell="{ row }">
              <span :class="{ red: row.original.Running < Number(row.original.Replicas) }">
                {{ row.original.Running }}
              </span>
            </template>
          </UTable>
          <p v-else class="boxhead">No worker groups configured.</p>
        </div>
      </div>
    </div>
  </template>
</template>
