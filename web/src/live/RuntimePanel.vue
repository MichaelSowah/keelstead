<script setup>
import { computed, inject, ref, watch } from 'vue'
import { request } from '../api'
import RecordTable from '../../dashboard/RecordTable.vue'
import ListPager from '../ListPager.vue'

const props = defineProps({ site: Object, title: String })
const act = inject('runtimeAction')
const failure = inject('deploymentFailure')
const scheduler = props.title === 'Scheduler'
const page = ref(1), size = ref(25), data = ref(), problem = ref(''), detail = ref()
let signal
watch([() => props.site, page, size], async ([s,n,count], _, cleanup) => {
  const controller = new AbortController()
  cleanup(() => controller.abort())
  const current = signal = controller.signal
  data.value = detail.value = undefined
  problem.value = ''
  try {
    const x = await request('environments/'+s.id+'/processes?page='+n+'&size='+count, current)
    current.throwIfAborted()
    if (!x || !Array.isArray(x.groups) || !Array.isArray(x.definitions) || !x.scheduler) throw new Error()
    data.value = x
    if (n>1 && x.total <= (n-1)*count) page.value=1
  } catch (e) {
    if (!current.aborted) { failure(e); problem.value='Could not load this panel. Refresh the site and try again.' }
  }
}, { immediate: true })
async function inspect(group) {
  const current = signal
  detail.value = undefined
  try {
    const x=await request('environments/'+props.site.id+'/processes?group='+encodeURIComponent(group),current)
    current.throwIfAborted()
    detail.value=x.groups[0]
  } catch(e) {
    if (!current.aborted) { failure(e); problem.value='Slot details unavailable. Refresh this page.' }
  }
}
const disabled = computed(()=> !data.value?.eligible || props.site.staging)
function open(action,row) {
  if (!disabled.value) act(props.site, action, {row, definitions:data.value.definitions})
}
const button = (name, fn, disabled=false) => ({name, fn, attrs:{disabled}})
const records = computed(() => {
  const x=data.value
  const groups=scheduler?[x.scheduler]:x.groups
  return { headers:scheduler?['Command','Ownership','Drain limit','State']:['Group','Replicas','Drain limit','State'],
    empty:'No worker groups configured.',
    rows:groups.map(g=>{
      const name=x.definitions.find(d=>d.id===g.definitionId)?.label || 'Custom command'
      const locked=disabled.value || !g.desired
      const count=g.state==='suspended' ? g.savedReplicas+' saved' : g.running+' / '+g.desired+(g.unknown?' · '+g.unknown+' unknown':'')+(g.draining?' · '+g.draining+' draining':'')
      const status=g.state==='shortfall'?'Attention':g.state[0].toUpperCase()+g.state.slice(1)
      return {cells:[scheduler ? g.state==='disabled'?'No scheduler':name : {name:g.group,sub:name},
          scheduler ? x.owner==='active'?'Active release':x.owner==='conflict'?'Conflict':'No owner':count,
          g.drainSeconds?g.drainSeconds+' s':'—',{pill:status}],
        actions:scheduler ? [g.state==='disabled' ? button('Enable',()=>open('scheduler-enable'),disabled.value||x.stopped):
          button('Disable',()=>open('scheduler-disable',g),locked)] : [
          button('Slots',()=>inspect(g.group),g.state==='suspended'),
          button('Scale',()=>open('worker-scale',g),locked),
          button('Disable',()=>open('worker-disable',g),locked),
          button('Force',()=>act(props.site,'force'))]}
    })}
})
</script>

<template>
  <p v-if="problem" class="banner" role="alert">{{ problem }}</p>
  <p v-if="!data && !problem" class="empty" role="status">Reading {{ title }}…</p>
  <template v-if="data">
    <div class="pad between wrap">
      <p v-if="disabled">Processes require a production container with an active release and no private candidate.</p>
      <p v-else-if="data.stopped">Start the site before adding processes or increasing replicas.</p>
      <p v-else-if="scheduler">{{ data.scheduler.state==='blocked' ? 'Waiting for worker '+data.blocker : 'One scheduler per production site.' }}</p>
      <p v-else>Running / desired replicas. Inspect slots before changing the target.</p>
      <UButton v-if="!scheduler" class="btn" color="neutral" variant="link" :disabled="disabled || data.stopped" @click="open('worker-enable')">New group</UButton>
    </div>
    <RecordTable :records="records" @action="a=>a.fn()" />
    <div v-if="detail" class="pad">
      <strong>{{ detail.group }} · Slots</strong>
      <p v-for="slot of detail.slots" :key="slot.slot">#{{ slot.slot }} · {{ slot.state }}</p>
    </div>
    <ListPager v-if="!scheduler && data.total>25" kind="Group" :number="page" :size="size" :total="data.total"
      @go="page=$event" @resize="size=$event;page=1"/>
    <p v-if="data.groups.some(g=>g.state==='suspended')" class="pad">Restored processes are suspended. Resume them from the CLI after cutover.</p>
  </template>
</template>
