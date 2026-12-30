<script setup>
import { vFocusFirst } from './focusFirst.js'
import { computed, ref, watch } from 'vue'
import OperatorFields from './OperatorFields.vue'
import CopyCommand from './CopyCommand.vue'
import LockNotice from './LockNotice.vue'
import { submitted } from './access.js'
import { everyone, lines, ipBits, network, pathProblem, protectionChanges, replacedNames } from './protection.js'
const showError = ref(false)
const props = defineProps({ model: Object, sample: Boolean })
const emit = defineEmits(['save', 'routing'])
const empty = { basic: false, cloudflare: false, filter: false, paths: [], exceptions: [], names: [] }
const saved = computed(() => props.model?.saved || empty)
const draft = ref(),
  people = ref([]),
  editing = ref(false)
let id = 0
function person(name = '') {
  return { id: ++id, name, saved: !!name, replace: false, password: '', show: false }
}
function reset(edit = false) {
  showError.value = false
  const v = saved.value
  draft.value = {
    basic: v.basic,
    cloudflare: v.cloudflare,
    filter: v.filter,
    paths: v.paths.join('\n'),
    exceptions: v.exceptions.join('\n')
  }
  people.value = v.names.map((n) => person(n))
  editing.value = edit
}
watch(
  saved,
  () => {
    if (!editing.value) reset()
  },
  { immediate: true }
)
watch(
  () => props.model?.done,
  (d) => {
    if (d) reset()
  }
)
const blocked = computed(
  () =>
    !props.model ||
    props.model.locked ||
    props.model.private ||
    props.model.loading ||
    props.model.readError ||
    props.model.busy
)
const settings = computed(() => ({
  ...draft.value,
  paths: draft.value.basic ? lines(draft.value.paths) : saved.value.paths,
  exceptions: lines(draft.value.exceptions),
  names: people.value.map((p) => p.name),
  replace: replacedNames(people.value, saved.value.names)
}))
const changes = computed(() => protectionChanges(saved.value, settings.value))
const badIP = computed(() => settings.value.exceptions.find((x) => !ipBits(x) && !network(x)))
const badPath = computed(() => draft.value.basic && pathProblem(settings.value.paths))
const issue = (p) =>
  !p.name
    ? 'Enter a name.'
    : /[:\s]/.test(p.name)
      ? 'Use a name without spaces or colons.'
      : people.value.filter((x) => x.name === p.name).length > 1
        ? 'Use a different name.'
        : (!p.saved || p.replace) && [...p.password].length < 12
          ? 'Use at least 12 characters.'
          : ''
