<script setup>
import { computed } from 'vue'
const props=defineProps({verb:String, runtime:Object, fields:Object})
const worker=props.verb.startsWith('worker-')
const options=computed(()=>props.runtime.definitions?.filter(d=>d.role===(worker?'worker':'scheduler')) || [])
const definition=computed(()=>options.value.find(d=>d.id===props.fields.definitionId))
</script>

<template>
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
