<script setup>
import { ref, computed } from 'vue'
import OperatorFields from './OperatorFields.vue'
import ReloadNotice from './ReloadNotice.vue'
import { submitted } from './access.js'
const props = defineProps({ rows: Array, row: Object, review: Object, busy: Boolean, sample: Boolean })
const emit = defineEmits(['check', 'install', 'reset'])
const all = ref(!props.row),
  chosen = ref(props.row ? [props.row.name] : [])
const names = computed(() => (all.value ? props.rows.map((r) => r.name) : chosen.value))
const fields = { key: 'Private key', certificate: 'Certificate', chain: 'Chain' }
const bad = ref(''),
  box = ref()
async function file(e, key) {
  const f = e.target.files[0]
  if (!f) return
  e.target.value = ''
  if (f.size > 65536) {
    bad.value = 'Choose a PEM file up to 64 KiB.'
    return
  }
  try {
    const text = await f.text()
    const field = box.value?.querySelector('[name=' + key + ']')
    if (field && !props.busy) {
      field.value = text
      bad.value = ''
    }
  } catch {
    bad.value = 'Could not read this file.'
  }
}
function send(e) {
  if (props.review) {
    emit('install', { ...submitted(e), planDigest: props.review.planDigest, names: names.value })
    return
  }
  if (!names.value.length) {
    bad.value = 'Choose at least one name.'
    return
  }
  const data = Object.fromEntries(new FormData(e.currentTarget))
  if (new TextEncoder().encode(data.key + data.certificate + data.chain).length > 65536) {
    bad.value = 'The key, certificate and chain together must fit in 64 KiB.'
    return
  }
  bad.value = ''
  e.currentTarget.elements.key.value = ''
  emit('check', { ...data, names: names.value, all: all.value })
}
defineExpose({ send })
</script>
<template>
  <div ref="box">
    <template v-if="!review">
      <p v-if="sample" class="taskHint">
        Use sample text only. A value of “origin” previews an untrusted certificate.
      </p>
      <UCheckbox :disabled="busy" v-model="all" label="All names of this site" />
      <div v-if="!all" class="taskReview">
        <label class="taskRow" v-for="d in rows"
          ><input type="checkbox" :disabled="busy" v-model="chosen" :value="d.name" />{{ d.name }}</label
        >
      </div>
      <fieldset :disabled="busy">
        <div class="taskGap" v-for="(label, k) in fields">
          <div class="taskRow">
            <strong>{{ label }}</strong
            ><label class="btn smallbtn filePick"
              >Choose file<input
                type="file"
                :aria-label="'Choose file for ' + label"
                @change="file($event, k)"
            /></label>
          </div>
          <textarea
            class="taskInput"
            :aria-label="label"
            :name="k"
            :required="k !== 'chain'"
            :spellcheck="false"
            rows="3"
            placeholder="Paste PEM text"
          />
        </div>
      </fieldset>
      <small class="taskHint"
        >PEM · up to 64 KiB in total. Leave Chain empty if the certificate has no intermediate.</small
      >
      <p v-if="bad" class="red" role="alert">{{ bad }}</p>
    </template>
    <template v-else>
      <strong>{{ review.issuer }}</strong>
      <p>{{ review.validFrom }} – {{ review.expiresAt }} UTC</p>
      <p>
        SHA-256 · <code>{{ review.fingerprint }}</code>
      </p>
      <p>Covered · {{ review.covered.join(', ') || 'None' }}</p>
      <p>Missing · {{ review.missing.join(', ') || 'None' }}</p>
      <p class="banner" v-if="!review.trusted">
        Not trusted by browsers. Fine for a Cloudflare origin certificate.
      </p>
      <UButton class="link" variant="link" :disabled="busy" @click="emit('reset')"
        >Choose another certificate</UButton
      >
      <template v-if="!review.missing.length"><ReloadNotice /><OperatorFields :sample="sample" /></template>
    </template>
  </div>
</template>
<style scoped>
.filePick {
  position: relative;
  overflow: hidden;
  margin: 0;
}
.filePick:focus-within {
  outline: 2px solid var(--blue);
}
.filePick input {
  position: absolute;
  inset: 0;
  opacity: 0;
  cursor: pointer;
}
</style>
