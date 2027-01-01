<script setup>
import { useDashboard } from './context.js'
import { ciReasons, ciClosed } from './ci.js'
import LockNotice from './LockNotice.vue'
import CiSetup from './CiSetup.vue'
import CiPush from './CiPush.vue'
const { s, curr, go } = useDashboard()
async function submit(payload, failed, manual = false) {
  try {
    const result = await s.ci.create(curr.value, payload, manual)
    if (result !== true) failed(result)
  } catch {
    failed('unknown')
  }
}
</script>
<template>
  <CiSetup
    v-if="s.ci?.page && curr.ci && s.rights?.manage!==false"
    :key="curr.id"
    :model="curr.ci" :type="curr.type"
    :sample="!s.live"
    :address-locked="s.rights?.server===false"
    :switch-first="s.ci.focus"
    :generate="s.ci.generate"
    @close="go('Deployments', curr)"
    @guard="s.ci.beforeLeave = $event"
    @make-key="submit"
    @add-key="(value, failed) => submit(value, failed, true)"
    @set-address="s.ci.setAddress(curr, $event)"
    @stop="s.ci.confirm(curr, 'stop', $event)"
    @allow="s.ci.confirm(curr, 'allow', $event)"
    @discard="s.ci.discard(curr, $event)"
    @set-run-commands="s.ci.confirm(curr, $event ? 'enable' : 'disable')"
  />
  <div v-else class="card pad bottom">
    <LockNotice :model="curr.ci" />
    <div class="taskRow">
      <strong>Deploy on push</strong>
      <small v-if="s.rights?.manage===false">Your role cannot do this.</small>
      <small v-else-if="!curr.ci">Not connected yet</small>
      <small v-else-if="curr.ci.reason && !curr.ci.locked">{{ ciReasons[curr.ci.reason] }}</small>
      <UButton
        class="btn"
        variant="link"
        :disabled="s.rights?.manage===false || !s.ci || !curr.ci || curr.ci.loading || !!curr.ci.locked || ciClosed(curr.ci)"
        @click="s.ci.open(curr)"
        >Set up CI</UButton
      >
    </div>
    <!-- A job shows itself below. Without one, only this says why nothing came. -->
    <CiPush
      v-if="curr.ci?.last?.state === 'failed' && !curr.ci.last.jobId"
      class="taskGap"
      :push="curr.ci.last"
      :check="curr.ci.check" :type="curr.type"
    />
  </div>
</template>
