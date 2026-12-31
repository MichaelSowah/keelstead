<script setup>
import { ref } from 'vue'
import { submitted } from './access.js'
import TaskDialog from './TaskDialog.vue'
import OperatorFields from './OperatorFields.vue'
import ProgramStart from './ProgramStart.vue'
const props=defineProps({program:Object, project:Object, version:String, state:Object, blocked:Boolean, sample:Boolean})
const emit=defineEmits(['version','save','reset'])
const command=ref(null)
function save(event) {
  if(props.program.validate(command.value, props.project) || props.blocked) return
  emit('save',{startCommand:command.value.trim(),...submitted(event)})
}
</script>
<template>
  <div v-for="(label,i) in [program.name+' version','Start command']" :key="label">
    <dt>{{label}}</dt>
    <dd>
      {{project ? (i ? project.startCommand : version || '—') : 'Set by the image'}}
      <small v-if="program.built && !i && project">Set by your build.</small>
      <UButton v-if="!program.built || i || !project" variant="link" class="link" :aria-label="'Change '+label" :disabled="!project||!state||!!project.locked||blocked"
        @click="i ? (emit('reset'),command=project.startCommand) : emit('version')">Change</UButton>
      <small v-if="!state && project">Not connected yet</small>
    </dd>
  </div>
  <TaskDialog v-if="command!==null" title="Change start command" submit="Deploy" :busy="state.busy"
    :disabled="blocked || command.trim()===project.startCommand || !!program.validate(command, project)"
    :done="state.done" :error="state.error" @submit="save" @close="command=null">
    <ProgramStart :program="program" :result="program.name === 'Node.js' ? undefined : project" v-model="command" :disabled="state.busy"/>
    <div class="taskReview">
      <p>{{project.startCommand}} → {{command}}</p>
      <p>A new version of the same files. If it does not start, the current one stays online.</p>
    </div>
    <OperatorFields :sample="sample"/>
  </TaskDialog>
</template>
