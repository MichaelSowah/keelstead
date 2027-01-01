<script setup>
import {overLimit,limitMessage,size as diskSize} from './server.js'
import ProxyPassword from './ProxyPassword.vue'
import ProxyCheck from './ProxyCheck.vue'
import {proxyReady,upstreamHint} from './proxy.js'
import DockerFolders from './DockerFolders.vue'
import {foldersInvalid,cleanPath,administrator,interruption,stopFirstNotice} from './docker.js'
import { selectedProgram, programFor } from './programs.js'
import { staticVersion, removingVersions } from './staticSite.js'
import StaticFolder from './StaticFolder.vue'
import ProgramStart from './ProgramStart.vue'
import { computed } from 'vue'
import { useDashboard } from './context.js'
import { databaseBlock } from './database.js'
import { versions } from './data.js'
import ProjectFiles from './ProjectFiles.vue'
import DeployCommands from './DeployCommands.vue'
import OperatorFields from './OperatorFields.vue'
import ImageAccess from './ImageAccess.vue'
import ServingFields from './ServingFields.vue'
import {runtimeProblem} from './runtime.js'
import FlowSelect from './FlowSelect.vue'
const { s, go, clone } = useDashboard()
// The console passes its own flow. Fields it cannot send yet stay disabled.
const props = defineProps({ flow: Object })
const flow = props.flow || s.flow
const plan = flow.plan
// Labels and migrations need the newer saved data on the server.
const locked = computed(() => s.live && !flow.full)
const a = plan.a
const upstream=computed(()=>a.type===4 && flow.checkUpstream?.(plan.source,plan.serving?.healthPath || a.proxy?.health))
const description=computed(()=>a.type===3 && flow.describeImage?.(plan.source))
const missing=computed(()=>a.type===3 && (description.value?.checking || !!plan.kept && (!description.value || foldersInvalid(plan.kept,description.value))))
const proxyBlocked=computed(()=>a.type===4 && !proxyReady(upstream.value))
const stopFirst=computed(()=>a.type===3 && !!plan.kept?.length && (!a.ops?.docker?.paths?.length || a.ops.docker.stopFirst))
const isStatic = a.type === 2
const nextStatic = computed(()=>isStatic && plan.project && staticVersion(plan.project.form,plan.project.result,a.staticConfig))
// The server's own list, once a review gave one for these files.
const removing = computed(()=>plan.removes?.digest===nextStatic.value?.digest && plan.removes?.rows || removingVersions(a.releases,nextStatic.value?.digest))
const fileBlocked = computed(()=>!!plan.project && (plan.project.locked || (isStatic ? !nextStatic.value : !a.ops?.folders)))
const program = a.type===1 && !a.project ? undefined : programFor(a.type)
const versionFromImage = !!program || a.type === 1
const goProgram = computed(()=>selectedProgram(plan.project?.form.startCommand, plan.project?.result))
const programFiles = computed(()=>program && plan.project)
const startChanged = computed(()=>programFiles.value && plan.project.form.startCommand.trim()!==a.project.startCommand)
const startInvalid = computed(()=>programFiles.value && !!program.validate(plan.project.form.startCommand,plan.project.result))
const databaseIssue = computed(() => databaseBlock(a))
const backupBlocked = computed(() => !!databaseIssue.value && (plan.migrate || plan.backup))
// The server says whether the active image is a Laravel application, and why
// its migrations cannot run.
const laravel = computed(() => s.live ? plan.a.db.find((d) => d.main)?.migrations : a.settings['Build preset'] === 'Laravel')
const blocked = computed(() => s.live && !locked.value ? flow.migrationNote(laravel.value) : '')
// The server names the database that the commands get. It can be another one
// than the site has here, or none.
const main = computed(() => a.db.find((d) => d.main))
const database = computed(() => s.live ? plan.database : main.value?.name)
const servingInvalid=computed(()=>Object.entries(plan.serving||{}).some(([k,v])=>runtimeProblem(k,v)))
function deploy(event){
  if(startInvalid.value || proxyBlocked.value || flow.busy)return
  if(overLimit(a) || missing.value || fileBlocked.value || plan.project && !plan.project.result)return
  const prepared=plan.project?.result?.id
  if(a.type===3 && plan.kept)plan.kept=plan.kept.map(cleanPath)
  if(a.type!==4 && !plan.commands && !startChanged.value)return flow.deploy(prepared?{prepared}:undefined)
  const field=event.currentTarget.elements.password
  const password=field?.value
  if(field)field.value=''
  flow.deploy({password,...(a.type===4 && {approvedAddress:upstream.value.address}),...(prepared?{prepared}:{})})
}
function include(i,checked){
  plan.commands[i].include=checked
  plan.migrate=plan.commands.some(c=>c.include&&c.migration)
  if(plan.migrate)plan.backup=true
}
function stage(event) {
  if(s.rights?.manage===false || overLimit(a) || missing.value)return
  // It also passes the folder of a static site on.
  // The console checks another command first. The review of the staging copy
  // then asks for the password.
  if(s.live && (programFiles.value || isStatic))return flow.stage()
  if(startChanged.value){
    const field=event.currentTarget.form.elements.password
    if(!field?.reportValidity())return
    const password=field.value
    field.value=''
    if(!plan.approveStart?.({password}))return
  }
  if(plan.project){
    const r=plan.project.result
    if(r&&!fileBlocked.value) clone(a,null,r.commit?.shortId||r.file,plan.migrate,plan.serving,'',{
      prepared:r.id, commit:r.commit, file:r.file, version:a.type===1 ? goProgram.value?.version : plan.version,
      programs:r.programs, startCommand:plan.project.form.startCommand, pack:r.pack,
      ...(a.type===6 && {modules:r.modules, startFiles:r.startFiles, packageList:r.packageList}),
      staticConfig:nextStatic.value||undefined
    })
    return
  }
  if(s.live)return flow.stage()
  if(plan.kind==='image' && !s.access.allowed(plan.source))return
  clone(a, null, plan.source + ' · ' + plan.title, plan.migration,plan.serving,plan.kind==='image'?plan.source:'', plan.kept?{kept:[...plan.kept]}:null)
}
</script>
<template>
  <div class="flowNarrow">
    <UButton
      class="link backLink"
      variant="link"
      @click="go(['Deployments', 'Files & SSH'].includes(plan.origin) ? plan.origin : 'Overview', a)"
    >
      <Icon name="arrow-left" /> {{ a.name }}
    </UButton>
    <h1>Deploy update</h1>
    <p class="banner" v-if="overLimit(a)">{{limitMessage(a)}} {{diskSize(a.diskUsed)}}</p>
    <p v-if="s.live && a.stopped">This site is stopped. Start it before you deploy an update.</p>
    <p v-else-if="a.stopped">After private checks pass, the new release will start this site again.</p>
    <p v-else-if="stopFirst">{{stopFirstNotice}}</p>
    <p v-else>
      We’ll test this version privately before switching
      {{ a.privatePreview ? 'the preview' : 'visitors' }} to it.
    </p>
    <form class="card" @submit.prevent="deploy" @input="plan.error = ''">
      <template v-if="plan.project">
        <ProjectFiles update :form="plan.project.form" :model="plan.project" @check="plan.project.check" @stop="plan.project.stop" @refresh="plan.project.refresh" @upload="plan.project.send" @cancel-upload="plan.project.cancelUpload" @reset="plan.project.reset" @add-token="s.projects.open" @add-variables="plan.project.addVariables($event)"/>
        <div v-if="plan.project.result || programFiles && plan.project.error" class="taskReview">
          <template v-if="isStatic">
            <StaticFolder :form="plan.project.form" :result="plan.project.result"/>
            <div v-if="removing.length" role="status" class="banner">
              <strong>Files will be removed</strong>
              <p>You can no longer roll back to these.</p>
              <ul><li v-for="r in removing" :key="r.rev">r{{r.rev}} · {{r.title}}</li></ul>
            </div>
          </template>
          <template v-else-if="programFiles">
            <FlowSelect v-if="!program.built" :label="program.name+' version'" v-model="plan.version" @update:model-value="v => { if(a.type===6) plan.project.form.version=v }" :disabled="plan.retry" :items="a.ops?.source?.versions?.length ? a.ops.source.versions : versions[program.name]"/>
            <ProgramStart :program="program" v-model="plan.project.form.startCommand" :disabled="plan.retry" :result="plan.project.result" />
            <p v-if="program.built">Go {{a.version || '—'}}<template v-if="goProgram && goProgram.version!==a.version"> → {{goProgram.version || '—'}}</template></p>
            <p v-else>{{program.name}} {{a.version}}<template v-if="plan.version!==a.version"> → {{ plan.version }}</template></p>
            <p v-if="a.type===6 && plan.project.result?.changedPackages != null">Packages changed · {{plan.project.result.changedPackages}}</p>
            <p>Start command · {{a.project.startCommand}}<template v-if="startChanged"> → {{ plan.project.form.startCommand }}</template></p>
          </template>
          <strong v-else>PHP {{plan.version}} · {{a.ops?.folders?.root??a.settings['Root directory']}}</strong>
          <p v-if="!isStatic && !a.ops?.folders">Writable folders · Not connected yet</p>
          <p v-for="row in a.ops?.folders?.rows">{{row.path}} · {{row.kind==='kept'?'Kept':'New for each version'}}</p>
        </div>
      </template>
      <template v-else-if="plan.kind === 'git'">
        <h2 class="row"><Icon name="git-branch" />{{ plan.source }} · {{ a.repo.Branch }}</h2>
        <ul class="flowCommits">
          <li v-for="(change, i) in plan.changes" :key="change">
            <Icon name="git-commit-horizontal" /> {{ change }}
            <small>{{ i ? '1 hr ago' : '20 min ago' }}</small>
          </li>
        </ul>
      </template>
      <template v-else>
        <h2>New release</h2>
        <label>Release label<UInput variant="none" class="controlField" v-model="plan.title" :disabled="locked" :readonly="plan.retry" /><small v-if="locked">Upgrade the saved data on the server to use labels and migrations: <code>{{ flow.command }}</code></small></label>
        <label v-if="plan.kind === 'files'" class="flowUpload">
          <Icon name="cloud-upload" :size="25" />
          <strong>{{ plan.source || 'Choose a ZIP archive' }}</strong>
          <small>Review only · The file stays on this device.</small>
          <input
            aria-label="Choose ZIP archive"
            type="file"
            accept=".zip"
            @change="plan.source = $event.target.files[0]?.name || ''"
          />
        </label>
        <label v-else
          >{{ plan.kind === 'proxy' ? 'Upstream URL' : 'Release image' }}
          <small v-if="s.rights?.server===false">Your role cannot do this.</small>
          <UInput variant="none" class="controlField" v-model.trim="plan.source" :disabled="s.rights?.server===false" :readonly="plan.retry"
            :placeholder="plan.repository && plan.repository + ':1.0'" spellcheck="false" autocapitalize="none" />
        </label>
        <template v-if="a.type===4">
          <small>{{upstreamHint}}</small>
          <ProxyCheck :result="upstream"/>
          <small v-if="!flow.checkUpstream">Not connected yet</small>
        </template>
        <template v-if="a.type===3">
          <p v-if="description?.checking" role="status">Checking…</p>
          <p v-else-if="!plan.kept">Kept folders · {{a.ops?.docker?.locked || (a.ops?.docker?.loading ? 'Loading…' : 'Not connected yet')}}</p>
          <template v-else>
            <p v-if="plan.kept.length">Kept folders · {{plan.kept.join(', ')}}</p>
            <p v-if="description?.administrator" class="banner">{{administrator}}</p>
            <DockerFolders v-if="description" update :paths="plan.kept" :image="description" @change="plan.kept=$event"/>
            <p v-if="stopFirst" class="banner">{{interruption}}</p>
          </template>
        </template>
        <ImageAccess v-if="plan.kind==='image'" :connected="!!s.access" :info="s.access?.image(plan.source)" @action="(...args)=>s.access.open(...args)"/>
        <small v-if="flow.image?.text" :class="{ red: flow.image.problem }" role="status">{{ flow.image.text }}</small>
        <small v-if="plan.repository">Approved repository {{ plan.repository }}</small>
        <FlowSelect
          v-if="versions[a.kind] || a.type===1"
          v-bind="s.live || versionFromImage ? { disabled: true, placeholder: 'Set by the image' } : {}"
          label="Runtime version"
          :model-value="versionFromImage ? undefined : plan.version" @update:model-value="plan.version=$event"
          :items="versions[a.kind] || []"
        />
      </template>
      <template v-if="!plan.project||plan.project.result">
      <ServingFields v-if="a.container || a.type===4" :disabled="!plan.active" :note="plan.servingNote" :proxy="a.type===4" :active="plan.active||{}" :changes="plan.serving" @change="plan.serving=$event;plan.error=''"/>
      <template v-if="plan.commands">
       <DeployCommands :docker="a.type===3" :commands="plan.commands" :approved="plan.approved" :database="database" :listed="!!main" :backup="plan.backup" @include="include" @backup="plan.backup=$event" @review="go('Deployments', a, 'Commands')"/>
       <p v-if="plan.migrate && database && main?.engine==='mysql-8.0'">MySQL may keep partial table changes if a migration fails. Use the verified backup to recover.</p>
      </template>
      <template v-else>
      <div v-if="a.container" class="taskRow">
        <UButton type="button" variant="link" class="btn" :disabled="!plan.canSave" :title="plan.commandNote || 'Not connected yet'" @click="go('Deployments', a, 'Commands')">Commands{{ plan.commandNote ? '' : ' · Not connected yet' }}</UButton>
        <small v-if="plan.commandNote">{{ plan.commandNote }}</small>
      </div>
      <template v-if="plan.migration">
        <h3>Database change</h3>
        <p>
          This update needs a gift cards table. Running migrations adds it. Rolling back the code keeps the
          table and its data.
        </p>
      </template>
      <template v-if="a.db.length && laravel">
        <UCheckbox v-model="plan.migrate" :disabled="locked || !!blocked || plan.retry" :label="s.live ? 'Run Laravel database migrations' : 'Run database migrations'" />
        <small v-if="blocked">{{ blocked }}</small>
        <small v-else
          >Changes your existing tables. Some migrations remove data. A verified backup runs first.</small
        >
      </template>
      <template v-if="plan.migrate">
        <p v-if="a.db.length>1">Only the main database <strong>{{a.db.find(d=>d.main)?.name}}</strong> will be migrated.</p>
        <p v-if="a.db.some(d=>d.main && d.engine==='mysql-8.0')">MySQL may keep partial table changes if a migration fails. Use the verified backup to recover.</p>
        <p class="row" role="status">
          <Icon name="lock-keyhole" /> Back up before updating · Required for migrations
        </p>
        <slot name="password" />
      </template>
      <UCheckbox v-else-if="a.db.length" v-model="plan.backup" :disabled="plan.retry" label="Back up the site before updating" />
      </template>
      <p v-if="backupBlocked" class="banner" role="status">
        {{ databaseIssue }} This update needs a backup.
        <UButton variant="link" class="link" @click="go('Database', a)">Open Database</UButton>
      </p>
      <p v-if="a.stage">Your existing staging copy will need refreshing after deployment.</p>
      <p v-if="a.restartRequired || a.stored?.pending">The new release will use your saved variables.</p>
      <p v-if="plan.error" class="red" role="alert">{{ plan.error }}</p>
      <template v-if="startChanged || plan.commands && plan.migrate && (a.retryMigration || plan.retryMigration)">
       <p v-if="!startChanged" class="banner">The previous migration failed or its result is unknown. Check your database before trying again.</p>
       <OperatorFields v-if="!s.live || !plan.retry" :sample="!s.live"/>
      </template>
      <ProxyPassword v-if="a.type===4"/>
      <div class="row wrap flowButtons">
        <UButton type="submit" class="primary" variant="link" :disabled="overLimit(a) || proxyBlocked || missing || startInvalid || fileBlocked || flow.busy || plan.reading || servingInvalid || backupBlocked || (s.live && a.stopped)"
          ><Icon name="rocket" /> {{ plan.retry ? 'Retry same request' : plan.project?'Deploy':'Deploy update' }}</UButton
        >
        <UButton v-if="plan.project||['git','image'].includes(plan.kind)" class="btn" variant="link" :disabled="s.rights?.manage===false || overLimit(a) || missing || startInvalid || fileBlocked || s.live && !plan.project && (flow.busy || plan.retry) || !!databaseIssue || servingInvalid" :title="databaseIssue || undefined" @click="stage">
          <Icon name="git-branch" /> Try in staging
        </UButton>
      </div>
      </template>
    </form>
  </div>
</template>
