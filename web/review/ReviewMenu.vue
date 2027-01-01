<script setup>
import {watch} from 'vue'
import { useDashboard } from '../dashboard/context.js'
const { s, curr } = useDashboard()
const flow = s.flow
const projects = s.projects
watch(()=>s.tab,(tab)=>{if(tab!=='Runtimes'&&!s.projects)s.projects=projects})
function legacyRuntimes(event) {
  s.projects=event.target.checked?null:projects
}
</script>
<template>
  <div v-if="!s.login" class="review-mark">
    <details v-if="s.area==='server'&&s.tab==='Notifications'" class="reviewScenarios">
      <summary>Design review</summary>
      <label><input type="checkbox" :checked="!!s.notifications.failure" @change="s.notifications.failure=$event.target.checked?{reason:'Slack did not accept the message.',time:Date.now()}:null"/> Alerts are not arriving</label>
    </details>
    <details v-else-if="s.area==='server'&&s.tab==='Runtimes'" class="reviewScenarios">
      <summary>Runtime scenarios</summary>
      <label><input type="checkbox" :checked="!s.projects" @change="legacyRuntimes"/> Original runtime list</label>
    </details>
    <details v-if="s.ci && s.page==='Deployments'" class="reviewScenarios">
      <summary>CI scenarios</summary>
      <label><input type="checkbox" v-model="s.ci.manual"/> Browser cannot make a key</label>
      <label><input type="checkbox" v-model="s.ci.delay"/> Leave new keys waiting</label>
      <label><input type="checkbox" v-model="s.ci.refuse"/> Refuse confirmation</label>
      <label><input type="checkbox" v-model="s.ci.upgrade"/> Upgrade needed</label>
    </details>
    <details v-if="!s.ci?.page && s.projects && (flow.project&&flow.page==='configure'||flow.plan?.project&&flow.page==='update'||s.projects.versionDialog||curr?.project&&s.page==='Deployments')" class="reviewScenarios fileScenarios">
      <summary>File scenarios</summary>
      <label>Next check<select class="taskInput" v-model="s.projects.failure"><option value="">Successful</option><option v-for="code in s.projects.failures">{{code}}</option></select></label>
      <label><input type="checkbox" v-model="s.projects.warnings"/> Show file warnings</label>
      <label><input type="checkbox" v-model="s.projects.uploadRefused"/> Refuse the next upload</label>
      <label><input type="checkbox" v-model="s.projects.lose"/> Lose connection during upload</label>
      <label><input type="checkbox" v-model="s.projects.noChanges"/> No new commits on refresh</label>
      <label><input type="checkbox" v-model="s.projects.stale"/> Change settings after check</label>
      <label><input type="checkbox" v-model="s.projects.failRollback"/> Fail file command on rollback</label>
    </details>
    <details v-if="s.page==='Domains'" class="reviewScenarios">
      <summary>Design review</summary>
      <fieldset><legend>Routing</legend>
       <label><input type="checkbox" v-model="curr.ops.routing.fail"/> Fail the next apply</label>
       <label><input type="checkbox" v-model="curr.ops.routing.conflict"/> Change the draft elsewhere</label>
      </fieldset>
    </details>
    <details v-else-if="s.area==='server' && s.tab==='Destinations'" class="reviewScenarios">
      <summary>Design review</summary>
      <select class="taskInput" aria-label="Failed" v-model="s.tools.failure">
        <option value="">Successful</option><option>Write</option><option>Read back</option><option>Compare</option>
      </select>
    </details>
    <details v-else-if="s.area==='server' && s.tab==='Panel access'" class="reviewScenarios">
      <summary>Design review</summary>
      <select class="taskInput" aria-label="Failed" v-model="s.panelAccess.failure">
        <option value="">Successful</option><option>Domain points here</option><option>Certificate</option><option>Address answers</option>
      </select>
    </details>
    <details v-else-if="s.area==='server' && s.tab==='Integrations'" class="reviewScenarios">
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
        <template v-if="flow.plan.commands?.length">
        <label><input type="radio" v-model="flow.plan.scenario" value="command"/> Command failed</label>
        <label><input type="radio" v-model="flow.plan.scenario" value="timeout"/> Command timed out</label>
        <label v-if="flow.plan.migrate"><input type="radio" v-model="flow.plan.scenario" value="unknown"/> Unknown migration result</label>
        </template>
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
    <details v-else-if="curr?.container && s.page === 'Environment'" class="reviewScenarios">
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
