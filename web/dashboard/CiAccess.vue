<script setup>
import CiKeys from './CiKeys.vue'
import { ciReasons } from './ci.js'
import { ref, computed } from 'vue'
const props = defineProps({ model: Object, sites: Array })
defineEmits(['open', 'stop', 'allow', 'discard'])
const adding = ref(false),
  id = ref('')
const site = computed(() => props.sites.find((a) => a.id === id.value))
const keys = computed(() => props.sites.flatMap((site) => (site.ci?.keys || []).map((k) => ({ ...k, site }))))
</script>
<template>
  <div class="pad">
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
        @submit.prevent="site?.ci && !site.ci.reason && $emit('open', site)"
      >
        <label class="taskField"
          >Site<select v-model="id" class="taskInput">
            <option value="">Choose a site</option>
            <option v-for="a in sites" :key="a.id" :value="a.id">{{ a.name }}</option>
          </select></label
        >
        <p v-if="site?.ci?.reason">{{ ciReasons[site.ci.reason] }}</p>
        <UButton
          variant="link"
          class="primary taskGap"
          type="submit"
          :disabled="!site?.ci || !!site.ci.reason"
          >Set up CI</UButton
        >
      </form>
      <p v-if="model.error" role="alert" class="red">{{ model.error }}</p>
      <CiKeys
        :keys="keys"
        :sites="sites"
        @open="$emit('open', $event)"
        @stop="$emit('stop', $event)"
        @discard="$emit('discard', $event)"
        @allow="$emit('allow', $event)"
      />
    </template>
  </div>
</template>
