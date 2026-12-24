<script setup>
import { useDashboard } from '../dashboard/context.js'
const { s } = useDashboard()
const flow = s.flow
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
        <label v-if="flow.target.container && !flow.target.vars.some((v) => v.Name === 'STRIPE_KEY')">
          <input type="radio" v-model="flow.plan.scenario" value="missing" /> Missing STRIPE_KEY
        </label>
        <label><input type="radio" v-model="flow.plan.scenario" value="health" /> Failed health check</label>
      </fieldset>
    </details>
    <template v-else>Design review · Sample data</template>
  </div>
</template>
