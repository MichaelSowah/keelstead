<script>
import { useDashboard } from './context.js'
export default { setup: useDashboard }
</script>
<template>
  <template v-if="s.page === 'Backups'">
    <div role="alert" class="issue card pad bottom" v-if="s.error?.site === curr.id">
      <div class="row">
        <Icon name="triangle-alert" />
        <h2>{{ s.error.copy[0] }}</h2>
        <b v-if="Number(s.error.key)">{{ s.error.key }}</b>
      </div>
      <p>{{ s.error.copy[1] }}</p>
      <p v-if="s.error.key === '409'">Requested r{{ s.error.requested ?? curr.rev - 1 }} · Current r{{ curr.rev }}</p>
      <p v-if="['offline', 'retry'].includes(s.error.key)">Request {{ s.error.request }}</p>
      <strong v-if="s.error.key === '429'">
        Available in {{ Math.floor(s.remaining / 60) }}:{{ String(s.remaining % 60).padStart(2, '0') }}
      </strong>
      <UButton v-if="s.live && ['retry','issue'].includes(s.error.key)" variant="link" class="btn" @click="checkConnection()">
        {{ s.error.key === 'retry' ? 'Reconnect' : 'Check connection' }}
      </UButton>
      <UButton variant="link" color="neutral" v-if="s.error.key !== '429'" class="btn gap" :disabled="s.rights?.readOnly" :title="s.rights?.readOnly?'Your role cannot do this.':undefined" @click="resolveError">
        {{ s.error.copy[2] }}
      </UButton>
    </div>
    <div v-if="curr.capture && s.error?.site !== curr.id" class="card pad bottom">
      <div class="between">
        <h2>Backup progress</h2>
        <span role="status" class="badge">{{ curr.capture.state }}</span>
      </div>
      <div class="track" :class="curr.capture.state">
        <i></i>
        <i></i>
        <i></i>
      </div>
      <p>
        {{
          curr.capture.summary ||
          (curr.capture.done
            ? 'Capture succeeded. Verification is separate.'
            : curr.capture.state === 'Waiting'
              ? 'Waiting for the backup slot. This request may delay later changes.'
              : 'Copying application data. Changes to this site may wait until the copy finishes.')
        }}
      </p>
      <dl>
        <div>
          <dt>Job ID</dt>
          <dd>{{ uuid(curr.capture.id) }}</dd>
        </div>
        <div>
          <dt>Revision</dt>
          <dd>r{{ curr.capture.revision }}</dd>
        </div>
      </dl>
      <UButton
        variant="link"
        color="neutral"
        class="btn"
        v-if="!curr.capture.done"
        @click="s.live ? checkCapture(curr) : note('Latest job state · ' + curr.capture.state)"
      >
        Check again
      </UButton>
      <UButton variant="link" color="neutral" v-else class="link" @click="go('Overview', curr)">
        Return to overview
        <Icon name="arrow-right" />
      </UButton>
    </div>
    <div class="card pad bottom">
      <h2>Last backup</h2>
      <p>
        {{ when(curr.age) }}
        <span v-if="curr.age !== null">· {{ stamp(curr.age) }}</span>
      </p>
    </div>
  </template>
</template>