function replace(p) {
  p.replace = !p.replace
  p.password = ''
  p.show = false
}
function make(p) {
  p.password = crypto.randomUUID().replaceAll('-', '')
  p.show = true
}
function basic(value) {
  draft.value.basic = value
  if (draft.value.basic && !people.value.length) people.value.push(person())
  if (!draft.value.basic) people.value = saved.value.names.map((n) => person(n))
}
const invalid = computed(
  () =>
    badIP.value ||
    badPath.value ||
    (draft.value.basic && (!people.value.length || people.value.some(issue))) ||
    (!changes.value.tighter.length && !changes.value.looser.length)
)
function save(e) {
  showError.value = true
  if (blocked.value || invalid.value) return
  const passwords = people.value
    .filter((p) => !p.saved || p.replace)
    .map((p) => ({ name: p.name, password: p.password }))
  const { password } = submitted(e)
  for (const p of people.value) {
    p.password = ''
    p.show = false
  }
  emit('save', { ...settings.value, passwords, password })
}
</script>
<template>
  <section class="pad">
    <div class="taskRow">
      <strong>Traffic restrictions</strong>
      <UButton v-if="!editing" class="btn" variant="link" :disabled="!!blocked" @click="reset(true)"
        >Edit</UButton
      >
    </div>
    <LockNotice :model="model" />
    <p v-if="!model">Not connected yet</p>
    <p v-else-if="model.loading" role="status">Reading traffic restrictions…</p>
    <p v-else-if="model.readError" class="red" role="alert">{{ model.readError }}</p>
    <p v-else-if="model.private">Private previews use the dashboard sign-in.</p>
    <p v-if="model?.staging" class="taskHint">This copy answers only on the server.</p>
    <form
      v-if="!model?.loading && !model?.readError"
      v-focus-first="editing"
      @submit.prevent="save"
      autocomplete="off"
    >
      <fieldset :disabled="!!blocked || !editing">
        <div class="taskLine taskGap">
          <UCheckbox
            label="Basic authentication"
            :model-value="draft.basic"
            :disabled="!model?.https && !draft.basic"
            @update:model-value="basic"
          />
          <p class="taskHint">Visitors need a name and a password before they see this site.</p>
          <p
            v-if="model && !model.loading && !model.readError && !model.https && !draft.basic"
            class="banner"
          >
            Turn on Force HTTPS in Routing first.
          </p>
          <template v-if="draft.basic">
            <p v-if="!people.length">Add at least one name.</p>
            <div class="taskReview" v-for="p in people" :key="p.id">
              <div class="taskRow">
                <strong v-if="p.saved">{{ p.name }}</strong>
                <label v-else class="taskField"
                  >Name<input class="taskInput" required v-model.trim="p.name"
                /></label>
                <UButton v-if="editing && p.saved" class="link" variant="link" @click="replace(p)">{{
                  p.replace ? 'Cancel replacement' : 'Replace'
                }}</UButton>
                <UButton
                  v-if="editing"
                  class="link red"
                  variant="link"
                  @click="people = people.filter((x) => x !== p)"
                  >Remove</UButton
                >
              </div>
              <small v-if="p.saved && !p.replace">Saved. It cannot be shown again.</small>
              <template v-else>
                <label class="taskField"
                  >Password<input
                    class="taskInput"
                    autocomplete="new-password"
                    type="password"
                    required
                    v-model="p.password"
                    @input="p.show = false"
                  /><small>At least 12 characters.</small></label
                >
                <UButton class="link" variant="link" @click="make(p)">Make one</UButton>
                <template v-if="p.show"
                  ><p>Copy this password now. It cannot be shown again.</p>
                  <CopyCommand :command="p.password"
                /></template>
              </template>
              <p
                class="red"
                v-if="p.name && issue(p) && (!issue(p).startsWith('Use at least') || p.password)"
              >
                {{ issue(p) }}
              </p>
            </div>
            <UButton
              v-if="editing"
              class="btn taskGap"
              variant="link"
              :disabled="people.length >= 10"
              @click="people.push(person())"
              >Add name</UButton
            >
            {{ people.length }} of 10
            <label class="taskField"
              >Paths without a password<textarea class="taskInput" v-model="draft.paths" /><small
                >For webhooks and payment services, for example /webhooks/ and everything below it. Include
                paths where the application needs the Authorization header. One path per line.</small
              ></label
            >
            <p v-if="badPath" class="red">
              {{ badPath }} · Enter a specific path such as /webhooks/. Avoid wildcards, braces, quotes and
              empty or relative segments.
            </p>
          </template>
        </div>
        <div class="taskLine">
          <UCheckbox v-model="draft.cloudflare" label="Cloudflare only" :disabled="model?.staging" />
          <p class="taskHint">
            Refuses visitors who do not come through Cloudflare's network. It does not prove that they came
            through your Cloudflare account.
          </p>
          <p
            v-for="d in model?.domains"
            :key="d.name"
            :class="!d.proxied && draft.cloudflare ? 'banner' : 'taskHint'"
          >
            {{ d.name }} ·
            {{
              d.unknown
                ? 'Could not look up this name. Refresh to try again.'
                : d.proxied
                  ? 'Goes through Cloudflare'
                  : 'Does not. Visitors to this name would be refused.'
            }}
          </p>
        </div>
        <div class="taskLine">
          <UCheckbox label="Bot filtering" v-model="draft.filter" />
          <p class="taskHint">Keeps out bots that give their real name.</p>
          <details>
            <summary>Show the list</summary>
            {{ model?.bots?.join(', ') || 'No names available.' }}
          </details>
        </div>
        <label class="taskField"
          >IP exceptions<textarea
            class="taskInput"
            v-model="draft.exceptions"
            :disabled="model?.staging"
          /><small
            >One address or network per line. These skip Cloudflare only, bot filtering and basic
            authentication. They do not skip a Deny rule.</small
          ></label
        >
        <p v-if="draft.cloudflare">
          Works only without Cloudflare in between. Through Cloudflare, everyone needs the password.
        </p>
        <p v-if="badIP" class="red" role="alert">{{ badIP }} · Enter an IPv4 or IPv6 address or network.</p>
        <p v-if="everyone(settings.exceptions)" class="banner">This exception lets everyone in.</p>
        <template v-if="editing">
          <div v-if="changes.tighter.length || changes.looser.length" class="taskReview">
            <p v-if="changes.tighter.length">Stricter · {{ changes.tighter.join(', ') }}</p>
            <p v-if="changes.looser.length">Looser · {{ changes.looser.join(', ') }}</p>
            <p v-for="text in model?.asks" :key="text">{{ text }}</p>
            <OperatorFields v-if="changes.looser.length || model?.asks?.length" :sample="sample" />
          </div>
          <div class="taskRow taskGap">
            <UButton type="submit" variant="link" class="primary" :disabled="!!invalid" :loading="model.busy"
              >Confirm changes</UButton
            >
            <UButton class="link" variant="link" @click="reset()">Cancel</UButton>
          </div></template
        >
      </fieldset>
      <p v-if="showError && model?.error" role="alert" class="red">{{ model.error }}</p>
      <p v-if="!editing && model?.done" role="status">{{ model.done }}</p>
    </form>
    <UButton
      v-if="model && !model.loading && !model.readError && !model.https && !draft.basic"
      class="link"
      variant="link"
      @click="emit('routing')"
      >Routing</UButton
    >
  </section>
</template>
