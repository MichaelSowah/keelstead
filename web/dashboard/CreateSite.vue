<script setup>
import {scheduleTime} from './team.js'
import ProxyPassword from './ProxyPassword.vue'
import ProxyCheck from './ProxyCheck.vue'
import {upstreamHint,proxyReady} from './proxy.js'
import DockerFolders from './DockerFolders.vue'
import {foldersInvalid,cleanPath,imageSummary,portNote,administrator} from './docker.js'
import AdministratorPassword from './AdministratorPassword.vue'
import WordPressModes from './WordPressModes.vue'
import CopyCommand from './CopyCommand.vue'
import { programFor, reserved, selectedProgram, goBuildCommand } from './programs.js'
import StaticFolder from './StaticFolder.vue'
import { publicFolder } from './staticSite.js'
import ProgramStart from './ProgramStart.vue'
import ProjectFiles from './ProjectFiles.vue'
import WritableFolders from './WritableFolders.vue'
import BrowseDirectory from './BrowseDirectory.vue'
import {english} from './wordpress.js'
import {phpVersions,folderProblem,laravelFolders,wordpressFolders} from './project.js'
import { computed, ref, watch, nextTick } from 'vue'
import { useDashboard } from './context.js'
import { types, versions, presets } from './data.js'
import { linkFor } from './envImport.js'
import { namedDatabase, choices, typeIntroduction, unavailableNote, isLaravel, isWordPress, selectPreset, sources, sourceName, suppliedNames } from './siteDraft.js'
import CommandFields from './CommandFields.vue'
import OperatorFields from './OperatorFields.vue'
import {blankSet,laravelMigration,line,list,setError} from './commands.js'
import ImageAccess from './ImageAccess.vue'
import DatabaseEngine from './DatabaseEngine.vue'
import FlowSelect from './FlowSelect.vue'
import EnvImport from './EnvImport.vue'
import './styles/siteDraft.css'

const { s, go } = useDashboard()
const { flow } = defineProps({ flow: { type: Object, required: true } })
const f = computed(() => flow.form)
watch(()=>f.value.type,type=>{
  if(s.live&&type===0&&!flow.project)f.value.source='image'
},{immediate:true,flush:'post'})
const upstream=computed(()=>f.value.type===4 && f.value.upstream && flow.checkUpstream?.(f.value.upstream,f.value.health))
const proxyBlocked=computed(()=>f.value.type===4 && !proxyReady(upstream.value))
watch(upstream,info=>{
  const d=f.value
  if(d.type!==4 || info?.checking)return
  if(!d.customPreserve)d.preserve=!!info?.local
  if(!info?.canFollow)d.follow=false
  if(info?.status)flow.expanded.advanced=true
},{immediate:true,deep:true})
const image=computed(()=>f.value.type===3 && flow.describeImage?.(f.value.image))
const dockerInvalid=computed(()=>f.value.type===3 && (!image.value || image.value.checking ||
  foldersInvalid(f.value.kept,image.value) || !f.value.port))
watch(image,info=>{
  if(!info || info.checking)return
  const d=f.value
  if(!d.customPort)d.port=info.port || ''
  if(!d.customKept)d.kept=(info.folders || []).map(cleanPath)
  if(!d.customStart)d.startCommand=info.startCommand
  if(!d.port || dockerInvalid.value)flow.expanded.advanced=true
},{immediate:true,deep:true})
const node = computed(() => f.value.type === 5)
const program = computed(() => programFor(f.value.type))
const entry = computed(() => program.value?.entry?.(f.value.startCommand,project.value?.result))
const project=computed(()=>[0,1,2,5,6].includes(f.value.type)&&['git','files'].includes(f.value.source)?flow.project:null)
const goVersion = computed(() => selectedProgram(f.value.startCommand,project.value?.result)?.version)
const buildCommand = computed(() => goBuildCommand(flow.arch))
const typeNote = type => s.live ? unavailableNote(flow, type) : ''
const checkNote = computed(() => {
  const p = project.value
  if (!p || p.locked) return ''
  if (!p.result) return 'Check files before creating the site.'
  if (f.value.type === 2) return publicFolder(f.value, p.result) ? '' : 'Choose a public folder.'
  if (f.value.folders.some(r => folderProblem(r,f.value.folders,f.value.root,p.result.folders,entry.value,f.value.type)))
    return 'Check writable folders in Advanced settings.'
  if (f.value.vars.some(v => reserved(f.value.type, v.name))) return program.value.createHint
  return ''
})
const needCheck = computed(() => !!(checkNote.value || project.value?.locked ||
  (program.value && project.value && program.value.validate(f.value.startCommand,project.value.result))))
