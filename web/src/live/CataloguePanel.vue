<script setup>
import { computed, inject, onBeforeUnmount, ref, watch } from 'vue'
import { request, validID } from '../api'
import { copyProblem } from '../storage'

const props = defineProps({ site: Object, disk: Boolean, places: { type: Array, default: () => [] } })
defineEmits(['retention'])
const failure = inject('deploymentFailure')
const archiveAction = inject('archiveAction')
function act(op,id,offsite=false) {
  archiveAction(props.site, op, id, () => load(),offsite)
}
const data = ref(), error = ref(''), pending = ref(false)
const cursors = ref(['']), keep = ref(2), retention = ref(0)
const scope = computed(() => props.site ? 'environments/' + props.site.id : 'server')
const groups = computed(() => {
  const rows = data.value.items
  if (!retention.value) return { '': rows }
  return Object.groupBy(rows, row => row.scope)
})
let controller
onBeforeUnmount(() => controller?.abort())
function validPage(x) {
  return Array.isArray(x?.items) && x.items.length <= 25 && Number.isSafeInteger(x.total) &&
    x.total >= x.items.length && x.items.every(r => validID(r.id) &&
      (validID(r.scope) || ['host','unassigned'].includes(r.scope)) &&
      (!props.site || r.scope === props.site.id)) &&
    (!x.nextCursor || /^\d+\.[\w-]{43}$/.test(x.nextCursor))
}
async function load(stack = [''], n = 0) {
  controller?.abort()
  const {signal} = controller = new AbortController()
  pending.value = true
  data.value = undefined
  error.value = ''
  cursors.value = stack
  retention.value = n
  try {
    if (props.site && !validID(props.site.id)) throw new Error()
    const cursor = stack.at(-1)
    let path = props.disk ? 'server/backup-capacity' : n ? 'server/retention?keep=' + n : scope.value + '/catalogue'
    if (cursor) path += (n ? '&' : '?') + 'cursor=' + encodeURIComponent(cursor)
    const x = await request(path, signal)
    signal.throwIfAborted()
    if (props.disk ? ![x.dataFree,x.dataReserve,x.backupFree,x.backupReserve].every(Number.isSafeInteger) : !validPage(x)) throw new Error()
    data.value = x
  } catch (e) {
    if (signal.aborted) return
    failure(e)
    error.value = props.disk ? 'Capacity unavailable.' : 'The list changed or could not be read. Refresh to start again.'
  } finally {
    if (!signal.aborted) pending.value = false
  }
}
watch([() => props.site, () => props.disk], () => load(), {immediate:true})
function time(at) {
  if (!at) return 'Time unknown'
  const mins = Math.max(0, Math.floor((Date.now()-Date.parse(at))/60000))
  const age = mins < 60 ? mins+' min' : mins < 1440 ? Math.floor(mins/60)+' h' : Math.floor(mins/1440)+' d'
  return at.slice(0,19).replace('T',' ')+' UTC · '+age+' ago'
}
const bytes = n => n.toLocaleString()+' bytes'
</script>
<template>
  <section class="catalogue">
    <!-- Above the archive list, which can run to a full page. -->
    <form v-if="!site && !disk" class="retention" @submit.prevent="load([''], Number(keep))">
      <h3>Local backup clean-up</h3>
      <p>See which older local archives could be removed on this server. This is a preview. Nothing is deleted.</p>
      <div class="row wrap">
        <label for="keep-local">Keep per scope</label>
        <UInput id="keep-local" type="number" required min="2" max="999" step="1" v-model="keep" />
        <UButton class="btn" color="neutral" type="submit" :disabled="pending">Preview retention</UButton>
      </div>
    </form>
    <div class="between wrap">
      <h3>{{ disk ? 'Capture capacity' : retention ? 'Local retention' : 'Archives and attempts' }}</h3>
      <UButton class="btn smallbtn" variant="outline" color="neutral" :loading="pending" @click="load()">
        {{ disk ? 'Check disk again' : retention ? 'Back to history' : 'Refresh history' }}
      </UButton>
    </div>
    <p v-if="error" role="alert">{{ error }}</p>
    <template v-if="disk">
      <template v-if="data">
        <p>{{ data.ready ? 'Initial space check passed' : 'Insufficient space for capture' }} · {{ data.shared ? 'Shared device' : 'Separate devices' }}</p>
        <p v-for="key of ['data','backup']" :key="key">
          {{ key==='data' ? 'Data' : 'Backups' }} · {{ bytes(data[key+'Free']) }} free · {{ bytes(data[key+'Reserve']) }} reserve
        </p>
      </template>
    </template>
    <template v-else>
      <template v-if="data">
        <p v-if="retention">Keeping {{ retention }} per scope would make {{ data.total }} local archives eligible for removal. Nothing is deleted here. Remote objects and private recovery sets have independent lifetimes.</p>
        <p v-else>{{ places.length ? 'Destinations: ' + places.map((d) => d.name).join(', ') : 'Off-site destination ' + data.destination }}. Past transfers do not prove current availability. Checking ciphertext does not prove a restore.</p>
        <div v-if="!retention && places.length" class="row">
          <UButton class="btn" color="neutral" @click="act(site?'site-backup-offsite':'host-backup',undefined,true)">Back up and send off-site</UButton>
        </div>
        <p v-if="site">To see which older archives could be removed, open
          <UButton class="link" variant="link" color="neutral" @click="$emit('retention')">Server recovery points</UButton>.
        </p>
        <template v-for="(rows,key) in groups" :key="key">
          <h4 v-if="key">{{ key==='host' ? 'Full server' : key }}</h4>
          <details v-for="r in rows" :key="r.kind+r.id+(r.skipped||'')">
            <summary><strong>{{ r.kind }} · {{ r.state }}</strong> · #{{ r.id.slice(0,8) }} · {{ time(r.at) }}</summary>
            <p>{{ r.scope }} · {{ r.id }}</p>
            <p v-if="r.jobId">Job {{ r.jobId }}</p>
            <p v-if="r.skipped">Skipped {{ r.skipped }}</p>
            <div class="row wrap" v-if="!retention && r.kind==='archive' && r.state==='present'">
              <UButton class="btn" color="neutral" @click="act(site?'site-verify':'host-verify',r.id)">Verify ciphertext</UButton>
              <UButton class="btn" color="neutral" :disabled="!places.length" @click="act(site?'site-push':'host-push',r.id)">Send off-site</UButton>
            </div>
            <p v-if="r.bytes != null">{{ bytes(r.bytes) }}</p>
            <p v-if="r.finished">Finished {{ time(r.finished) }}</p>
            <p v-if="r.archive">Archive {{ r.archive }}</p>
            <p v-if="r.reason">{{ copyProblem(r.reason) }}</p>
            <p v-if="r.retryOf">Retry of {{ r.retryOf }}</p>
            <p v-if="r.checkedAt">Ciphertext check {{ r.check }} · {{ time(r.checkedAt) }}</p>
            <p v-if="r.sentAt">Off-site copy verified · {{ time(r.sentAt) }}</p>
          </details>
        </template>
        <div class="between wrap">
          <span>Page {{ cursors.length }} · {{ data.total }} records</span>
          <div class="row">
            <UButton class="btn smallbtn" color="neutral" :disabled="cursors.length===1" @click="load(cursors.slice(0,-1),retention)">Previous</UButton>
            <UButton class="btn smallbtn" color="neutral" :disabled="!data.nextCursor" @click="load([...cursors,data.nextCursor],retention)">Next</UButton>
          </div>
        </div>
      </template>
    </template>
  </section>
</template>
<style scoped>
.catalogue { margin-top: 1.5rem; display: grid; gap: .8rem; overflow-wrap: anywhere; }
.catalogue .retention { display: grid; gap: .6rem; padding-bottom: 1.2rem; border-bottom: 1px solid var(--line); }
.catalogue label { margin: 0; }
.catalogue summary { cursor: pointer; padding-block: .6rem; }
.catalogue details { border-bottom: 1px solid currentColor; border-color: color-mix(in srgb,currentColor 14%,transparent); }
.catalogue p { font-size: .875rem; margin: .25rem 0; }
</style>
