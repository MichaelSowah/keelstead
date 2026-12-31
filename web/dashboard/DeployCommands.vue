<script setup>
import { databaseNote, finishedNote } from './commands.js'
defineProps({ docker:Boolean, commands: Array, approved: Boolean, backup: Boolean, database: String, listed: Boolean })
defineEmits(['include', 'backup', 'review'])
</script>
<template>
  <section class="taskGap">
    <h3>Commands</h3>
    <p v-if="database">
      Database · <strong>{{ database }}</strong>
    </p>
    <p v-else>{{ databaseNote(listed) }}</p>
    <p v-if="!approved" class="banner">
      Confirm these commands with your password before they run again.
      <UButton type="button" variant="link" class="link" @click="$emit('review')">Open Deployments → Commands</UButton>
    </p>
    <p v-if="!commands.length">No commands saved.</p>
    <template v-for="(cmd, i) in commands" :key="i">
    <UCheckbox
      :disabled="!approved||cmd.fileCommand"
      :model-value="cmd.include"
      :label="(cmd.fileCommand?'File command '+cmd.position:cmd.migration ? 'Migration' : 'Command ' + cmd.position) + ' · ' + cmd.text"
      @update:model-value="$emit('include', i, $event)"
    />
    <small v-if="cmd.finished && cmd.include" role="status">{{ finishedNote(cmd.text, { choose: true }) }}</small>
    </template>
    <UCheckbox
      :label="docker?'Back up the site before updating':'Back up first'"
      :disabled="commands.some((c) => c.migration && c.include)"
      :model-value="backup"
      @update:model-value="$emit('backup', $event)"
    />
    <small v-if="commands.some((c) => c.migration && c.include)"
      >Required for migrations. Changes to the database stay after a rollback.</small
    >
  </section>
</template>
