<script setup>
import { computed, watch } from 'vue'
import { useDashboard } from '../dashboard/context.js'
import { types, versions, presets } from '../dashboard/data.js'
import { choices, sources, sourceName } from './flow.js'
import FlowSelect from './FlowSelect.vue'

const { s, go } = useDashboard()
const flow = s.flow
const f = computed(() => flow.form)
const container = computed(() => ![2, 4].includes(f.value.type))
const kind = computed(() => types[f.value.type]?.[0])
const laravel = computed(() => f.value.type === 0 && f.value.preset === 'Laravel')
const repositories = ['northline/shop', 'northline/customer-portal', 'northline/docs']
watch(
  f,
  () => {
    flow.error = ''
  },
  { deep: true, flush: 'sync' }
)
function fileSelected(e) {
  f.value.file = e.target.files[0]?.name || ''
  e.target.value = ''
}
function submit() {
  flow.submit()
  if (flow.error) document.querySelector('.flowSummary')?.scrollIntoView({ block: 'nearest' })
}
</script>

<template>
  <div v-if="flow.page === 'new'" class="flowPick">
    <UButton variant="link" class="link backLink" @click="go()"><Icon name="arrow-left" /> Sites</UButton>
    <h1>Add site</h1>
    <p>What would you like to host?</p>
    <div class="types" role="group" aria-label="Application type">
      <UButton
        v-for="[name, type, description, icon] in choices"
        :key="name"
        variant="link"
        color="neutral"
        @click="flow.choose(name)"
      >
        <span class="mark" :class="'mark' + type"><Icon :name="icon || types[type][1]" :size="22" /></span>
        <span class="grow"
          ><strong>{{ name }}</strong
          ><small>{{ description }}</small></span
        >
        <Icon name="chevron-right" :size="16" />
      </UButton>
    </div>
  </div>
  <form v-else @submit.prevent="submit" autocomplete="off">
    <UButton class="link backLink" variant="link" @click="flow.show('new')">
      <Icon name="arrow-left" /> Change type
    </UButton>
    <div class="row flowTitle">
      <span class="mark" :class="'mark' + f.type"
        ><Icon :name="laravel ? 'layers' : types[f.type][1]" :size="21"
      /></span>
      <h1>Add {{ laravel ? 'Laravel' : kind }} site</h1>
    </div>
    <div class="flowGrid">
      <div class="flowFields">
        <section class="card">
          <h2>Where is your {{ f.type === 4 ? 'service' : 'site' }}?</h2>
          <div v-if="![3, 4].includes(f.type)" class="flowOptions" role="group" aria-label="Source">
            <UButton
              v-for="key in f.type === 2 ? ['git', 'files'] : ['git', 'files', 'image']"
              :key="key"
              variant="link"
              :aria-pressed="f.source === key"
              @click="f.source = key"
            >
              <Icon :name="{ git: 'git-branch', files: 'upload', image: 'container' }[key]" :size="16" />
              {{ sources[key] }}
            </UButton>
          </div>
          <template v-if="f.source === 'git'">
            <div class="flowRepo">
              <label
                >Repository
                <UInput
                  class="controlField"
                  variant="none"
                  v-model="f.repo"
                  placeholder="https://github.com/team/shop"
                />
              </label>
              <label>Branch<UInput class="controlField" variant="none" v-model="f.branch" /></label>
            </div>
            <div class="row flowHint wrap">
              GitHub samples
              <UButton v-for="repo in repositories" :key="repo" class="link" variant="link" @click="f.repo = repo">
                {{ repo.split('/')[1] }}
              </UButton>
            </div>
          </template>
          <label v-else-if="f.source === 'files'" class="flowUpload">
            <Icon name="cloud-upload" :size="25" />
            <strong>{{ f.file || 'Choose a ZIP archive' }}</strong>
            <small>Review only · The file stays on this device.</small>
            <input aria-label="Choose ZIP archive" type="file" accept=".zip" @change="fileSelected" />
          </label>
          <label v-else-if="f.source === 'image'"
            >Release image
            <UInput v-model="f.image" variant="none" class="controlField" placeholder="ghcr.io/team/shop:1.0" />
            <small>Use a tag or digest. Each release keeps its exact image.</small>
          </label>
          <label v-else
            >Upstream URL
            <UInput
              v-model="f.upstream"
              variant="none"
              class="controlField"
              placeholder="https://origin.example.com"
            />
            <small>Requests to this site will go to this service.</small>
          </label>
        </section>

        <section class="card">
          <h2>Who can open this site?</h2>
          <div class="flowAccess" role="group" aria-label="Who can open this site?">
            <UButton
              v-for="[privateSite, icon, title, caption] in [
                [false, 'globe', 'Everyone', 'Put it online after checks'],
                [true, 'lock-keyhole', 'Only me for now', 'No domain needed']
              ]"
              :key="title"
              variant="link"
              :aria-pressed="f.private === privateSite"
              @click="f.private = privateSite"
            >
              <Icon :name="icon" :size="18" />
              <span
                ><strong>{{ title }}</strong
                ><small>{{ caption }}</small></span
              >
              <Icon :name="f.private === privateSite ? 'circle-check' : 'circle'" :size="16" />
            </UButton>
          </div>
          <div v-if="f.private" class="previewAddress" role="status">
            <span>Temporary address</span>
            <strong>{{ f.previewAddress }}</strong>
            <small>Only you can open this preview. Add your domain when you choose <b>Put online</b>.</small>
          </div>
          <template v-else>
            <label
              >Domain
              <UInput v-model="f.domain" variant="none" class="controlField" placeholder="shop.example.com" />
            </label>
            <small>Point the domain to this server. Keelstead sets up HTTPS automatically.</small>
          </template>
        </section>

        <section v-if="container" class="card">
          <h2>Application</h2>
          <div class="formgrid">
            <FlowSelect
              v-if="versions[kind]"
              :label="(f.type === 7 ? 'PHP' : kind) + ' version'"
              v-model="f.version"
              :items="f.type === 5 ? ['26', '24'] : versions[kind]"
            />
            <FlowSelect
              v-if="[0, 7].includes(f.type)"
              label="Engine"
              v-model="f.engine"
              :items="['FrankenPHP', 'PHP-FPM']"
            />
            <FlowSelect v-if="f.type === 0" label="Build preset" v-model="f.preset" :items="presets" />
            <template v-if="f.type === 7">
              <label>Site title<UInput class="controlField" variant="none" v-model="f.wpTitle" required /></label>
              <label>Administrator<UInput class="controlField" variant="none" v-model="f.wpAdmin" required /></label>
              <label
                >Admin email<UInput class="controlField" variant="none" v-model="f.wpEmail" type="email" required
              /></label>
            </template>
          </div>
          <UCheckbox v-if="f.type === 7" v-model="f.multi" label="Enable multisite" />
          <UCheckbox
            v-model="f.database"
            :label="'Create a private ' + (f.type === 7 ? 'MySQL' : 'PostgreSQL') + ' database'"
          />
          <details>
            <summary>
              Environment variables <span v-if="f.vars.length">({{ f.vars.length }})</span>
            </summary>
            <small>Use sample values only. {{ f.database ? 'DATABASE_URL is set automatically.' : '' }}</small>
            <div v-for="(v, i) in f.vars" :key="i" class="flowVar">
              <UInput
                class="controlField"
                variant="none"
                aria-label="Variable name"
                v-model="v.name"
                placeholder="MAIL_PASSWORD"
              />
              <UInput
                class="controlField"
                variant="none"
                aria-label="Sample value"
                type="password"
                autocomplete="new-password"
                v-model="v.value"
                placeholder="Sample value"
              />
              <UButton class="link" variant="link" aria-label="Remove variable" @click="f.vars.splice(i, 1)"
                ><Icon name="trash-2"
              /></UButton>
            </div>
            <UButton class="link" variant="link" @click="f.vars.push({ name: '', value: '' })"
              ><Icon name="plus" /> Add variable</UButton
            >
          </details>
        </section>

        <details class="card">
          <summary>Advanced settings</summary>
          <div v-if="f.type !== 4" class="formgrid">
            <label
              >{{ f.type === 2 || [0, 7].includes(f.type) ? 'Public folder' : 'Application folder' }}
              <UInput class="controlField" variant="none" v-model="f.root" />
            </label>
            <template v-if="container">
              <label
                >Container port<UInput
                  class="controlField"
                  variant="none"
                  type="number"
                  v-model="f.port"
                  min="1"
                  max="65535"
                  required
                  @input="f.customPort = true"
              /></label>
              <label
                >Health path<UInput
                  class="controlField"
                  variant="none"
                  v-model="f.health"
                  @input="f.customHealth = true"
              /></label>
              <label
                >Memory limit (MB)<UInput
                  class="controlField"
                  variant="none"
                  type="number"
                  v-model="f.memory"
                  min="256"
                  required
              /></label>
              <label v-if="laravel"
                >Queue workers<UInput
                  class="controlField"
                  variant="none"
                  type="number"
                  min="0"
                  max="32"
                  v-model="f.workers"
                  required
              /></label>
            </template>
          </div>
          <UCheckbox v-if="laravel" v-model="f.scheduler" label="Run the Laravel scheduler" />
          <UCheckbox v-if="f.type === 2" v-model="f.spa" label="Serve index.html for unknown paths" />
          <UCheckbox v-model="f.daily" label="Back up daily at 02:00 UTC" />
        </details>
      </div>

      <section class="card flowSummary">
        <h2>Site summary</h2>
        <strong class="flowDomain">{{ f.private ? f.previewAddress : f.domain.trim() || 'Your domain' }}</strong>
        <dl>
          <div>
            <dt>{{ sources[f.source] }}</dt>
            <dd>{{ sourceName(f) || 'Choose a source' }}</dd>
          </div>
          <div v-if="container">
            <dt>Runtime</dt>
            <dd>{{ kind }} {{ f.version }}</dd>
          </div>
          <div v-if="container">
            <dt>Database</dt>
            <dd>{{ f.database ? (f.type === 7 ? 'MySQL' : 'PostgreSQL') : 'None' }}</dd>
          </div>
          <div>
            <dt>Access</dt>
            <dd>{{ f.private ? 'Private preview' : 'Everyone' }}</dd>
          </div>
          <div>
            <dt>Backups</dt>
            <dd>{{ f.daily ? 'Daily' : 'Manual' }}</dd>
          </div>
        </dl>
        <p v-if="flow.error" class="red" role="alert">{{ flow.error }}</p>
        <UButton type="submit" variant="link" class="primary">
          <Icon :name="f.private ? 'lock-keyhole' : 'rocket'" />{{
            f.private ? 'Create private preview' : 'Create site and put it online'
          }}
        </UButton>
        <small>Design review only. Nothing is published.</small>
      </section>
    </div>
  </form>
</template>
