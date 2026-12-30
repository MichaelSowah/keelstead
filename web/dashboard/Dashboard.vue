<script>
import { provideDashboard } from './context.js'
import DashboardHeader from './DashboardHeader.vue'
import ServerRail from './ServerRail.vue'
import SitesView from './SitesView.vue'
import SiteHeader from './SiteHeader.vue'
import DomainSettings from './DomainSettings.vue'
import DeploymentPanel from '../src/live/DeploymentPanel.vue'
import SiteOverview from './SiteOverview.vue'
import BackupStatus from './BackupStatus.vue'
import SiteStaging from './SiteStaging.vue'
import SiteLogs from './SiteLogs.vue'
import FileManager from './FileManager.vue'
import ServerView from './ServerView.vue'
import SettingsPanels from './SettingsPanels.vue'
import DashboardDialogs from './DashboardDialogs.vue'
import CiDeployment from './CiDeployment.vue'
import CiConfirm from './CiConfirm.vue'
import CommandResults from './CommandResults.vue'
import ProjectDialogs from './ProjectDialogs.vue'
import AccessDialog from './AccessDialog.vue'
import AuthPage from './AuthPage.vue'
import KeelsteadLogo from './KeelsteadLogo.vue'
import NotConnected from './NotConnected.vue'
// Every window says that the page behind it cannot be used.
const windows = { modal: { content: { 'aria-modal': 'true' } }, slideover: { content: { 'aria-modal': 'true' } } }
export default {
  components: {
    NotConnected,
    DashboardHeader,
    ServerRail,
    SitesView,
    SiteHeader,
    DomainSettings,
    DeploymentPanel,
    SiteOverview,
    BackupStatus,
    SiteStaging,
    SiteLogs,
    FileManager,
    ServerView,
    SettingsPanels,
    DashboardDialogs,
    KeelsteadLogo,
    CiDeployment, CiConfirm, ProjectDialogs, CommandResults, AccessDialog, AuthPage
  },
  setup: provideDashboard,
  data: () => ({ windows })
}
</script>
<template>
  <UApp>
    <UTheme :props="windows">
    <div
      class="root refined"
      :class="{
        adminArea: !s.login && s.area === 'server',
        compactRail: compactRail && s.area === 'server',
        signedOut: s.login,
        dark: s.mode
      }"
    >
      <DashboardHeader v-if="!s.login" />
      <ServerRail v-if="!s.login" />
      <main v-if="s.live && s.login && s.sessionView !== 'challenge'" class="sessionGate">
        <div class="authPanel">
          <div class="brand"><KeelsteadLogo /></div>
          <p v-if="s.sessionView === 'checking'" role="status">Checking session…</p>
          <template v-else>
            <p class="authError" role="alert">{{ s.authFailure }}</p>
            <UButton
              class="primary" variant="link" :disabled="s.authBusy"
              @click="checkConnection()"
            >
              <Icon name="refresh-cw" :size="16" />
              {{ s.retrySeconds ? 'Retry in ' + s.retrySeconds + 's' : 'Retry' }}
            </UButton>
          </template>
        </div>
      </main>
      <AuthPage
        v-else-if="s.login"
        :key="s.register"
        :register="s.register"
        :expired="s.expired"
        :can-create-admin="s.canCreateAdmin"
        :host="s.settings.Hostname"
        :email="s.previewEmail"
        :live="s.live"
        :failure="s.authFailure"
        :busy="s.authBusy" :code-step="s.codeStep" :retry-after="s.access?.retryAfter"
        @submit="login"
        @back="signInBack"
        @switch="switchAuth"
      />
      <div v-else class="workSpace" :inert="s.mobile">
        <main class="frame">
          <div class="banner taskRow bottom" v-if="s.access?.warning" role="status">
            Someone entered your password with a wrong code.
            <UButton class="link" variant="link" @click="s.access.open('password')">Change password</UButton>
            <UButton class="ic" variant="link" aria-label="Dismiss warning" @click="s.access.warning=false"><Icon name="x"/></UButton>
          </div>
          <slot name="walkthrough" :area="s.area" />
          <SitesView />
          <template v-if="curr && s.area === 'site'">
            <SiteHeader>
              <template v-if="$slots.siteActions" #actions><slot name="siteActions" /></template>
            </SiteHeader>
            <template v-if="!unread && !ready">
              <NotConnected/>
              <div class="taskRow card pad" v-if="s.page==='Routing'">
                <UButton v-for="text in ['Caddyfile','History','Review changes']" class="btn" variant="link" disabled title="Not connected yet">{{text}}</UButton>
              </div>
            </template>
            <template v-else-if="!unread">
            <CiDeployment v-if="s.page==='Deployments'"/>
            <template v-if="!s.ci?.page">
            <CommandResults v-if="['Overview','Deployments'].includes(s.page) && curr.lastCommands && (curr.lastCommands.commands?.length||curr.lastCommands.ci_skipped_commands||curr.lastCommands.keyName||curr.lastCommands.push)" class="card pad bottom" :result="curr.lastCommands" :ci="!!s.ci" @switch="s.ci.open(curr,true)" @migration="go('Deployments',curr,'Migrations')"  @backup="go('Backups',curr)"/>
            <div v-if="curr.newerImage" class="banner bottom taskRow">Newer PHP image available: {{curr.newerImage.from}} → {{curr.newerImage.to}}<UButton variant="link" class="link" :disabled="!!curr.project?.locked" @click="s.projects.version(curr)">Update</UButton></div>
            <DomainSettings />
            <DeploymentPanel
              v-if="s.live && (s.page === 'Deployments' || s.page === 'Overview')"
              :key="curr.id + s.page" :site="curr" :overview="s.page === 'Overview'"
            />
            <slot v-if="s.page === 'Overview'" name="overview" />
            <SiteOverview />
            <slot v-if="s.page === 'Overview'" name="activity" />
            <BackupStatus />

            <SiteStaging />
            <SiteLogs />

            <FileManager />

            <div v-if="s.page === 'Routing' && curr.ops?.routing?.loading" class="card empty" role="status">
              {{ curr.ops.routing.unread || 'Reading the routing settings…' }}
              <UButton v-if="curr.ops.routing.unread" class="link" variant="link" @click="curr.ops.routing.load()">Try again</UButton>
            </div>
            <Routing
              v-else-if="s.page === 'Routing' && curr.ops?.routing"
              :model="curr.ops.routing"
              :sample="!s.live"
              @save="curr.ops.routing.save" @load="curr.ops.routing.load" @apply="curr.ops.routing.apply" @version="curr.ops.routing.version"
              :key="curr.id"
              :site="curr"
              @change="record"
              @domains="go('Domains & SSL', curr)"
              @logs="go('Logs', curr)"
            />
            </template>
            </template>
          </template>
          <div v-if="s.area === 'site' && unread" class="card empty" role="status">
            <template v-if="s.siteProblem">
              <h2>Could not load this site</h2>
              <p>{{ s.siteProblem }}</p>
              <UButton class="primary" variant="link" @click="checkConnection()">Try again</UButton>
            </template>
            <h2 v-else>Loading site…</h2>
          </div>
          <div v-if="s.area !== 'site' || !unread" :class="{ serverArea: s.area === 'server' }">
            <div class="content">
              <ServerView />
              <slot
                name="jobs"
                v-if="s.area === 'server' && s.page === 'Activity' && s.tab === 'Jobs'"
                :model="{ jobs: s.jobs, paused: s.paused, taskDetails, pause }"
              />
              <SettingsPanels v-if="!s.ci?.page"/>
              <CiConfirm v-if="s.ci?.dialog" :sample="!s.live" :dialog="s.ci.dialog" @submit="s.ci.dialog.send($event)" @close="s.ci.dialog=null"/>
            </div>
          </div>
        </main>
      </div>
      <DashboardDialogs v-if="!s.live || !s.login" />
      <ProjectDialogs v-if="!s.login && s.projects"/>
      <AccessDialog v-if="!s.login && s.access?.dialog" :key="s.access.dialog.kind" :saved-tokens="!!(s.projects?.github?.length || s.projects?.composer?.some(row=>!row.onlyHost))" :model="s.access" :sample="!s.live"
        @action="s.access.open" @submit="s.access.submit" @close="s.access.close">
        <template v-if="$slots.qr" #qr="info"><slot name="qr" v-bind="info"/></template>
      </AccessDialog>
      <div id="notice" v-if="s.notice && !modal && !s.login" role="status">
        <Icon name="circle-check" />
        {{ s.notice }}
      </div>
      <slot name="footer" />
    </div>
    </UTheme>
  </UApp>
</template>