function addVariables(names){
 for(const name of names)if(!f.value.vars.some(v=>v.name===name))f.value.vars.push({name,value:''})
 flow.expanded.variables=true
 nextTick(()=>document.querySelector('.flowVar input[type=password]')?.focus())
}
// The variables of a .env file go into this form. Its values are saved with the site.
const importing=ref(false)
const importOpener=ref()
function closeImport(){
 importing.value=false
 nextTick(()=>importOpener.value?.$el?.focus())
}
// A name of the other engine, such as DB_PGSQL_HOST with MySQL, needs its own value again.
watch(()=>f.value.databaseEngine,engine=>{
 for(const v of f.value.vars)if(v.link&&linkFor(v.name,engine)!==v.link)delete v.link
})
const importContext=computed(()=>({
 managed: project.value ? program.value?.managed || [] : [],
 saved:f.value.vars.map(({name})=>({name})),
 supplied:suppliedNames({...f.value,vars:[]}),
 engine:namedDatabase(f.value)&&f.value.database&&!wordpress.value?f.value.databaseEngine:'',
 laravel:laravel.value,adding:true
}))
function importVariables({rows,connect}){
 const d=f.value
 for(const r of rows){
  if(r.key){selectKeyMode('existing');d.keyValue=r.value;continue}
  const link=connect&&r.link
  const next={name:r.name,value:link?'':r.value,secret:!!link||r.type==='Secret',...(link?{link}:{}),...(!link&&!r.value?{empty:true}:{})}
  const at=d.vars.findIndex(v=>v.name===r.name)
  if(at<0)d.vars.push(next)
  else d.vars[at]=next
 }
 closeImport()
}
const newWordPress = computed(() => f.value.type === 0 && f.value.source === 'wordpress')
const adminPassword = ref()
watch(() => f.value.private, value => { if (value) f.value.multi = false })
function switchSource(value){
 if(value!==f.value.source)f.value.multi=false
 if (value==='wordpress') {
   f.value.customPreset=true
   if (!isWordPress(f.value)) selectPreset(f.value,'WordPress')
   f.value.database=true
   if (!f.value.customHealth) f.value.health='/wp-login.php'
   if (!f.value.customRoot) f.value.root='.'
   if (!f.value.customVersion) f.value.version='8.5'
 } else if (isWordPress(f.value) && ['git','files'].includes(value) && !f.value.customFolders) {
   f.value.folders=wordpressFolders()
 }
 // An image brings its own application.
 if(value==='image' && isWordPress(f.value)) selectPreset(f.value,'Generic PHP')
 if(value!==f.value.source&&flow.project){
   if(program.value||f.value.type===2)flow.project.cancelUpload()
   else flow.project.reset()
 }
 if(program.value && !program.value.built && (value==='image') !== (f.value.source==='image'))
   f.value.memory=value==='image' ? 256 : 512
 if(f.value.type===6 && value==='image' && !f.value.customCommands && f.value.commandSet)
   f.value.commandSet.migration=line('',15)
 f.value.source=value
}
function preset(value){
 const d=f.value
 if(project.value){
   if(!d.customRoot)d.root=value==='Laravel'?'public':'.'
   if(!d.customFolders)d.folders=value==='Laravel'?laravelFolders():[]
   if(!d.customCommands&&d.commandSet)d.commandSet.fileCommands=value==='Laravel'?[line('php artisan package:discover')]:[]
 }
 selectPreset(d,value)
 if(isWordPress(d)) {
   if(!(d.source==='git' && d.repository || d.source==='files' && d.file)) switchSource('wordpress')
 } else if(newWordPress.value) {
   switchSource('git')
   if(!d.customRoot)d.root=value==='Laravel'?'public':'.'
 }
}
watch(()=>project.value?.result,r=>{
 if(!r)return
 const d=f.value
 const hints=r.suggestions||{}
 if(d.type===1) {
   if(!d.customStart || !selectedProgram(d.startCommand,r)) {
     d.startCommand=hints.startCommand || ''
     d.customStart=false
   }
 } else if(program.value&&!d.customStart&&hints.startCommand)d.startCommand=hints.startCommand
 if(d.type===6 && d.database && !d.customCommands && d.commandSet)
   d.commandSet.migration=line(hints.migration || '',15)
 if(!d.customPreset&&hints.preset)preset(hints.preset)
 if(!d.customVersion&&hints.version)d.version=hints.version
 if(!d.customRoot&&!d.customPreset&&hints.root)d.root=hints.root
 if(!d.customHealth&&!d.customPreset&&hints.health&&!isWordPress(d))d.health=hints.health
 if(!d.customFolders&&!d.customPreset&&!isWordPress(d)&&hints.folders)d.folders=hints.folders.map(row=>({...row,leaveOut:[...(row.leaveOut||[])]}))
 if(!d.customCommands&&!d.customPreset&&d.commandSet&&hints.fileCommands)d.commandSet.fileCommands=hints.fileCommands.map(c=>line(c.text,c.limit))
})
watch(project,(p,old)=>{
 const d=f.value
 if(!d.commandSet || newWordPress.value)return
 if(p){d.commandSet.fileCommands??=d.savedFileCommands||[];if(isLaravel(d)&&!d.customCommands)preset('Laravel')}
 else if(old&&d.commandSet.fileCommands){d.savedFileCommands=d.commandSet.fileCommands;delete d.commandSet.fileCommands}
},{immediate:true,flush:'post'})
const container = computed(() => ![2, 4].includes(f.value.type))
const kind = computed(() => types[f.value.type]?.[0])
const laravel = computed(() => isLaravel(f.value))
const wordpress = computed(() => isWordPress(f.value))
const unavailable = computed(() => s.live && wordpress.value && !flow.wordpressReady)
// A finished image already decides these.
const byImage = computed(() =>
  [0,5,6].includes(f.value.type)&&f.value.source==='image'||flow.connected&&!project.value ? { disabled: true, modelValue: undefined, placeholder: 'Set by the image' } : {disabled:!!project.value?.locked}
)
const chooseDatabase = computed(()=>!!flow.mysql && namedDatabase(f.value) && !wordpress.value)
const usingMysql = computed(()=>wordpress.value || (chooseDatabase.value && f.value.databaseEngine==='mysql'))
const supplied = computed(() => suppliedNames(f.value))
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
function selectKeyMode(mode) {
  f.value.keyMode = mode
  if (mode === 'generate') f.value.keyValue = ''
}
function singleLine(event) {
  // Password inputs silently strip line breaks when pasting.
  if (/[\r\n]/.test(event.clipboardData?.getData('text/plain'))) {
    event.preventDefault()
    flow.error = 'Paste a single line. Multiline values are not supported.'
    document.querySelector('.flowSummary')?.scrollIntoView({ block: 'nearest' })
  }
}
const commandError=computed(()=>!newWordPress.value && setError(f.value.commandSet))
const savingCommands=computed(()=>!newWordPress.value&&container.value&&!!flow.commands&&!!list(f.value.commandSet).length)
watch(()=>[f.value,laravel.value,f.value.database,f.value.migrate,f.value.type,flow.commands],([draft,isLaravel,db,migrate])=>{
  if(!flow.commands||draft.type==null||newWordPress.value)return
  if(!container.value){delete draft.commandSet;return}
  draft.commandSet??=blankSet()
  if(project.value)draft.commandSet.fileCommands??=[]
  const migration=draft.commandSet.migration
  if(!db||(!isLaravel&&migration.text===laravelMigration))draft.commandSet.migration=line('',15)
  else if(draft.type===6 && !draft.customCommands && project.value?.result?.suggestions?.migration)
    draft.commandSet.migration=line(project.value.result.suggestions.migration,15)
  else if(isLaravel&&migrate&&!migration.text)draft.commandSet.migration=line(laravelMigration,15)
  else if(isLaravel&&!migrate&&migration.text)draft.commandSet.migration=line('',15)
},{immediate:true})
function changeCommands(value){
  f.value.customCommands=true
  f.value.commandSet=value
  if(laravel.value)f.value.migrate=!!value.migration.text.trim()
}
async function submit(event) {
  if(proxyBlocked.value || dockerInvalid.value || needCheck.value || unavailable.value || flow.busy)return
  const field=event.currentTarget.elements.password
  const password=field?.value
  if(field)field.value=''
  const admin=adminPassword.value
  const draft=f.value
  if(draft.type===3)draft.kept=draft.kept.map(cleanPath)
  const accepted=await flow.submit({
    ...(password!==undefined && {password}),
    ...(draft.type===4 && {approvedAddress:upstream.value.address}),
    ...(admin && {adminPassword:admin.value()}),
    ...(project.value && {prepared:project.value.result.id})
  })
  if(accepted===true || accepted?.accepted || flow.page==='progress')admin?.clear()
  if (flow.error) document.querySelector('.flowSummary')?.scrollIntoView({ block: 'nearest' })
}
</script>

