<script setup>
import {computed,ref,watch} from 'vue'
import {submitted} from './access.js'
import {utcTime} from './project.js'
import {managedWarning,standardWarning} from './wordpress.js'
import AdministratorPassword from './AdministratorPassword.vue'
import WordPressModes from './WordPressModes.vue'
import WordPressChanges from './WordPressChanges.vue'
import OperatorFields from './OperatorFields.vue'
import TaskDialog from './TaskDialog.vue'
const props=defineProps({model:Object, info:Object, sample:Boolean,denied:Boolean})
const emit=defineEmits(['action','queue','open','review','stage','reset','remove','activate'])
const m=computed(()=>props.model)
const mode=ref(props.info.mode)
const prompt=ref('')
const password=ref()
const locked=computed(()=>props.denied || !m.value || props.info.project || m.value.loading || !!m.value.readError || m.value.busy)
const automatic='Install security releases automatically'
const reset='Set a new password'
function ask(title) {
  emit('reset')
  prompt.value=title
}
function save(event) {
  if(prompt.value===reset){
    const operator=event.currentTarget.elements.password
    emit('action','password',{password:operator.value,adminPassword:password.value.value()})
    operator.value=''
    return
  }
  const action=prompt.value===automatic?'automatic':prompt.value==='Review'?'apply':'mode'
  emit('action',action,{...submitted(event),mode:mode.value})
}
watch(()=>props.info.mode,value=>mode.value=value)
watch(()=>m.value?.done,done=>{if(done){password.value?.clear();prompt.value=''}})
function review() {
  if(props.info.mode==='Managed') emit('review')
  else ask('Review')
}
function choose(group,item,action) {
  emit('queue',{group,item,action})
}
</script>
<template>
  <section class="card pad bottom wpPanel">
    <div class="between wrap">
      <h2>WordPress {{info.version}}</h2>
      <div v-if="info.next" class="row wrap">
        <span>{{info.next}} available</span>
        <UButton variant="link" class="btn" :disabled="locked" @click="info.mode==='Standard' ? $emit('review',info) : choose('WordPress',info,'Update')">Update</UButton>
      </div>
    </div>
    <p v-if="denied">Your role cannot do this.</p>
    <p v-else-if="!m">Not connected yet</p>
    <p v-else-if="m.loading" role="status">Loading…</p>
    <p v-else-if="m.readError" role="alert" class="red">{{m.readError}}</p>
    <template v-else>
      <p v-if="info.project" class="banner">Change plugins in your project. Otherwise the next deployment undoes it.</p>
      <div>
        <USwitch class="rSwitch" :label="automatic" :model-value="info.automatic" :disabled="locked || info.copy" @update:model-value="ask(automatic)"/>
        <small>After a backup, and only if the site still answers.</small>
      </div>
      <dl><div v-for="key in ['Title','Administrator','Email','Multisite']" :key="key"><dt>{{key}}</dt><dd>{{info[key] || '—'}}</dd></div></dl>
      <div class="between wrap"><span>Change them in wp-admin.</span>
        <UButton class="btn" variant="link" :disabled="locked" @click="ask(reset)">{{reset}}</UButton>
      </div>
      <p>This site sends no mail by itself. Add an SMTP plugin.</p>
      <template v-if="!info.project">
        <WordPressModes v-model="mode" :disabled="locked"/>
        <UButton class="btn" variant="link" :disabled="locked || mode===info.mode || !!m.changes.length" @click="ask('Change to '+mode)">Change</UButton>
      </template>
      <div class="between wrap">
        <UButton variant="link" class="btn" :disabled="m.busy || m.checking" @click="$emit('action','check')">Check for updates</UButton>
        <small>{{m.checking?'Checking…':m.checkProblem || (info.checked?utcTime(info.checked):'')}}</small>
      </div>
      <section v-for="group in ['Plugins','Themes']" :key="group" class="wpGroup" :aria-label="group">
        <div class="between wrap"><h3>{{group}}</h3><div class="row wrap">
          <UButton class="btn" variant="link" :disabled="locked" @click="$emit('open',group)">Add</UButton>
          <UButton class="btn" variant="link" :disabled="locked || !info[group].some(x=>x.next && x.source)" @click="info[group].filter(x=>x.next && x.source).forEach(item=>choose(group,item,'Update'))">Update all</UButton>
        </div></div>
        <p v-if="!info[group].length" class="empty">—</p>
        <div v-for="item in info[group]" :key="item.id" class="between wrap wpItem">
          <div><strong>{{item.name}}</strong> {{item.version}} <span v-if="item.next">→ {{item.next}}</span>
            <small>{{item.active?'Active':'Inactive'}}</small>
            <small v-if="item.own">Send a new ZIP to update it.</small>
          </div>
          <div class="row wrap">
            <UButton class="link" variant="link" :disabled="locked || !item.next || !item.source" @click="choose(group,item,'Update')">Update</UButton>
            <UButton v-if="group==='Plugins' || !item.active" class="link" variant="link" :disabled="locked" @click="choose(group,item,item.active?'Deactivate':'Activate')">{{item.active?'Deactivate':'Activate'}}</UButton>
            <UButton v-if="group==='Plugins' || !item.active" class="link red" variant="link" :disabled="locked" @click="choose(group,item,'Remove')">Remove</UButton>
          </div>
        </div>
      </section>
      <div v-if="m.changes.length" class="between wrap taskReview">
        <strong>{{m.changes.length}} {{m.changes.length===1?'change':'changes'}}</strong>
        <div class="row wrap">
          <UButton variant="link" class="btn" :disabled="locked" @click="$emit('stage')">Try in staging</UButton>
          <UButton variant="link" class="primary" :disabled="locked" @click="review">Review</UButton>
        </div>
      </div>
      <p v-if="m.done" role="status">{{m.done}}</p>
      <p v-if="m.error && !prompt" role="alert" class="red">{{m.error}}</p>
      <TaskDialog v-if="prompt" :title="prompt" :busy="m.busy" :error="m.error"
        :submit="prompt==='Review'?'Deploy':prompt===automatic?(info.automatic?'Disable':'Enable'):'Save changes'"
        :disabled="prompt==='Review' && !m.changes.length" @submit="save" @close="prompt='';$emit('reset')">
        <template v-if="prompt==='Review'">
          <p>A backup runs first. Then the changes are made on the live site.</p>
          <WordPressChanges :changes="m.changes" :busy="m.busy" @remove="$emit('remove',$event)" @activate="(...args)=>$emit('activate',...args)"/>
        </template>
        <template v-else>
          <AdministratorPassword v-if="prompt===reset" ref="password"/>
          <template v-else-if="prompt!==automatic">
            <p>{{mode==='Managed'?managedWarning:standardWarning}}</p>
            <div v-if="mode==='Managed' && info.changed?.length" class="banner">
              <strong>These files were changed</strong><p v-for="path in info.changed" :key="path">{{path}}</p>
            </div>
          </template>
          <OperatorFields :sample="sample"/>
        </template>
      </TaskDialog>
    </template>
  </section>
</template>
<style scoped>
.wpPanel {display:grid; grid-template-columns:minmax(0,1fr); gap:16px; overflow-wrap:anywhere}
.wpPanel small {display:block;color:var(--sub);margin-top:4px}
.wpPanel button {justify-self:start}
.wpGroup {max-width:none;margin:0;padding:14px 0 0}
.wpItem {padding-top:14px}
.wpGroup,.wpItem {border-top:1px solid var(--line)}
.wpItem {margin-top:12px}
.wpPanel .between {gap:12px}
</style>
