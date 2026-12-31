<script>
import { useDashboard } from './context.js'
export default { setup: useDashboard }
</script>
<template>
  <section v-if="s.page==='Settings' && curr.type===2 && curr.staticConfig?.root" class="card pad bottom">
    <h2>Domain settings</h2>
    <dl>
      <div><dt>Domain name</dt><dd>{{curr.name}}</dd></div>
      <div><dt>Public folder</dt><dd>{{curr.staticConfig.root}}</dd></div>
    </dl>
    <p class="taskHint">Choose a different public folder with the next deployment.</p>
  </section>
  <!-- A proxy that also serves files of its own keeps the form with their folder. -->
  <section v-else-if="s.page==='Settings' && curr.type===4 && !(s.live && curr.stored?.folder?.files)" class="card pad bottom">
    <h2>Domain settings</h2>
    <dl>
      <div><dt>Domain name</dt><dd>{{curr.name}}</dd></div>
      <div><dt>Upstream URL</dt><dd>{{curr.proxy?.upstream || !s.live && (curr.settings?.Upstream || directory.draft) || '—'}}</dd></div>
    </dl>
    <div class="row gap wrap">
      <UButton class="link" variant="link" @click="go('Settings',curr,'Runtime')">Runtime settings</UButton>
      <UButton v-if="s.live && curr.rev" class="link liveDestination" variant="link" @click="showDestination(curr)">Show live destination</UButton>
    </div>
  </section>
  <form
    v-else-if="s.page === 'Settings'"
    class="card domainSettings bottom"
    @submit.prevent="!directory.locked && directory.save()"
    autocomplete="off"
  >
    <div class="domainHeading row">
      <Icon name="globe" :size="17" />
      <h2>Domain settings</h2>
    </div>
    <div class="domainFields" :class="{ withPort: directory.service }">
      <div>
        <label for="siteDomain">Domain name</label>
        <div class="domainField">
          <UInput variant="none" class="controlField" id="siteDomain" readonly :model-value="curr.name" />
          <Icon name="lock" :size="15" />
        </div>
      </div>
      <div>
        <label for="siteRoot">{{ directory.label }}</label>
        <div class="rootRow">
          <div class="releaseField">
            <Icon :name="directory.proxy ? 'network' : 'folder'" :size="16" />
            <UInput
              variant="none"
              class="controlField"
              id="siteRoot"
              v-model="directory.draft"
              :readonly="directory.locked"
              :type="directory.proxy ? 'url' : 'text'"
              :placeholder="directory.placeholder"
              spellcheck="false"
              autocapitalize="none"
              :aria-invalid="!!directory.error"
              aria-describedby="rootHint"
              @keydown.esc="directory.reset()"
            />
          </div>
          <UButton
            variant="link"
            color="neutral"
            type="button"
            v-if="!directory.proxy"
            class="btn"
            :disabled="!!editing||!!directory.browseReason||directory.locked"
            :aria-describedby="directory.browseReason || directory.browseAttrs?.disabled ? 'browseHint' : undefined"
            v-bind="directory.browseAttrs || {}"
            @click="directory.browse()"
          >
            <Icon name="folder-open" :size="16" />
            Browse directory
          </UButton>
        </div>
        <div v-if="!directory.proxy && (directory.browseReason || directory.browseAttrs?.disabled)" class="rootHint" id="browseHint">
          {{ directory.browseReason || directory.browseAttrs.title }}
        </div>
        <div id="rootHint" class="rootHint" aria-live="polite">
          <span v-if="directory.error" class="red">{{ directory.error }}</span>
          <span v-else-if="s.live" class="siteDestination">{{ directory.resolved }}</span>
          <template v-else-if="directory.proxy">Requests to {{ curr.name }} are forwarded to this origin.</template>
          <template v-else>
            {{ directory.service ? 'Starts in' : 'Serves files from' }}
            <span class="directoryPath">{{ directory.resolved }}</span>
          </template>
        </div>
      </div>
      <div v-if="directory.service">
        <label for="sitePort">HTTP port</label>
        <UInput
          variant="none"
          class="controlField"
          id="sitePort"
          v-model="directory.port"
          :readonly="directory.portLocked || !!s.runtime"
          inputmode="numeric"
          :aria-invalid="!!directory.portError"
          aria-describedby="portHint"
          @keydown.esc="directory.reset()"
        />
        <div class="rootHint" :class="{ red: directory.portError }" id="portHint" aria-live="polite">
          {{ s.runtime?'Edit in Runtime':directory.portLocked ? 'Read-only here' : directory.portError }}
        </div>
      </div>
    </div>
    <div class="domainActions between wrap">
      <span v-if="editing">Finish the open edit before saving domain settings.</span>
      <div v-else-if="s.live" class="folderAdvice">
        <p>{{ directory.note || directory.advice }}</p>
        <code v-if="directory.command" class="directoryPath">{{ directory.command }}</code>
      </div>
      <span v-else-if="directory.proxy">
        Use an HTTP or HTTPS URL without a path. Test changes in staging first.
      </span>
      <span v-else-if="directory.service">
        Use
        <span class="directoryPath">.</span>
        for the release folder. The port must match the application’s listening port.
      </span>
      <span v-else>Choose the folder visitors should access. Test changes in staging before promotion.</span>
      <div class="row">
        <UButton
          variant="link"
          color="neutral"
          v-if="directory.changed"
          type="button"
          class="btn"
          @click="directory.reset()"
        >
          Cancel
        </UButton>
        <UButton v-if="directory.next" variant="link" color="neutral" type="button" class="btn" :disabled="!!editing" @click="directory.next.go()">
          {{ directory.next.label }}
        </UButton>
        <UButton
          variant="link"
          color="neutral"
          type="submit"
          class="primary"
          :disabled="directory.locked || !!editing || !directory.changed || !!directory.error || !!directory.portError"
        >
          Save changes
        </UButton>
      </div>
    </div>
  </form>
  <div v-if="s.page === 'Settings' && s.live" class="row wrap bottom">
    <template v-if="!curr.privateRecovery">
      <template v-if="curr.stageFacts?.candidate">
        <strong>Candidate saved</strong>
        <small>{{ curr.stageFacts.candidate.id }} · settings r{{ curr.stageFacts.config }} {{ curr.stageFacts.memoryMiB ? '· ' + curr.stageFacts.memoryMiB + ' MiB' : '' }} · {{ directory.candidate }}</small>
        <UButton class="primary" @click="changeStage(curr,true)">Test in staging</UButton>
      </template>
      <template v-else>
        <UButton class="btn" @click="changeStage(curr,'save')">Save candidate</UButton>
        <small>{{ curr.staging || curr.stage ? 'Review a private staging release. Production memory stays separate.' : 'Create a staging copy first.' }}</small>
        <UButton disabled title="Save a private candidate first">Test in staging</UButton>
      </template>
    </template>
  </div>
  <div v-else-if="s.page === 'Settings' && curr.pending" class="banner bottom wrap">
    <span>
      Candidate saved.
      <template v-if="directory.pending">
        Live destination
        <span class="directoryPath">{{ destination(curr) }}</span>
        .
      </template>
      Test it before applying it to production.
    </span>
    <UButton
      variant="link"
      color="neutral"
      class="link"
      :disabled="!!editing || directory.changed || off('drafts').disabled"
      v-bind="off('drafts')"
      @click="drafts(curr)"
    >
      Test in staging
    </UButton>
  </div>
</template>
