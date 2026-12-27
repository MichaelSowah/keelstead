<script setup>
defineOptions({ inheritAttrs: false })
defineProps({
  enabled: Boolean,
  rows: Array,
  busy: Boolean,
  loading: Boolean,
  error: String,
  connected: Boolean
})
defineEmits(['action'])
</script>
<template>
  <section class="pad" :class="$attrs.class">
    <div class="between wrap">
      <h2>Registry credentials</h2>
      <UButton
        class="btn smallbtn"
        variant="link"
        :disabled="!connected || !enabled || loading || busy"
        :title="!connected ? 'Not connected yet' : undefined"
        @click="$emit('action', 'add')"
        ><Icon name="plus" :size="15" /> Add credential</UButton
      >
    </div>
    <p v-if="!connected" class="taskHint">Not connected yet</p>
    <p v-else-if="loading" role="status">Reading registry credentials…</p>
    <template v-else>
      <p v-if="error" class="red" role="alert">{{ error }}</p>
      <div v-if="!enabled" class="banner taskGap">
        {{
          rows?.length
            ? 'These credentials are locked until you turn on two-factor login.'
            : 'Turn on two-factor login first.'
        }}
        <UButton variant="link" class="link" @click="$emit('action', 'enable')">Turn on</UButton>
      </div>
      <p v-if="!rows?.length && !error" class="taskHint taskGap">No credentials. Public images need none.</p>
      <div v-if="rows?.length" class="taskTable taskGap">
        <table>
          <thead>
            <tr>
              <th
                v-for="h in [
                  'Registry',
                  'Owner or path',
                  'User name',
                  'Added',
                  'Last check',
                  'Used by',
                  'Actions'
                ]"
              >
                {{ h }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in rows" :key="r.id">
              <td data-label="Registry">
                <strong>{{ r.registry }}</strong>
              </td>
              <td data-label="Owner or path">{{ r.owner || 'All' }}</td>
              <td data-label="User name">{{ r.username }}</td>
              <td data-label="Added">{{ r.createdAt.slice(0, 10) }} UTC</td>
              <td data-label="Last check">
                <span :class="{ red: r.lastCheck === 'refused' }">{{
                  { ok: 'Passed', refused: 'Refused', none: 'Not checked' }[r.lastCheck]
                }}</span>
              </td>
              <td data-label="Used by">
                <UButton variant="link" class="link" @click="$emit('action', 'sites', r)"
                  >{{ r.sites.length }} {{ r.sites.length === 1 ? 'site' : 'sites' }}</UButton
                >
              </td>
              <td>
                <div class="taskRow">
                  <UButton
                    v-for="op in ['Replace', 'Remove']"
                    class="link"
                    variant="link"
                    :disabled="busy || (!enabled && op === 'Replace')"
                    @click="$emit('action', op.toLowerCase(), r)"
                    >{{ op }}</UButton
                  >
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
  </section>
</template>
