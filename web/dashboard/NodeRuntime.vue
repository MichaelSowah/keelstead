<script setup>
import { ref } from 'vue'
import { submitted } from './access.js'
import TaskDialog from './TaskDialog.vue'
import OperatorFields from './OperatorFields.vue'
import NodeStart from './NodeStart.vue'
import {nodeCommandError} from './nodeBuild.js'
const props=defineProps({project:Object, version:String, state:Object, blocked:Boolean, sample:Boolean})
const emit=defineEmits(['version','save','reset'])
const command=ref(null)
function save(event) {
  if(nodeCommandError(command.value) || props.blocked) return
  emit('save',{startCommand:command.value.trim(),...submitted(event)})
}
</script>
<template>
  <div v-for="(label,i) in ['Node.js version','Start command']" :key="label">
    <dt>{{label}}</dt>
    <dd>
      {{project ? (i ? project.startCommand : version) : 'Set by the image'}}
      <UButton variant="link" class="link" :aria-label="'Change '+label" :disabled="!project||!state||!!project.locked||blocked"
        @click="i ? (emit('reset'),command=project.startCommand) : emit('version')">Change</UButton>
      <small v-if="!state && project">Not connected yet</small>
    </dd>
  </div>
  <TaskDialog v-if="command!==null" title="Change start command" submit="Deploy" :busy="state.busy"
    :disabled="blocked || command.trim()===project.startCommand || !!nodeCommandError(command)"
    :done="state.done" :error="state.error" @submit="save" @close="command=null">
    <NodeStart v-model="command" :disabled="state.busy"/>
    <div class="taskReview">
      <p>{{project.startCommand}} → {{command}}</p>
      <p>A new version of the same files. If it does not start, the current one stays online.</p>
    </div>
    <OperatorFields :sample="sample"/>
  </TaskDialog>
</template>
