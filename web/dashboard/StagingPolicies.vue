<script setup>
import { computed, inject, ref } from 'vue'

const { site } = defineProps({ site: { type: Object, required: true } })
const deploy = inject('deploymentAction')
const copy = computed(() => site.stage ? {
  id: site.stage.id, name: site.stage.name, rev: site.stage.revision, staging: true
} : site)
const expiry = ref('14')
const terms = ['7','14','30'].map(value => ({ value, label: value + ' days' }))
const busy = computed(() => ['pending','retiring'].includes(site.expiryState))
// A site from files has kept folders instead, and each is copied on its own.
// The review looks at the folder while production still runs.
const unused = computed(() => site.stage?.revision === 0 && !site.stageFacts?.candidate)
const folders = computed(() => unused.value ? (site.ops?.folders?.rows || []).filter((f) => f.kind === 'kept') : [])
const canCopy = computed(() => unused.value && site.stage.uploads !== 'None')
</script>

<template>
  <section class="card pad stack" aria-label="Private copy settings">
    <div class="between wrap">
      <div>
        <h2>Staging expiry</h2>
        <p :class="{ caution: ['blocked','overdue','renew'].includes(site.expiryState) }">
          {{ site.lifetime }}
        </p>
      </div>
      <div class="row wrap gap">
        <USelect class="ksSelect" v-model="expiry" :items="terms" aria-label="Staging lifetime" :disabled="busy" />
        <UButton class="btn" variant="link" color="neutral" :disabled="busy" @click="deploy(copy,'expire-'+expiry)">
          {{ site.expiryState==='manual' ? 'Set expiry' : 'Renew expiry' }}
        </UButton>
        <UButton v-if="site.expiryState!=='manual'" class="btn" variant="link" color="neutral" :disabled="busy" @click="deploy(copy,'expire-off')">Switch to manual</UButton>
      </div>
    </div>
    <p>Retirement takes the copy offline and keeps its data. Updating the copy does not extend its lifetime.</p>
    <div v-if="canCopy" class="between wrap">
      <div>
        <h2>Private uploads</h2>
        <p v-if="!site.stopped">Stop production before copying files into this unused staging copy.</p>
        <p v-else>Copy into an empty directory. Start production again when the copy finishes.</p>
      </div>
      <UButton variant="link" color="neutral" class="btn" :disabled="!site.stopped || busy" @click="deploy(copy,'copy-uploads')">Copy private uploads</UButton>
    </div>
    <div v-for="folder in folders" :key="folder.path" class="between wrap">
      <div>
        <h2>Private files · {{ folder.path }}</h2>
        <p v-if="!site.stopped">Stop production before copying files into this unused staging copy.</p>
        <p v-else>Copy into an empty directory. Start production again when the copy finishes.</p>
      </div>
      <UButton variant="link" color="neutral" class="btn" :disabled="busy" :aria-label="'Copy private files of ' + folder.path" @click="deploy(copy,'copy-uploads',null,folder.path)">Copy private files</UButton>
    </div>
  </section>
</template>
