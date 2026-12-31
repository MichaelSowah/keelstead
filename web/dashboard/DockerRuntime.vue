<script setup>
import {ref,watch,computed} from 'vue'
import {stopLabel,foldersInvalid,cleanPath} from './docker.js'
import {fileSize} from './project.js'
import {submitted} from './access.js'
import OperatorFields from './OperatorFields.vue'
import TaskDialog from './TaskDialog.vue'
import DockerFolders from './DockerFolders.vue'
const props=defineProps({model:Object,source:String,sample:Boolean,blocked:Boolean})
const emit=defineEmits(['save','reset'])
const removing=ref(null)
const dialog=ref('')
const command=ref('')
const paths=ref([])
const locked=computed(()=>!props.model || props.blocked || props.model.busy || props.model.loading || !!props.model.locked)
const invalid=computed(()=>dialog.value==='Kept folders' && foldersInvalid(paths.value,props.model.image))
function open(title) {
  emit('reset')
  paths.value=[...props.model.paths]
  command.value=props.model.startCommand
  dialog.value=title
}
function save(event) {
  const field=dialog.value
  if(field==='Kept folders')return emit('save',{paths:paths.value.map(cleanPath)})
  const change=field==='Start command'?{startCommand:command.value.trim()}:field===stopLabel?{stopFirst:false}:{remove:removing.value.path}
  emit('save',{...change,...submitted(event)})
}
watch(()=>props.model?.done,value=>{if(value)dialog.value=''})
</script>
<template>
  <div><dt>Image</dt><dd>{{source || '—'}}</dd></div>
  <div>
    <dt>Start command</dt>
    <dd>{{model?.startCommand || 'Set by the image'}}
      <UButton class="link" variant="link" :disabled="locked" @click="open('Start command')">Change</UButton>
    </dd>
  </div>
  <div>
    <dt>Kept folders</dt>
    <dd>{{model?.paths.join(', ') || '—'}}
      <UButton class="link" variant="link" :disabled="locked" @click="open('Kept folders')">Edit</UButton>
    </dd>
  </div>
  <div>
    <dt>{{stopLabel}}</dt>
    <dd>
      <USwitch class="rSwitch" :aria-label="stopLabel" :model-value="!!model?.stopFirst" :disabled="locked || !model.paths.length"
        @update:model-value="on=>on?emit('save',{stopFirst:true}):open(stopLabel)"/>
      <small v-if="!model">Not connected yet</small>
      <small v-else-if="model.locked" role="status">{{model.locked}}</small>
      <small v-else-if="!dialog" role="status">{{model.error || model.done}}</small>
    </dd>
  </div>
  <div v-for="row in model?.unused" :key="row.path">
    <dt>{{row.path}}</dt>
    <dd>No longer used · {{fileSize(row.bytes)}}
      <UButton variant="link" class="link red" :disabled="locked" @click="removing=row;open('Delete folder data?')">Delete data</UButton>
    </dd>
  </div>
  <TaskDialog v-if="dialog"  :title="dialog" :disabled="invalid" :busy="model.busy" :error="model.error"
    :danger="dialog==='Delete folder data?'" :submit="dialog==='Delete folder data?'?'Delete data':'Save changes'" @close="dialog='';emit('reset')" @submit="save">
    <label v-if="dialog==='Start command'" class="taskField">Start command
      <UInput class="controlField" variant="none" v-model="command" placeholder="Set by the image"/>
    </label>
    <DockerFolders v-else-if="dialog==='Kept folders'" :paths="paths" :image="model.image" :disabled="model.busy" @change="paths=$event"/>
    <p v-else-if="dialog==='Delete folder data?'">Everything in <strong>{{removing.path}}</strong> ({{fileSize(removing.bytes)}}) will be permanently deleted.</p>
    <template v-else>
      <p>Do this only if two versions of this application can use the same data at once. Otherwise the data can be damaged.</p>
    </template>
    <OperatorFields v-if="dialog!=='Kept folders'" :sample="sample"/>
  </TaskDialog>
</template>
