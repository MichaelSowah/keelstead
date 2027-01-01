<script setup>
import {ref,computed} from 'vue'
import {metrics,delayText,destinations} from './alerts.js'
import {localTime,takeFields} from './team.js'
import {vFocusFirst} from './focusFirst.js'
import ConfirmFields from './ConfirmFields.vue'
const props=defineProps({model:Object,code:Boolean})
const emit=defineEmits(['notifications'])
const cols=['Metric','Threshold','Now','Destination','Status','Last alert']
const draft=ref(),action=ref('')
const choices=computed(()=>destinations(props.model))
function edit(type,row){
  props.model.reset()
  if(!choices.value.length&&type!=='Remove')return emit('notifications')
  action.value=type
  draft.value=row?{...row}:{Metric:'CPU',Threshold:90,Destination:choices.value[0],Status:'Enabled'}
}
async function save(e){
  if(await props.model.save('Alerts',action.value,{rule:draft.value,...takeFields(e.currentTarget)}))draft.value=null
}
</script>
<template>
  <p v-if="model?.loading" class="pad">Loading…</p>
  <p v-else-if="model?.readError" class="pad red">{{model.readError}}</p>
  <form v-else-if="draft" class="pad adminForm" v-focus-first @submit.prevent="save">
    <fieldset :disabled="!!model.busy">
      <h3>{{action}} · {{draft.Metric}}</h3>
      <div v-if="action!=='Remove'" class="pair">
        <label class="taskField">Metric<select class="taskInput" v-model="draft.Metric"><option v-for="v in metrics">{{v}}</option></select></label>
        <label class="taskField">Threshold<input class="taskInput" name="threshold" required type="number" min="0" step="any" :max="draft.Metric==='Load average'?undefined:100" v-model.number="draft.Threshold"/>
          <small>{{delayText(draft.Metric)}}</small></label>
        <label class="taskField">Destination<select class="taskInput" v-model="draft.Destination"><option v-for="v in choices">{{v}}</option></select></label>
        <label class="taskField">Status<select class="taskInput" v-model="draft.Status"><option>Enabled</option><option>Disabled</option></select></label>
      </div>
      <ConfirmFields :password="false" :code="code"/>
      <p v-if="model.error" role="alert" class="red">{{model.error}}</p>
      <div class="row"><UButton type="button" variant="link" class="btn" @click="draft=null">Cancel</UButton>
      <UButton type="submit" variant="link" :class="action==='Remove'?'btn red':'primary'" :loading="!!model.busy">{{action==='Remove'?'Remove':'Save'}}</UButton></div>
    </fieldset>
  </form>
  <template v-else>
    <div class="pad row wrap">
      <UButton class="primary" variant="link" :disabled="!model" @click="edit('Add alert')">Add alert</UButton>
      <small v-if="!model">Not connected yet</small><span role="status" v-else-if="model.section==='Alerts'">{{model.done}}</span>
    </div>
    <table class="adminList">
      <thead><tr><th v-for="c in cols">{{c}}</th><th>Actions</th></tr></thead>
      <tbody><tr v-for="r in model?.rules" :key="r.id">
        <td data-label="Metric">{{r.Metric}}</td>
        <td data-label="Threshold"><div>{{r.Threshold}}{{r.Metric==='Load average'?'':'%'}}<small>{{delayText(r.Metric)}}</small></div></td>
        <td data-label="Now">{{model.now[r.Metric]}}</td>
        <td data-label="Destination">{{r.Destination||'—'}}</td><td data-label="Status">{{r.Status}}</td>
        <td data-label="Last alert">{{r.last?localTime(r.last):'Never'}}</td>
        <td class="actions"><div class="row wrap"><UButton v-for="op in ['Edit','Remove']" class="link" variant="link" @click="edit(op,r)">{{op}}</UButton></div></td>
      </tr></tbody>
    </table>
  </template>
</template>