<template>
  <div v-if="flow.page === 'new'" class="flowPick">
    <UButton variant="link" class="link backLink" @click="go()"><Icon name="arrow-left" /> Sites</UButton>
    <div class="between wrap">
      <h1>Add site</h1>
    </div>
    <p>{{ s.live ? typeIntroduction(flow) : 'What would you like to host?' }}</p>
    <div class="types" role="group" aria-label="Application type">
      <UButton
        v-for="[name, type, description, icon] in choices"
        :key="name"
        variant="link"
        color="neutral"
        :disabled="!!typeNote(type)" @click="flow.choose(name)"
      >
        <span class="mark" :class="'mark' + type"><Icon :name="icon || types[type][1]" :size="22" /></span>
        <span class="grow"
          ><strong>{{ name }}</strong
          ><small>{{ typeNote(type) || description }}</small></span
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
      <h1>Add {{ laravel || wordpress ? f.preset : kind }} site</h1>
      <span v-if="s.live && !flow.connected && !project" class="badge neutral">Local draft</span>
    </div>
    <div class="flowGrid">
      <div class="flowFields">
        <section class="card">
          <h2>Where is your {{ f.type === 4 ? 'service' : 'site' }}?</h2>
          <div v-if="![3, 4].includes(f.type)" class="flowOptions" role="group" aria-label="Source">
            <UButton
              v-for="key in node || f.type===1 ? ['files','image'] : f.type === 2 ? ['git', 'files'] : f.type===0 ? ['git','files','image','wordpress'] : ['git', 'files', 'image']"
              :key="key"
              variant="link"
              :aria-pressed="f.source === key"
              :disabled="(s.live && key==='wordpress' && !flow.wordpressReady) || (s.live && !flow.project && f.type===0 && key!=='image') || project?.busy"
              @click="switchSource(key)"
            >
              <Icon :name="{ git: 'git-branch', files: 'upload', image: 'container', wordpress: 'globe' }[key]" :size="16" />
              {{ sources[key] }}{{s.live && (key==='wordpress' && !flow.wordpressReady || !flow.project&&f.type===0&&key!=='image') ?' · Not connected yet':''}}
            </UButton>
          </div>
          <p v-if="f.type===2 && f.source==='git'" class="taskHint">For finished files, such as a gh-pages branch. A project that must be built needs CI.</p>
          <p v-if="f.type===6 && f.source==='git'" class="taskHint">Keelstead installs the packages from your list. Nothing is compiled on the server.</p>
          <p v-if="f.type===1" class="taskHint">Send the finished program. To build from GitHub on every push, create the site first and then use Set up CI.</p>
          <p v-if="node" class="taskHint">Send the finished build. To build from GitHub on every push, create the site first and then use Set up CI.</p>
          <small v-if="f.type===0&&s.live&&!flow.project">Check files · Not connected yet</small>
          <p v-if="newWordPress">Keelstead gets the newest WordPress from wordpress.org.</p>
          <template v-else-if="project">
            <details v-if="f.type===1">
              <summary>Make a ZIP of the finished program</summary>
              <CopyCommand v-if="buildCommand" :command="buildCommand + '\nzip site.zip api'" />
              <small v-else>Not connected yet</small>
            </details>
            <details v-if="node"><summary>Make a ZIP of the finished build</summary>
              <p>Inside the finished build folder, include the start file and production packages.</p>
              <code>zip -qr ../release.zip . -x ".git/*" ".env*" ".npmrc"</code>
            </details>
            <ProjectFiles :form="f" :model="project" @check="project.check" @stop="project.stop" @reset="project.reset" @upload="project.send" @cancel-upload="project.cancelUpload" @add-token="s.projects?.open" @add-variables="addVariables"/>
            <StaticFolder v-if="f.type===2" :form="f" :result="project.result"/>
            <slot v-if="f.source==='git'" name="repositories"/>
          </template>
          <template v-else-if="f.source === 'git'">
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
            <slot name="repositories" />
          </template>
          <label v-else-if="f.source === 'files'" class="flowUpload">
            <Icon name="cloud-upload" :size="25" />
            <strong>{{ f.file || 'Choose a ZIP archive' }}</strong>
            <small>The file stays on this device.</small>
            <input aria-label="Choose ZIP archive" type="file" accept=".zip" @change="fileSelected" />
          </label>
          <label v-else-if="f.source === 'image'"
            >Release image
            <UInput
              v-model="f.image"
              variant="none"
              class="controlField"
              placeholder="ghcr.io/team/shop:1.0"
            />
            <small>Use a tag or digest. Each release keeps its exact image.</small>
            <small v-if="flow.image?.text" :class="{ red: flow.image.problem }" role="status">{{ flow.image.text }}</small>
          </label>
          <label v-else
            >Upstream URL
            <UInput
              v-model="f.upstream"
              variant="none"
              class="controlField"
              placeholder="https://origin.example.com"
            />
            <small>{{upstreamHint}}</small>
          </label>
          <ProxyCheck v-if="upstream" :result="upstream"/>
          <p v-if="image?.checking" role="status">Checking…</p>
          <template v-else-if="image">
            <p role="status">{{imageSummary(image)}}</p>
            <p class="banner" v-if="image.administrator">{{administrator}}</p>
            <p class="banner" v-if="!image.unread && !image.port && !f.port">{{portNote(image)}}</p>
          </template>
          <ImageAccess v-if="f.source==='image'" :connected="!!s.access" :info="s.access?.image(f.image)" @action="(...args)=>s.access.open(...args)"/>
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
            <strong>{{ f.previewAddress || 'Getting an address…' }}</strong>
            <small
              >Add your domain when you choose <b>Put online</b>.<template v-if="f.type!==2"> A private site can still send mail and
              contact external services.</template><template v-if="!flow.connected"> This preview uses local data only.</template></small
            >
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
              v-if="versions[kind] && !newWordPress"
              :label="kind + ' version'"
              v-model="f.version" @update:model-value="f.customVersion=true"
              :items="project && f.type===0 ? phpVersions : versions[kind]"
              v-bind="byImage"
            />
            <ProgramStart v-if="program" :program="program" v-model="f.startCommand" :image="f.source==='image'" :result="project?.result" @update:model-value="f.customStart=true" />
            <div v-if="f.type===0 && !newWordPress" class="taskField">Engine<strong>FrankenPHP</strong></div>
            <FlowSelect
              v-if="f.type === 0"
              label="Build preset"
              :model-value="f.preset"
              :items="presets"
              @update:model-value="f.customPreset=true;preset($event)"
            />
            <template v-if="newWordPress">
              <label
                >Site title<UInput class="controlField" variant="none" v-model="f.wpTitle" :disabled="unavailable" required
              /></label>
              <label
                >Administrator<UInput class="controlField" variant="none" v-model="f.wpAdmin" :disabled="unavailable" required
              /></label>
              <label
                >Admin email<UInput
                  class="controlField"
                  variant="none"
                  v-model="f.wpEmail"
                  :disabled="unavailable"
                  type="email"
                  required
              /></label>
              <AdministratorPassword ref="adminPassword" :disabled="unavailable"/>
            </template>
          </div>
          <p v-if="f.preset==='WooCommerce' && wordpress">Also installs the plugin WooCommerce.</p>
          <p v-if="wordpress && project">Your project brings its own WordPress. Fill its database with your own tool through Connect.</p>
          <small v-if="unavailable">{{ f.preset }} setup, MySQL and multisite · Not connected yet</small>
          <template v-if="newWordPress">
            <UCheckbox v-model="f.multi" :disabled="unavailable || f.private" label="Enable multisite" />
            <small>Sites are in folders, such as /shop/. You cannot change this later.</small>
            <small v-if="f.private">A network needs a domain.</small>
          </template>
          <UCheckbox
            :key="wordpress ? 'mysql' : 'postgres'"
            v-model="f.database"
            :disabled="unavailable || newWordPress"
            :label="'Create a private ' + (usingMysql ? 'MySQL' : 'PostgreSQL') + ' database'"
          />
          <small v-if="wordpress && f.database && flow.mysql && !flow.mysql.available">
            MySQL is {{ flow.mysql.reason.toLowerCase() }}.
            <template v-if="flow.mysql.command">An administrator can install it once on the server. <code>{{ flow.mysql.command }}</code></template>
            <template v-else>Start it in Services first.</template>
          </small>
          <DatabaseEngine v-if="chooseDatabase && f.database" v-model="f.databaseEngine" :mysql="flow.mysql" />
          <p v-if="f.type===6 && f.database" class="taskHint">SQLAlchemy · <code>{{ usingMysql ? 'mysql+pymysql://' : 'postgresql+psycopg://' }}</code></p>
          <template v-if="laravel && f.database">
            <UCheckbox v-model="f.migrate" label="Run database migrations" />
            <small>Creates your tables before the site goes online.</small>
            <small v-if="usingMysql && f.migrate">MySQL may keep table changes if a migration fails.</small>
          </template>
          <template v-if="!newWordPress">
          <details v-if="f.commandSet && flow.commands">
            <summary>Commands</summary>
            <fieldset :disabled="!!project?.locked"><CommandFields :program="program" :model-value="f.commandSet" :inspect="flow.commands.inspect" :no-database="!f.database" @update:model-value="changeCommands"/></fieldset>
          </details>
          <template v-else>
            <UButton variant="link" class="btn" disabled :title="flow.commandsNote || 'Not connected yet'">Commands{{ flow.commandsNote ? '' : ' · Not connected yet' }}</UButton>
            <small v-if="flow.commandsNote">{{ flow.commandsNote }}</small>
          </template>
          <details :open="flow.expanded.variables" @toggle="flow.expanded.variables = $event.target.open">
            <summary>
              Environment variables <span v-if="f.vars.length">({{ f.vars.length }})</span>
            </summary>
            <small
              >{{ flow.connected ? 'Values are encrypted on the server and never shown again.' : 'Use test values only.' }}
              Up to 500 variables, 16 KiB each, one line per value. The whole form must fit in 64 KiB.</small
            >
            <small v-if="supplied.length"><b>Supplied automatically</b> · {{ supplied.join(', ') }}</small>
            <small v-if="f.database && !supplied.includes('DATABASE_URL')"
              >Your database settings replace the automatic connection variables.</small
            >
            <EnvImport v-if="importing" :context="importContext" @pick="importVariables" @cancel="closeImport" />
            <div class="flowVars">
            <div v-for="(v, i) in f.vars" :key="i" class="flowVar">
              <UInput
                class="controlField"
                variant="none"
                aria-label="Variable name"
                v-model="v.name"
                placeholder="MAIL_PASSWORD"
              />
              <small v-if="project && reserved(f.type,v.name)" role="alert" class="red">{{ program.createHint }}</small>
              <span v-if="v.link" class="flowLinked">From the site’s database</span>
              <UInput
                v-else
                class="controlField"
                variant="none"
                aria-label="Variable value"
                type="password"
                autocomplete="new-password"
                v-model="v.value"
                :placeholder="v.empty ? 'Empty value' : flow.connected ? 'Value' : 'Test value'"
                @paste="singleLine"
              />
              <UButton class="link" variant="link" aria-label="Remove variable" @click="f.vars.splice(i, 1)"
                ><Icon name="trash-2"
              /></UButton>
            </div>
            </div>
            <div class="row wrap">
              <UButton class="link" variant="link" @click="f.vars.push({ name: '', value: '' })"
                ><Icon name="plus" /> Add variable</UButton
              >
              <UButton v-if="!importing" ref="importOpener" class="link" variant="link" @click="importing = true">Import .env</UButton>
            </div>
          </details>
          </template>
        </section>

        <details class="card" :open="flow.expanded.advanced" @toggle="flow.expanded.advanced = $event.target.open">
          <summary>Advanced settings</summary>
          <template v-if="newWordPress">
            <WordPressModes v-model="f.wpMode" :disabled="unavailable"/>
            <FlowSelect label="Language" :disabled="unavailable" v-model="f.wpLanguage" :items="flow.wpLanguages || [english]"/>
            <FlowSelect label="PHP version" :disabled="unavailable" v-model="f.version" :items="phpVersions" @update:model-value="f.customVersion=true"/>
          </template>
          <label v-if="f.type===6 && project">Package groups
            <UInput variant="none" class="controlField" v-model="f.packageGroups" :disabled="!!project.locked" />
            <small>Extras or groups from your project, separated by commas.</small>
          </label>
          <WritableFolders :type="f.type" v-if="project && container" :start="entry" :model="project" :model-value="f.folders" :root="f.root" :known="project.result?.folders" @update:model-value="f.customFolders=true;f.folders=$event"/>
          <template v-if="chooseDatabase && f.database">
            <label>Database name<UInput class="controlField" variant="none" v-model="f.databaseName" placeholder="Generate automatically" autocomplete="off" autocapitalize="off" /></label>
            <small>Optional. Use up to 31 lowercase letters, digits or underscores, starting with a letter.</small>
          </template>
          <template v-if="laravel">
            <h3 class="keyTitle">Application encryption key</h3>
            <div class="flowOptions" role="group" aria-label="Application encryption key">
              <UButton
                v-for="[mode, title] in [
                  ['generate', 'Generate automatically'],
                  ['existing', 'Use existing key']
                ]"
                :key="mode"
                variant="link"
                :aria-pressed="f.keyMode === mode"
                @click="selectKeyMode(mode)"
                >{{ title }}</UButton
              >
            </div>
            <small
              >Moving an existing application? Use its original key so Laravel can read previously encrypted
              data.</small
            >
            <label v-if="f.keyMode === 'existing'"
              >Existing application key
              <UInput
                v-model="f.keyValue"
                type="password"
                autocomplete="new-password"
                variant="none"
                class="controlField"
                placeholder="base64:…"
                @paste="singleLine"
              />
              <small v-if="!flow.connected">Use a test key in this preview.</small>
            </label>
          </template>
          <template v-if="f.type===4">
            <label>Health path<UInput class="controlField" variant="none" v-model="f.health" required/></label>
            <USwitch class="rSwitch" label="Preserve original Host" :model-value="f.preserve" @update:model-value="f.customPreserve=true;f.preserve=$event"/>
            <USwitch class="rSwitch" label="Follow DNS changes" v-model="f.follow" :disabled="!upstream?.canFollow"/>
          </template>
          <template v-if="f.type===3">
            <DockerFolders :paths="f.kept" :image="image || undefined" @change="f.customKept=true;f.kept=$event"/>
            <label>Start command
              <UInput class="controlField" variant="none" v-model="f.startCommand" @input="f.customStart=true" placeholder="Set by the image"/>
            </label>
          </template>
          <div v-if="container" class="formgrid">
            <label v-if="!newWordPress && f.type!==3"
              >{{ f.type === 2 || f.type === 0 ? 'Public folder' : 'Application folder' }}
              <UInput class="controlField" variant="none" v-model="f.root" @input="f.customRoot=true" />
            </label>
            <BrowseDirectory v-if="!newWordPress && f.type!==3" :root="f.root" :folders="project?.result?.directories" :connected="!s.live||!project?.result||!!project.result.directories" :reason="f.source==='image'?'This site runs from an image. Type the folder.':!project?.result?'Send the files first.':''" @select="(v)=>{f.customRoot=true;f.root=v}"/>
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
                >Memory limit ({{program?'MiB':'MB'}})<UInput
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
          <UCheckbox v-model="f.daily" :label="'Back up daily at '+scheduleTime('02:00')" />
        </details>
      </div>

      <section class="card flowSummary">
        <h2>Site summary</h2>
        <strong class="flowDomain">{{
          f.private ? f.previewAddress || 'Getting an address…' : f.domain.trim() || 'Your domain'
        }}</strong>
        <dl>
          <div>
            <dt>{{ newWordPress ? 'Source' : sources[f.source] }}</dt>
            <dd>{{ sourceName(f) || 'Choose a source' }}</dd>
          </div>
          <div v-if="container">
            <dt>Runtime</dt>
            <dd v-if="f.type===1">Go {{project ? goVersion || '—' : '· set by the image'}}</dd>
            <dd v-else>{{ kind }} {{ !newWordPress&&!project&&(flow.connected||[0,5,6].includes(f.type)&&f.source==='image') ? '· set by the image' : f.version }}</dd>
          </div>
          <div v-if="f.type===2"><dt>Public folder</dt><dd>{{f.root || "Choose a folder"}}</dd></div>
          <div v-if="program && project"><dt>Start command</dt><dd>{{ f.startCommand || "Required" }}</dd></div>
          <div v-if="f.type === 0">
            <dt>Build preset</dt>
            <dd>{{ f.preset }}</dd>
          </div>
          <div v-if="container">
            <dt>Database</dt>
            <dd>{{ f.database ? (usingMysql ? 'MySQL' : 'PostgreSQL') : 'None' }}<template v-if="f.database && chooseDatabase && f.databaseName"> · {{f.databaseName}}</template></dd>
          </div>
          <div v-if="laravel && f.database">
            <dt>Migrations</dt>
            <dd>{{ f.migrate ? 'Run before launch' : 'Skip' }}</dd>
          </div>
          <div v-if="laravel">
            <dt>Encryption key</dt>
            <dd>{{ f.keyMode === 'existing' ? 'Use existing' : 'Generate' }}</dd>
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
        <p v-if="flow.note" role="status">{{ flow.note }}</p>
        <p v-if="flow.locked">
          Upgrade the saved data on the server to create a site here: <code>{{ flow.locked }}</code>
        </p>
        <p v-if="checkNote" role="status">{{checkNote}}</p>
        <p v-if="commandError" class="red" role="alert">Commands · {{commandError}}</p>
        <div v-if="savingCommands" class="taskHint taskGap">Approve these commands once. They run before each new version goes online.</div>
        <ProxyPassword v-if="f.type===4"/>
        <OperatorFields v-if="savingCommands && !(s.live && flow.retry)" :sample="!s.live"/>
        <UButton type="submit" variant="link" class="primary" :disabled="proxyBlocked || dockerInvalid || !!needCheck || !!commandError || unavailable || flow.busy || !!flow.locked">
          <Icon :name="f.private ? 'lock-keyhole' : 'rocket'" />
          {{
            unavailable
              ? 'Not connected yet'
              : s.live && flow.retry
                ? 'Retry same request'
                : f.private
                  ? 'Create private preview'
                  : s.live && !flow.connected && !project
                    ? 'Review deployment'
                    : 'Create site and put it online'
          }}
        </UButton>
        <small><slot name="notice">Local draft only. Nothing is sent to the server.</slot></small>
      </section>
    </div>
  </form>
</template>
