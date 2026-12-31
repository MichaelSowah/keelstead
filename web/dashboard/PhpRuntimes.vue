<script setup>
import { ref } from 'vue'
import LockNotice from './LockNotice.vue'
import TaskDialog from './TaskDialog.vue'
defineProps({ runtime:{type:String,default:"PHP"},model: Object })
const emit = defineEmits(['install', 'use'])
const version = ref(''),
  site = ref('')
function use() {
  emit('use', site.value, version.value)
  close()
}
function close() {
  version.value = ''
  site.value = ''
}
</script>
<template>
  <div class="pad">
    <LockNotice :model="model" />
    <p>A site downloads its version by itself. This only makes the first deployment faster.</p>
    <p v-if="model?.rows.length && !model.sites.length">Create a {{runtime}} site from files first.</p>
    <p v-if="!model">Not connected yet</p>
    <p v-else-if="model.loading">Reading {{runtime}} runtimes…</p>
    <p v-else-if="model.error" role="alert" class="red">{{ model.error }}</p>
    <p v-else-if="!model.rows.length">No {{runtime}} runtimes available.</p>
    <div class="taskTable taskGap" v-if="!model || model.rows.length">
      <table>
        <thead>
          <tr>
            <th>Version</th>
            <th>Support</th>
            <th>Sites</th>
            <th>State</th>
            <th />
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in model?.rows || [{}]" :key="r.version">
            <td data-label="Version">
              <strong>{{runtime}} {{ r.version }}</strong> <small>{{ r.imageDate }}</small>
            </td>
            <td data-label="Support">
              {{
                r.supportUntil
                  ? 'Security fixes until ' +
                    new Date(r.supportUntil).toLocaleDateString('en-GB', {
                      month: 'long',
                      year: 'numeric',
                      timeZone: 'UTC'
                    })
                  : '—'
              }}
            </td>
            <td data-label="Sites">{{ r.sites?.join(', ') || '—' }}</td>
            <td data-label="State">
              {{
                { available: 'Available', installing: 'Installing…', installed: 'Installed' }[r.state] ||
                r.state
              }}<small v-if="r.error" class="red" role="alert">{{ r.error }}</small>
            </td>
            <td>
              <div class="taskRow">
                <UButton
                  class="btn smallbtn"
                  variant="link"
                  :loading="r.state === 'installing'"
                  :disabled="!model || !!model.locked || r.state !== 'available'"
                  @click="emit('install', r.version)"
                  >Install</UButton
                >
                <UButton
                  class="link"
                  variant="link"
                  :disabled="!model || !!model.locked || !model.sites.length"
                  @click="version = r.version"
                  >Use version</UButton
                >
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <TaskDialog
      v-if="version"
      :title="'Use ' + runtime + ' ' + version"
      :submit="'Open '+runtime+' version'"
      :disabled="!site || !!model.locked"
      @close="close"
      @submit="use"
    >
      <label class="taskField"
        >{{runtime}} site<select class="taskInput" v-model="site">
          <option value="">Choose a site</option>
          <option v-for="a in model.sites" :value="a.id">{{ a.name }}</option>
        </select></label
      >
    </TaskDialog>
  </div>
</template>
