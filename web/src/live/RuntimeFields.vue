<script setup>
import { computed } from 'vue'
const props=defineProps({verb:String, runtime:Object, fields:Object})
const worker=props.verb.startsWith('worker-')
const options=computed(()=>props.runtime.definitions?.filter(d=>d.role===(worker?'worker':'scheduler')) || [])
const definition=computed(()=>options.value.find(d=>d.id===props.fields.definitionId))
</script>

<template>
  <template v-if="verb==='env-set'">
    <label>Name
      <UInput v-model="fields.name" class="controlField" variant="none" required :readonly="!!runtime.row" autocapitalize="off" spellcheck="false" />
    </label>
    <label>Type
      <USelect v-model="fields.kind" class="ksSelect" aria-label="Variable type" :disabled="runtime.row?.secret"
        :items="[{label:'Secret',value:'secret'},{label:'Setting',value:'setting'}]" :ui="{content:'ksChoices'}"/>
    </label>
    <label>New value
      <UInput v-model="fields.value" class="controlField" variant="none" @input="fields.empty=false" type="password" autocomplete="new-password" />
    </label>
    <UCheckbox class="choice" v-if="!fields.value" v-model="fields.empty" label="Save an empty value" />
    <small>One line, up to 2,048 UTF-8 bytes. The encoded request must fit in 4,096 bytes. For larger values use the CLI.</small>
  </template>
  <template v-else>
    <label v-if="worker">Group name
      <UInput v-model="fields.group" class="controlField" variant="none" required :readonly="!!runtime.row" autocapitalize="off" spellcheck="false"/>
    </label>
    <template v-if="verb.endsWith('-enable')">
      <label>Command
        <USelect v-model="fields.definitionId" class="ksSelect" aria-label="Command" placeholder="Choose a command"
          :items="options.map(d=>({label:d.label,value:d.id}))" :ui="{content:'ksChoices'}"/>
      </label>
      <label v-if="definition?.fields?.queues==='queue-list'">Queues in priority order
        <UInput v-model="fields.queues" class="controlField" variant="none" placeholder="high,default" autocapitalize="off" spellcheck="false" />
        <small>Leave blank for the Laravel default, or enter up to four comma-separated names with no spaces.</small>
      </label>
      <label>Drain limit in seconds
        <UInput v-model="fields.drainSeconds" class="controlField" variant="none" type="number" min="1" max="60" required/>
      </label>
      <small v-if="definition?.id==='laravel-queue-v1'">Graceful shutdown requires PHP’s pcntl extension. Without it, a drain may hit the timeout.</small>
      <small v-if="definition?.id==='laravel-scheduler-v1'">Keelstead waits for scheduled tasks, including background tasks. If the limit expires, the scheduler keeps running and the change waits for a retry.</small>
    </template>
    <label v-if="worker">Replicas
      <UInput v-model="fields.replicas" class="controlField" variant="none" type="number" min="1" max="32" required/>
    </label>
  </template>
</template>
