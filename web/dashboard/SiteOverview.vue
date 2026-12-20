<script>
import { useDashboard } from './context.js'
export default { setup: useDashboard }
</script>
<template>
  <template v-if="s.page === 'Overview'">
    <div class="overview">
      <div class="card pad">
        <h2>Site details</h2>
        <dl>
          <div>
            <dt>Live revision</dt>
            <dd>r{{ curr.rev }}</dd>
          </div>
          <div>
            <dt>Application</dt>
            <dd>{{ curr.kind }} {{ curr.php ? '· ' + curr.runtime + ' ' + curr.version : '' }}</dd>
          </div>
          <div v-if="destination(curr)">
            <dt>{{ directory.label }}</dt>
            <dd class="siteDestination">{{ destination(curr) }}</dd>
          </div>
          <div>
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
        <UButton variant="link" color="neutral" class="card feature stageLink" @click="go('Staging', curr)">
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
                : 'Clone the live release with isolated data.'
            }}
          </p>
          <span class="link">
            {{ curr.stage ? 'Review staging' : 'Clone to staging' }}
            <Icon name="arrow-right" :size="15" />
          </span>
        </UButton>
        <div class="card">
          <div class="boxhead"><h2>Worker groups</h2></div>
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
