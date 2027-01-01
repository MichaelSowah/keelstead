<script setup>
import {ref,computed} from 'vue'
import {vFocusFirst} from './focusFirst.js'
import {presets,portRange} from './server.js'
import {network,ipBits} from './protection.js'
import {takeFields} from './team.js'
import ConfirmFields from './ConfirmFields.vue'
const props=defineProps({model:Object,code:Boolean})
const action=ref(''),rule=ref(null),allowed=ref([])
const disabled=computed(()=>!props.model||!!props.model.busy||!!props.model.pending)
const invalid=computed(()=>rule.value&&action.value!=='Remove'&&(!portRange(rule.value.Port)||badIP.value))
const badIP=computed(()=>rule.value.Source&&!ipBits(rule.value.Source)&&!network(rule.value.Source))
function open(type,row){
  props.model.reset()
  action.value=type
  allowed.value=[]
  rule.value=row?{...row}:type==='Add rule'?{Rule:'',Preset:'Custom',Port:'',Protocol:'TCP',Family:'Both',Source:'',Action:'Allow'}:null
}
async function save(e){
  if(!invalid.value&&await props.model.save('Firewall',action.value,{...takeFields(e.currentTarget),rule:rule.value,allowed:allowed.value}))action.value=''
}
</script>
<template>
  <p v-if="model?.loading" class="pad" role="status">Loading…</p>
  <p v-else-if="model?.readError" class="red pad" role="alert">{{model.readError}}</p>
  <template v-else>
    <div class="between pad wrap">
      <USwitch class="rSwitch" label="Firewall" :model-value="!!model?.firewall" :disabled="disabled||!!action" @update:model-value="open($event?'Turn on':'Turn off')"/>
      <small v-if="!model">Not connected yet</small>
      <UButton v-if="!action" variant="link" class="primary" :disabled="disabled" @click="open('Add rule')">Add rule</UButton>
    </div>
    <form v-if="action" class="adminForm pad" v-focus-first @submit.prevent="save">
      <h3>{{action}} {{rule?.Rule}}</h3>
      <fieldset :disabled="disabled">
        <template v-if="action==='Turn on'">
          <strong>These stay open:</strong>
          <p>Web 80 and 443 · SSH {{model.ssh}}<template v-if="model.transfer"> · File transfer {{model.transfer}}</template></p>
          <p>Everything else closes, except ports of containers that you started yourself.</p>
          <div v-for="item in model.listeners" class="between wrap">
            <span>{{item.name}} · {{item.port}}</span>
            <label class="inlineChoice"><input type="checkbox" v-model="allowed" :value="item.port"/> Allow</label>
          </div>
        </template>
        <div v-if="rule&&action!=='Remove'" class="pair">
          <label class="taskField">Name<input name="Rule" class="taskInput" v-model.trim="rule.Rule" required/></label>
          <label class="taskField">Preset<select aria-label="Preset" class="taskInput" v-model="rule.Preset" @change="rule.Port=String(presets[rule.Preset]||'')">
            <option>Custom</option><option v-for="(_,name) in presets">{{name}}</option></select></label>
          <label class="taskField">Port<input class="taskInput" v-model.trim="rule.Port" placeholder="8000-8010" required/>
            <small v-if="rule.Port&&!portRange(rule.Port)" class="red">Enter a port from 1 to 65535.</small></label>
          <label v-for="[label,values] in [['Family',['IPv4','IPv6','Both']],['Protocol',['TCP','UDP']],['Action',['Allow','Deny']]]" class="taskField">
            {{label}}<select class="taskInput" :aria-label="label" v-model="rule[label]"><option v-for="v in values">{{v}}</option></select>
          </label>
          <label class="taskField">Source<input class="taskInput" v-model.trim="rule.Source" placeholder="Anywhere"/>
            <small v-if="badIP" class="red">Enter an IPv4 or IPv6 address or network.</small></label>
        </div>
        <ConfirmFields :code="code"/>
        <p v-if="model.error" role="alert" class="red">{{model.error}}</p>
        <div class="row wrap"><UButton variant="link" class="btn" type="button" @click="open('')">Cancel</UButton>
        <UButton variant="link" class="primary" type="submit" :loading="!!model.busy" :disabled="!!invalid">{{action==='Edit'?'Save':action}}</UButton></div>
      </fieldset>
    </form>
    <template v-else>
      <p class="pad" v-if="model?.section==='Firewall'&&model.done" role="status">{{model.done}}</p>
      <table class="adminList">
        <thead><tr><th v-for="label in ['Name','Port','Family','Protocol','Source','Action','Actions']">{{label}}</th></tr></thead>
        <tbody><tr v-for="r in model?.rules" :key="r.id">
          <td data-label="Name"><span>{{r.Rule}} <small v-if="r.terminal">Terminal</small></span></td>
          <td v-for="field in ['Port','Family','Protocol','Source','Action']" :data-label="field">{{r[field]||'Anywhere'}}</td>
          <td class="actions"><div class="row wrap"><UButton v-for="op in ['Edit','Remove']" variant="link" class="link" :disabled="disabled||!!r.readOnly" @click="open(op,r)">{{op}}</UButton></div></td>
        </tr></tbody>
      </table>
    </template>
    <p class="pad">The firewall of your hosting provider is separate.</p>
  </template>
</template>
