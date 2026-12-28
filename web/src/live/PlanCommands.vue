<script setup>
import { finishedNote } from '../../dashboard/commands.js'
// The commands that run before a version goes online, as its review lists them.
// Without choose they are only shown.
defineProps({ review: Object, choose: Boolean, promotion: Boolean, disabled: Boolean })
defineEmits(['include'])
// A command that creates files always runs. It has its own numbers.
const name = (cmd) => cmd.migration ? 'Migration' : (cmd.fileCommand ? 'File command ' : 'Command ') + cmd.position
</script>
<template>
  <section>
    <h3>Commands</h3>
    <p v-if="!review.approved" class="caution">Confirm these commands with your password before they run again, under Deployments → Commands.</p>
    <p v-else>They run before this version goes online. If one fails, it does not go online.</p>
    <template v-if="choose">
      <template v-for="cmd in review.commands" :key="name(cmd)">
      <UCheckbox class="choice" :disabled="disabled || !review.approved || cmd.fileCommand" :model-value="cmd.include"
        :label="name(cmd) + ' · ' + cmd.text" @update:model-value="$emit('include', cmd.position, $event)" />
      <small v-if="cmd.finished && cmd.include">{{ finishedNote(cmd.text, { choose }) }}</small>
      </template>
    </template>
    <p v-for="cmd in choose ? [] : review.commands" :key="name(cmd)">{{ name(cmd) }} · <code>{{ cmd.text }}</code><small v-if="cmd.finished"><br />{{ finishedNote(cmd.text, { promotion }) }}</small></p>
    <p v-if="review.retryMigration" class="caution">The previous migration failed or its result is unknown. Check your database before trying again.</p>
  </section>
</template>
<style scoped>
code { overflow-wrap: anywhere; white-space: pre-wrap; }
</style>
