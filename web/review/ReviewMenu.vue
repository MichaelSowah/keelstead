<script setup>
import { importOutcomes } from './transfers.js'
import { useDashboard } from '../dashboard/context.js'
const { s, curr } = useDashboard()
const flow = s.flow
function recover() {
  const site = curr.value
  site.stopped = site.protection.wasStopped
  site.protection = null
}
</script>
<template>
  <div v-if="!s.login" class="review-mark">
    <details v-if="flow.page === 'update'" class="reviewScenarios">
      <summary>
        <Icon name="flask-conical" :size="15" />Design review
        <span v-if="flow.plan.scenario !== 'success'">· Failure selected</span>
        <Icon name="chevron-down" :size="14" />
      </summary>
      <fieldset>
        <legend>Next deployment only</legend>
        <label><input type="radio" v-model="flow.plan.scenario" value="success" /> Successful checks</label>
        <label v-if="flow.target.container && !flow.target.vars.some((v) => v.name === 'STRIPE_KEY')">
          <input type="radio" v-model="flow.plan.scenario" value="missing" /> Missing STRIPE_KEY
        </label>
        <label v-if="flow.plan.migrate && flow.target.db.some((d) => d.main && d.engine === 'mysql-8.0')">
          <input type="radio" v-model="flow.plan.scenario" value="migration" /> Failed MySQL migration
        </label>
        <label><input type="radio" v-model="flow.plan.scenario" value="health" /> Failed health check</label>
      </fieldset>
    </details>
    <details
      v-else-if="
        s.page === 'Database' ||
        flow.page === 'configure' ||
        (s.area === 'server' && ['Overview', 'Services', 'Storage & backups', 'Settings'].includes(s.page))
      "
      class="reviewScenarios"
    >
      <summary>
        <Icon name="flask-conical" :size="15" /> Design review <Icon name="chevron-down" :size="14" />
      </summary>
      <fieldset>
        <legend>Database server</legend>
        <label><input type="checkbox" v-model="flow.mysqlMissing" /> MySQL not installed</label>
        <label><input type="checkbox" v-model="flow.driverMissing" /> PHP image missing pdo_mysql</label>
      </fieldset>
      <fieldset v-if="s.page === 'Database'">
        <legend>Next import</legend>
        <UButton
          v-if="curr?.protection"
          class="link"
          variant="link"
          @click="recover"
          >Simulate successful terminal recovery</UButton
        >
        <label v-for="(label, value) in importOutcomes" :key="value"
          ><input type="radio" v-model="flow.importOutcome" :value="value" />{{ label }}</label
        >
      </fieldset>
    </details>
    <details v-else-if="curr?.container && s.page === 'Settings'" class="reviewScenarios">
      <summary>
        <Icon name="flask-conical" :size="15" />Design review<Icon name="chevron-down" :size="14" />
      </summary>
      <fieldset>
        <legend>Next Save and restart</legend>
        <label><input type="checkbox" v-model="curr.failNextRestart" /> Fail the restart after saving</label>
      </fieldset>
    </details>
    <template v-else>Design review · Sample data</template>
  </div>
</template>
