<script>
import Modal from '@nuxt/ui/components/Modal.vue'
import Slideover from '@nuxt/ui/components/Slideover.vue'
import { useDashboard } from './context.js'
import ApplicationTypes from './ApplicationTypes.vue'
import AuditExport from '../src/live/AuditExport.vue'
import DeploymentDialog from '../src/live/DeploymentDialog.vue'
import ApplicationDialog from '../src/live/ApplicationDialog.vue'
export default { components: { AuditExport, ApplicationDialog, ApplicationTypes, DeploymentDialog }, setup: useDashboard,
  computed: {
    longReview() {
      const m = this.modal
      return m?.kind === 'deployment' && (m.runtime || m.action.startsWith('stage-') ||
        ['launch', 'activate', 'approve-repository', 'approve-origin'].includes(m.action))
    },
    overlayComponent() { return this.longReview ? Slideover : Modal }
  }
}
</script>
<template>
  <component
    :is="overlayComponent"
    :close="false"
    :open="!!modal"
    @update:open="
      (v) => {
        if (!v) closePanel()
      }
    "
    :title="modal?.title"
    :transition="false"
    :ui="{
      overlay: 'ksShade',
      content: [
        'ksModal', longReview ? 'reviewSide' : '',
        modal?.kind === 'create' || ['metric', 'inspect', 'code', 'diff'].includes(modal?.kind) ? 'wide' : ''
      ]
    }"
  >
    <template #content>
      <div v-if="modal" class="dialog" role="document">
        <div class="between">
          <h2 aria-live="polite">
            <Icon v-if="modal.tracking || modal.sending" name="loader" class="spin" />
            {{ modal.title }}
          </h2>
          <UButton variant="link" color="neutral" class="ic" @click="closePanel" aria-label="Close">
            <Icon name="x" />
          </UButton>
        </div>
        <template v-if="['palette', 'switch'].includes(modal.kind)">
          <UCommandPalette
            class="destinations"
            :close="false"
            :groups="results"
            :input="{ 'aria-label': 'Search destinations', variant: 'none' }"
            :placeholder="modal.kind === 'palette' ? 'Find a site or page…' : 'Search domains…'"
            :fuse="{ resultLimit: 60, fuseOptions: { keys: ['label', 'suffix'] } }"
          >
            <template #empty><p>No destinations match this search.</p></template>
          </UCommandPalette>
        </template>
        <template v-if="modal.kind === 'hosts'">
          <p>{{ s.live ? "Current server" : "This preview manages one server." }}</p>
          <UButton variant="link" color="neutral" class="guideLink" @click="go('Overview')">
            <Icon name="server" />
            <span>
              {{ s.settings.Hostname }}
              <small v-if="!s.live">Ubuntu 24.04 LTS · {{ s.settings['Server region'] }}</small>
            </span>
            <Icon name="arrow-right" />
          </UButton>
          <UButton variant="link" color="neutral" class="guideLink" @click="go()">
            <Icon name="layers" />
            All sites
            <Icon name="arrow-right" />
          </UButton>
        </template>
        <template v-if="modal.kind === 'guide'">
          <p v-if="s.live">Choose a site to check its status or review a change before submitting it.</p>
          <p v-else>Explore Keelstead with sample data. Changes made in the preview reset when you reload.</p>
          <UButton variant="link" color="neutral" class="guideLink" @click="utility('palette')">
            <Icon name="search" />
            <span>
              Find a site or page
              <small>Use ⌘ K or Ctrl K from any workspace.</small>
            </span>
            <Icon name="arrow-right" />
          </UButton>
          <UButton
            variant="link"
            color="neutral"
            class="guideLink"
            @click="
              () => {
                resetSites()
                go()
              }
            "
          >
            <Icon name="layers" />
            <span>
              Sites
              <small>Open a domain to review its revision and backups.</small>
            </span>
            <Icon name="arrow-right" />
          </UButton>
          <UButton variant="link" color="neutral" class="guideLink" @click="go('Storage & backups')">
            <Icon name="hard-drive" />
            <span>
              Storage &amp; backups
              <small>Review server recovery points and schedules.</small>
            </span>
            <Icon name="arrow-right" />
          </UButton>
          <UButton variant="link" color="neutral" class="guideLink" @click="go('Activity')">
            <Icon name="activity" />
            <span>
              Activity
              <small>Track jobs and audit history.</small>
            </span>
            <Icon name="arrow-right" />
          </UButton>
          <p v-if="!s.live">Use sample details only. This review is disconnected from your server.</p>
        </template>
        <template v-if="modal.kind === 'alerts'">
          <p v-if="!issues.length">No outstanding worker or backup issues.</p>
          <UButton
            variant="link"
            color="neutral"
            v-for="issue in issues"
            class="guideLink"
            @click="go(issue.page, issue.a)"
          >
            <Icon :name="issue.icon" />
            <span>
              {{ issue.a.name }}
              <small>{{ issue.message }} · {{ issue.page }}</small>
            </span>
            <Icon name="arrow-right" />
          </UButton>
        </template>
        <AuditExport v-if="modal.kind === 'auditExport'" :model="modal" @close="dismiss" />
        <DeploymentDialog v-if="modal.kind === 'deployment'" :key="modal.action" :model="modal" @cancel="closePanel" />
        <ApplicationDialog v-if="modal.kind === 'application'" :key="modal.action" :model="modal" @cancel="closePanel" />
        <template v-for="f in [modal.values]">
          <form v-if="['form', 'confirm'].includes(modal.kind)" @submit.prevent="submit" autocomplete="off">
            <p v-if="modal.text" role="status">{{ modal.text }}</p>
            <p v-if="modal.refreshError" role="alert">The page could not refresh. The job result above is unchanged.</p>
            <dl v-if="modal.facts">
              <div v-for="[key, value] in modal.facts">
                <dt>{{ key }}</dt>
                <dd :class="{ deploymentDigest: key === 'Digest' }">{{ value }}</dd>
              </div>
            </dl>
            <label v-for="[key, opts, min, max] in modal.fields">
              {{ key }}
              <USelect
                v-if="Array.isArray(opts)"
                v-model="f[key]"
                required
                :items="opts"
                class="ksSelect"
                :selected-icon="checkmark"
                :ui="{ content: 'ksChoices' }"
              >
                <template #trailing><Icon name="chevron-down" :size="15" /></template>
              </USelect>
              <UInput
                variant="none"
                class="controlField"
                v-else
                :type="opts || 'text'"
                :min="min"
                :max="max"
                v-model="f[key]"
                required
              />
            </label>
            <p v-if="f.Type === 'Secret'">Use a fictional value. The saved preview shows a mask.</p>
            <label v-if="f.Schedule === 'Custom'">
              Cron expression
              <UInput variant="none" class="controlField" v-model="f.Expression" placeholder="0 2 * * *" required />
            </label>
            <label v-if="modal.match">
              Type {{ modal.match }} to confirm
              <UInput variant="none" class="controlField" v-model="f.confirm" required />
            </label>
            <p class="red" role="alert" v-if="modal.error">{{ modal.error }}</p>
            <div class="end">
              <UButton v-if="modal.retryRead" type="button" variant="link" @click="modal.retryRead()">Check again</UButton>
              <UButton v-if="modal.cancelJob" type="button" variant="link" color="neutral" :loading="modal.cancelling" @click="modal.cancelJob(modal)">{{ modal.askCancel ? 'Confirm cancellation' : 'Cancel job' }}</UButton>
              <UButton v-if="modal.receipt" type="button" variant="link" @click="modal.viewJob()">View job</UButton>
              <UButton v-if="modal.registered" variant="link" class="primary" type="button" @click="go('Overview', { id: modal.registered })">Open Overview</UButton>
              <UButton
                variant="link"
                color="neutral"
                type="button"
                class="btn"
                @click="dismiss"
                v-if="modal.label !== 'Done'"
              >
                Cancel
              </UButton>
              <UButton
                variant="link"
                color="neutral"
                type="submit"
                class="primary"
                :class="{ danger: modal.danger }"
              >
                {{ modal.tracking ? 'Close' : modal.label }}
              </UButton>
            </div>
          </form>
          <form v-else-if="modal.kind === 'create'" @submit.prevent="advance">
            <template v-if="modal.step === 1">
              <ApplicationTypes :selected="f.type" @choose="setType($event); advance()" />
            </template>
            <template v-if="modal.step === 2">
              <p class="subform">{{ types[f.type][0] }} · Automatic HTTPS · Generated site user</p>
              <label>
                Domain
                <UInput
                  variant="none"
                  class="controlField"
                  v-model="f.domain"
                  placeholder="shop.example.com"
                  required
                />
              </label>

              <div class="formgrid">
                <template v-if="f.type === 7">
                  <label>
                    Site title
                    <UInput variant="none" class="controlField" v-model="f.wpTitle" required />
                  </label>
                  <label>
                    WordPress administrator
                    <UInput variant="none" class="controlField" v-model="f.wpAdmin" required />
                  </label>
                  <label>
                    Admin email
                    <UInput variant="none" class="controlField" v-model="f.wpEmail" type="email" required />
                  </label>
                  <label class="row">
                    <UCheckbox v-model="f.multi" />
                    Multisite
                  </label>
                </template>
                <label v-if="versions[types[f.type][0]]">
                  {{ types[f.type][0] }} version
                  <USelect
                    v-model="f.version"
                    :items="versions[types[f.type][0]]"
                    class="ksSelect"
                    :selected-icon="checkmark"
                    :ui="{ content: 'ksChoices' }"
                  >
                    <template #trailing><Icon name="chevron-down" :size="15" /></template>
                  </USelect>
                </label>
                <template v-if="[0, 7].includes(f.type)">
                  <label>
                    Engine
                    <USelect
                      v-model="f.engine"
                      :items="['FrankenPHP', 'PHP-FPM']"
                      class="ksSelect"
                      :selected-icon="checkmark"
                      :ui="{ content: 'ksChoices' }"
                    >
                      <template #trailing><Icon name="chevron-down" :size="15" /></template>
                    </USelect>
                  </label>
                  <label v-if="f.type === 0">
                    Build preset
                    <USelect
                      v-model="f.preset"
                      :items="presets"
                      class="ksSelect"
                      :selected-icon="checkmark"
                      :ui="{ content: 'ksChoices' }"
                    >
                      <template #trailing><Icon name="chevron-down" :size="15" /></template>
                    </USelect>
                  </label>
                </template>
                <template v-if="![2, 4].includes(f.type)">
                  <label>
                    Container port
                    <UInput
                      variant="none"
                      class="controlField"
                      type="number"
                      v-model="f.port"
                      min="1"
                      max="65535"
                      required
                    />
                  </label>
                  <label>
                    Health path
                    <UInput variant="none" class="controlField" v-model="f.health" required pattern="/.*" />
                  </label>
                </template>
              </div>
              <template v-if="f.type === 2">
                <label>
                  Bundle directory
                  <UInput variant="none" class="controlField" v-model="f.bundle" required />
                </label>
                <label class="row">
                  <UCheckbox v-model="f.spa" />
                  Single-page app fallback
                </label>
              </template>
              <template v-else-if="f.type === 4">
                <label>
                  Health path
                  <UInput variant="none" class="controlField" v-model="f.health" required />
                </label>
                <label>
                  Approved upstream
                  <UInput
                    variant="none"
                    class="controlField"
                    type="url"
                    v-model="f.upstream"
                    required
                    placeholder="https://origin.example"
                  />
                </label>
              </template>
              <template v-else>
                <label>
                  Release image
                  <UInput
                    variant="none"
                    class="controlField"
                    v-model="f.image"
                    placeholder="Sample digest-pinned build"
                  />
                </label>
                <label class="row">
                  <UCheckbox v-model="f.database" />
                  Create a private {{ f.type === 7 ? 'MySQL' : 'PostgreSQL' }} database
                </label>
              </template>
            </template>
            <p class="red" v-if="modal.error">{{ modal.error }}</p>
            <div class="end" v-if="modal.step === 2">
              <UButton
                variant="link"
                color="neutral"
                type="button"
                @click="modal.step === 1 ? dismiss() : modal.step--"
                class="btn"
              >
                {{ modal.step === 1 ? 'Cancel' : 'Back' }}
              </UButton>
              <UButton variant="link" color="neutral" type="submit" class="primary">
                Create site
                <Icon name="arrow-right" />
              </UButton>
            </div>
          </form>
          <template v-else-if="modal.kind === 'progress'">
            <h2 class="row gap">
              <Icon
                :name="modal.job.state === 'Running' ? 'loader' : 'circle-check'"
                :class="{ spin: modal.job.state === 'Running' }"
              />
              {{ modal.job.state }}
            </h2>
            <p>{{ modal.job.target }} · Job #{{ modal.job.id }}</p>
            <div class="end">
              <UButton variant="link" color="neutral" class="btn" @click="dismiss">Close</UButton>
              <UButton variant="link" color="neutral" class="primary" @click="go('Jobs')">View jobs</UButton>
            </div>
          </template>
          <template v-else-if="modal.kind === 'metric'">
            <div class="between gap">
              <h1>{{ metricVal(modal.index) }} {{ metrics[modal.index][3] }}</h1>
              <div class="ranges">
                <UButton
                  variant="link"
                  color="neutral"
                  v-for="(r, i) in ranges"
                  :class="{ picked: s.range === i }"
                  v-bind="rangeAttrs"
                  @click="pickRange(i)"
                >
                  {{ r }}
                </UButton>
              </div>
            </div>
            <p v-if="!history">History arrives in v0.4.5. This is the reading taken when the page opened.</p>
            <p v-else-if="!metricData(modal.index)">No readings recorded in this range yet.</p>
            <svg v-if="history && metricData(modal.index)" viewBox="0 0 240 52" preserveAspectRatio="none" class="chart">
              <path
                :d="metricData(modal.index, true)"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
                vector-effect="non-scaling-stroke"
              />
            </svg>
            <div v-if="history" class="between">
              <small>{{ ranges[s.range] }} ago</small>
              <small>Now</small>
            </div>
            <div class="end">
              <UButton variant="link" color="neutral" class="btn" @click="go('Overview', null, 'Alerts')">
                Manage alerts
              </UButton>
            </div>
          </template>
          <template v-else-if="modal.kind === 'cli'">
            <strong class="badge gap">CLI only</strong>
            <p>{{ modal.target }}</p>
            <p>{{ modal.text }}</p>
            <p>{{ modal.reason }}</p>
            <code>{{ modal.command }}</code>
            <div class="end">
              <UButton variant="link" color="neutral" class="primary" @click="dismiss">Close</UButton>
            </div>
          </template>
        </template>

        <template v-if="modal.kind === 'filemenu'">
          <p>
            {{ fm.full(modal.file) }} · {{ fm.size(modal.file) }} ·
            {{ fm.locked(modal.file) ? 'Read only' : modal.file.mode }} ·
            {{ fm.locked(modal.file) ? 'release' : curr.user }} · {{ fm.age(modal.file) }}
          </p>
          <div class="filemenu">
            <UButton
              variant="link"
              color="neutral"
              v-for="[n, i] in fm.actions(modal.file)"
              :class="{ red: n === 'Trash' }"
              @click="fm.act(n, modal.file)"
            >
              <Icon :name="i" />
              {{ n }}
            </UButton>
          </div>
        </template>
        <template v-if="modal.kind === 'upload'">
          <p>Choose sample files to add to {{ fm.full(fm.dir) }}. Nothing is read from your device.</p>
          <label class="row sample" v-for="[name, kind, size] in modal.samples">
            <UCheckbox
              :model-value="modal.values.selection.includes(name)"
              @update:model-value="
                modal.values.selection = $event
                  ? [...modal.values.selection, name]
                  : modal.values.selection.filter((x) => x !== name)
              "
            />
            <Icon :name="kind === 'image' ? 'image' : 'file-text'" />
            <span class="grow">{{ name }}</span>
            {{ size }} KB
          </label>
          <div class="end">
            <UButton variant="link" color="neutral" class="btn" @click="dismiss">Cancel</UButton>
            <UButton
              variant="link"
              color="neutral"
              class="primary"
              @click="submit"
              :disabled="!modal.values.selection.length"
            >
              Upload {{ modal.values.selection.length }}
            </UButton>
          </div>
        </template>
        <template v-if="modal.kind === 'inspect'">
          <p>
            {{ fm.full(modal.file) }} · {{ fm.size(modal.file) }} ·
            {{ modal.locked ? 'Read only' : modal.file.mode }}
          </p>
          <img
            v-if="modal.file.kind === 'image'"
            :src="fm.picture(modal.file)"
            :alt="modal.file.name"
            class="art"
          />
          <UTextarea
            variant="none"
            v-else
            v-model="modal.values.content"
            aria-label="File content"
            class="editor"
            spellcheck="false"
            :readonly="!modal.editing"
          ></UTextarea>
          <div class="end wrap">
            <UButton
              variant="link"
              color="neutral"
              class="btn"
              v-if="!modal.locked && modal.file.versions.length"
              @click="
                () => {
                  modal.values.content = modal.file.versions[0]
                  modal.editing = true
                }
              "
            >
              Load previous version
            </UButton>
            <div class="banner" v-if="modal.exit">
              Discard unsaved edits?
              <UButton variant="link" color="neutral" class="link" @click="modal.exit = false">
                Keep editing
              </UButton>
              <UButton variant="link" color="neutral" class="red" @click="dismiss">Discard</UButton>
            </div>
            <UButton variant="link" color="neutral" v-else class="btn" @click="closePanel">Close</UButton>
            <UButton
              variant="link"
              color="neutral"
              class="btn"
              v-if="!modal.editing"
              @click="fm.act('Download', modal.file)"
            >
              <Icon name="download" />
              Download
            </UButton>
            <UButton variant="link" color="neutral" v-if="modal.editing" class="primary" @click="submit">
              Save file
            </UButton>
            <UButton
              variant="link"
              color="neutral"
              v-else-if="!modal.locked && modal.file.kind === 'text'"
              class="primary"
              @click="modal.editing = true"
            >
              Edit file
            </UButton>
          </div>
        </template>
      </div>
    </template>
  </component>
</template>
