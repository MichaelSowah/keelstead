<script setup>
// The commands that run before a version goes online, as its review lists them.
// Without choose they are only shown.
defineProps({ review: Object, choose: Boolean, disabled: Boolean })
defineEmits(['include'])
</script>
<template>
  <section>
    <h3>Commands</h3>
    <p v-if="!review.approved" class="caution">Confirm these commands with your password before they run again, under Deployments → Commands.</p>
    <p v-else>They run before this version goes online. If one fails, it does not go online.</p>
    <template v-if="choose">
      <UCheckbox v-for="cmd in review.commands" :key="cmd.position" class="choice" :disabled="disabled || !review.approved" :model-value="cmd.include"
        :label="(cmd.migration ? 'Migration' : 'Command ' + cmd.position) + ' · ' + cmd.text" @update:model-value="$emit('include', cmd.position, $event)" />
    </template>
    <p v-for="cmd in choose ? [] : review.commands" :key="cmd.position">{{ cmd.migration ? 'Migration' : 'Command ' + cmd.position }} · <code>{{ cmd.text }}</code></p>
    <p v-if="review.retryMigration" class="caution">The previous migration failed or its result is unknown. Check your database before trying again.</p>
  </section>
</template>
<style scoped>
code { overflow-wrap: anywhere; white-space: pre-wrap; }
</style>
