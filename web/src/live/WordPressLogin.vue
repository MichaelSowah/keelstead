<script setup>
// Opens wp-admin without its password. A site with several administrators asks
// once in this browser which one, and again when that person is one no more.
import { computed, ref } from 'vue'
import FlowSelect from '../../dashboard/FlowSelect.vue'
import TaskDialog from '../../dashboard/TaskDialog.vue'
import { loginAs } from '../wordpress'

const props = defineProps({ site: Object, model: Object, disabled: Boolean, reason: String })
const emit = defineEmits(['login'])
const key = 'wordpress-login:' + props.site.id
const names = computed(() => props.model?.info?.Administrators || [])
const saved = ref('')
try { saved.value = localStorage.getItem(key) || '' } catch { /* It asks each time. */ }
const chosen = computed(() => loginAs(names.value, saved.value))
const asking = ref(false)
const pick = ref('')
function ask() {
  const own = props.model.info.Administrator
  pick.value = chosen.value || (names.value.includes(own) ? own : names.value[0])
  asking.value = true
}
// Without an answer of the database the server takes the administrator that the
// site was made with. The tab must open during the click.
function start() {
  if (names.value.length > 1 && !chosen.value) return ask()
  emit('login', chosen.value)
}
function accept() {
  saved.value = pick.value
  try { localStorage.setItem(key, pick.value) } catch { /* It asks each time. */ }
  asking.value = false
  emit('login', pick.value)
}
</script>
<template>
  <UButton class="btn" variant="link" :disabled="disabled" :title="reason || (chosen ? 'As ' + chosen : undefined)" @click="start">Log in to WordPress</UButton>
  <UButton v-if="names.length > 1 && chosen" class="link" variant="link" :disabled="disabled" @click="ask">Log in as…</UButton>
  <TaskDialog v-if="asking" title="Log in to WordPress" submit="Log in" @close="asking = false" @submit="accept">
    <FlowSelect v-model="pick" label="Log in as" :items="names" />
    <small>This browser remembers your choice.</small>
  </TaskDialog>
</template>
