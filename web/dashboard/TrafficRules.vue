<script setup>
import { vFocusFirst } from './focusFirst.js'
import { ref, computed, watch } from 'vue'
import { ruleIssue, denyEveryone } from './protection.js'
import OperatorFields from './OperatorFields.vue'
import LockNotice from './LockNotice.vue'
import { submitted } from './access.js'
const showError = ref(false)
const props = defineProps({ model: Object, sample: Boolean })
const emit = defineEmits(['save', 'remove'])
const rows = computed(() => props.model?.rows || [])
const form = ref(),
  remove = ref(false)
const unavailable = computed(
  () =>
    !props.model ||
    props.model.locked ||
    props.model.loading ||
    props.model.readError ||
    props.model.busy ||
    props.model.private
)
const local = (r) => props.model?.staging && r.type !== 'Bot'
function edit(r, del = false) {
  showError.value = false
  remove.value = del
  form.value = r ? { ...r } : { type: props.model.staging ? 'Bot' : 'IP address', match: '', action: 'Deny' }
}
const old = computed(() => rows.value.find((r) => r.id === form.value?.id))
const issue = computed(() => ruleIssue(form.value, rows.value))
const warn = computed(() =>
  denyEveryone([...rows.value.filter((r) => r.id !== form.value.id), ...(remove.value ? [] : [form.value])])
)
const needs = computed(() => old.value?.action === 'Deny' || (!remove.value && form.value.action === 'Allow'))
function save(e) {
  showError.value = true
  if (unavailable.value || local(form.value) || (!remove.value && issue.value)) return
  emit(remove.value ? 'remove' : 'save', { ...form.value, ...submitted(e) })
}
watch(
  () => props.model?.done,
  (d) => {
    if (d) form.value = null
  }
)
</script>
<template>
  <section class="pad">
    <div class="taskRow">
      <strong>IP and bot rules</strong
      ><UButton class="btn" variant="link" :disabled="!!unavailable || !!form" @click="edit()"
        >Add rule</UButton
      >
    </div>
    <p class="taskHint">
      Allow for an address wins over Deny for a wider network. Allow for a bot only skips bot filtering.
    </p>
    <LockNotice :model="model" />
    <p v-if="!model">Not connected yet</p>
    <p v-else-if="model.loading" role="status">Reading rules…</p>
    <p v-else-if="model.readError" class="red" role="alert">{{ model.readError }}</p>
    <p v-else-if="model.private">Private previews use the dashboard sign-in.</p>
    <p v-else-if="model.staging">This copy answers only on the server.</p>
    <template v-if="model && !model.loading && !model.readError"
      ><p v-if="!rows.length" class="taskGap">No rules yet.</p>
      <div v-if="rows.length" class="taskTable">
        <table>
          <thead>
            <tr>
              <th>Type</th>
              <th>Match</th>
              <th>Action</th>
              <th />
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in rows" :key="r.id">
              <td data-label="Type">{{ r.type }}</td>
              <td data-label="Match">{{ r.match }}</td>
              <td data-label="Action">{{ r.action }}</td>
              <td>
                <div class="taskRow">
                  <UButton
                    v-for="op in ['Edit', 'Remove']"
                    class="link"
                    variant="link"
                    :aria-label="op + ' ' + r.match"
                    :disabled="!!unavailable || local(r) || !!form"
                    @click="edit(r, op === 'Remove')"
                    >{{ op }}</UButton
                  >
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <form v-if="form" v-focus-first @submit.prevent="save">
        <fieldset :disabled="!!unavailable">
          <div v-if="!remove" class="taskGrid">
            <label
              >Type<select aria-label="Type" v-model="form.type" class="taskInput">
                <option v-for="t in ['IP address', 'Network', 'Bot']" :disabled="local({ type: t })">
                  {{ t }}
                </option>
              </select></label
            >
            <label
              >Action<select class="taskInput" v-model="form.action">
                <option>Deny</option>
                <option>Allow</option>
              </select></label
            >
            <div>
              <label for="rule-match">Match</label
              ><input
                id="rule-match"
                class="taskInput"
                required
                v-model.trim="form.match"
                :aria-invalid="!!(form.match && issue)"
                aria-describedby="matchHelp"
              />
              <small id="matchHelp" :class="form.match && issue ? 'red' : 'taskHint'">{{
                (form.match && issue) ||
                (form.type === 'Bot'
                  ? 'Part of the bot name, matched literally.'
                  : form.type === 'Network'
                    ? 'IPv4 or IPv6 with a prefix, for example 2001:db8::/32.'
                    : 'IPv4 or IPv6 address.')
              }}</small>
            </div>
          </div>
          <div class="taskReview">
            {{ remove ? 'Remove rule' : old ? 'Change rule' : 'Add rule' }} · {{ form.action }}
            {{ form.match }}
            <p v-if="warn" class="banner">{{ warn }}</p>
            <p v-for="text in model?.asks" :key="text">{{ text }}</p>
            <OperatorFields v-if="needs || model?.asks?.length" :sample="sample" />
          </div>
          <div class="taskRow taskGap">
            <UButton
              type="submit"
              class="primary"
              variant="link"
              :disabled="!remove && !!issue"
              :loading="model.busy"
              >{{ remove ? 'Remove rule' : 'Save rule' }}</UButton
            >
            <UButton variant="link" class="link" @click="form = null">Cancel</UButton>
          </div>
        </fieldset>
      </form>
      <p v-if="form && showError && model?.error" role="alert" class="red">{{ model.error }}</p>
      <p v-if="!form && model?.done" role="status">{{ model.done }}</p>
    </template>
  </section>
</template>
