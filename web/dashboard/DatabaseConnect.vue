<script setup>
import { computed, ref } from 'vue'
import CopyCommand from './CopyCommand.vue'
import FlowSelect from './FlowSelect.vue'
const props = defineProps({ database: Object, connection: Object })
const db = props.database
const mysql = db.engine.startsWith('mysql')
const users = computed(() =>
  db.users.filter((u) => u.status === 'ready' && u.permission !== 'application').map((u) => u.name)
)
const selected = ref(users.value.find((name) => name !== db.owner) || users.value[0])
</script>
<template>
  <div class="desktopConnection">
    <p>Replace the sample SSH login with yours. Run this command and leave the terminal open.</p>
    <CopyCommand :command="connection.command" />
    <p>Use these settings in your database tool. Only your computer opens a port.</p>
    <dl>
      <div>
        <dt>Host</dt>
        <dd>{{ connection.host }}</dd>
      </div>
      <div>
        <dt>Port</dt>
        <dd>{{ connection.port }}</dd>
      </div>
      <div>
        <dt>Database</dt>
        <dd>{{ connection.database }}</dd>
      </div>
      <div>
        <dt>SSL / TLS</dt>
        <dd>{{ mysql ? 'On' : 'Off or prefer' }}</dd>
      </div>
    </dl>
    <FlowSelect v-if="users.length" label="User" :items="users" v-model="selected" />
    <small v-if="selected === db.owner"
      >The owner can change tables. Add a separate user for day-to-day access.</small
    >
    <small v-if="selected"
      >Use the password you saved for {{ selected }}. If you lost it, change it in Database users.</small
    >
    <small v-else>Add a user in Database users first.</small>
  </div>
</template>
