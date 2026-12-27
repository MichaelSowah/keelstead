<script setup>
import { useDashboard } from '../dashboard/context.js'
const { s, curr } = useDashboard()
const flow = s.flow
</script>
<template>
  <div v-if="!s.login" class="review-mark">
    <details v-if="s.area==='server' && ['Panel access','Integrations'].includes(s.tab)" class="reviewScenarios">
      <summary>Design review</summary>
      <fieldset>
        <legend>Registry access</legend>
        <label><input type="checkbox" v-model="s.access.enabled"/> Two-factor login on</label>
        <label><input type="checkbox" v-model="s.access.upgrade"/> Upgrade required</label>
        <label v-for="row in s.access.rows"><input type="checkbox" v-model="row.lastCheck" true-value="refused" false-value="ok"/> Refuse {{row.registry}}/{{row.owner}}</label>
      </fieldset>
    </details>
    <details v-else-if="flow.page === 'update'" class="reviewScenarios">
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
