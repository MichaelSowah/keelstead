<script setup>
import LockNotice from './LockNotice.vue'
import CiKeys from './CiKeys.vue'
import { ciReasons, ciClosed } from './ci.js'
import { ref, computed } from 'vue'
const props = defineProps({ model: Object, sites: Array, keys: { type: Array, default: () => [] } })
const emit = defineEmits(['open', 'stop', 'allow', 'discard'])
const adding = ref(false),
  id = ref('')
const site = computed(() => props.sites.find((a) => a.id === id.value))
// The page of the site says everything else. Here only its type is known.
const reason = computed(() => {
  const a = site.value
  return a?.ci?.locked || ciClosed(a?.ci) ? a.ci.reason || 'upgrade_needed' : a && !a.ci && !a.container ? 'static' : ''
})
function pick(action, k) {
  const target = props.sites.find((a) => a.id === k.siteId)
  emit(action, target || { id: k.siteId, name: k.siteName }, k)
}
</script>
<template>
  <div class="pad">
    <LockNotice :model="model" />
    <fieldset :disabled="!!model?.locked">
      <div class="taskRow">
        <strong>Deployment keys</strong
        ><UButton variant="link" class="btn" :disabled="!model || model.loading" @click="adding = !adding">{{
          adding ? 'Cancel' : 'Add'
        }}</UButton>
      </div>
      <p v-if="!model">Not connected yet</p>
      <p v-else-if="model.loading" role="status">Reading keys…</p>
      <template v-else>
        <form
          v-if="adding"
          class="taskReview"
          @submit.prevent="site && !reason && $emit('open', site)"
        >
          <label class="taskField"
            >Site<select v-model="id" class="taskInput">
              <option value="">Choose a site</option>
              <option v-for="a in sites" :key="a.id" :value="a.id">{{ a.name }}</option>
            </select></label
          >
          <p v-if="reason">{{ ciReasons[reason] }}</p>
          <UButton
            variant="link"
            class="primary taskGap"
            type="submit"
            :disabled="!site || !!reason"
            >Set up CI</UButton
          >
        </form>
        <p v-if="model.error" role="alert" class="red">{{ model.error }}</p>
        <CiKeys
          :keys="keys"
          server
          :busy="model.busy"
          @open="pick('open', $event)"
          @stop="pick('stop', $event)"
          @discard="pick('discard', $event)"
          @allow="pick('allow', $event)"
        />
      </template>
    </fieldset>
  </div>
</template>
