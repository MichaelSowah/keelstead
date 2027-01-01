<script>
import SystemServices from './SystemServices.vue'
import ServerSettings from './ServerSettings.vue'
import BackupDestinations from './BackupDestinations.vue'
import FirewallRules from './FirewallRules.vue'
import SiteDiskUsage from './SiteDiskUsage.vue'
import PanelAccess from './PanelAccess.vue'
import MetricAlerts from './MetricAlerts.vue'
import NotificationSettings from './NotificationSettings.vue'
import SiteChecks from './SiteChecks.vue'
import TeamUsers from './TeamUsers.vue'
import AuditFilters from './AuditFilters.vue'
import WordPressPanel from './WordPressPanel.vue'
import CloudflareReview from './CloudflareReview.vue'
import TrafficRestrictions from './TrafficRestrictions.vue'
import TrafficRules from './TrafficRules.vue'
import SftpAccounts from './SftpAccounts.vue'
import CachePolicy from './CachePolicy.vue'
import BackupSchedules from './BackupSchedules.vue'
import { useDashboard } from './context.js'
import DashboardPanel from './DashboardPanel.vue'
import ListPager from '../src/ListPager.vue'
import CataloguePanel from '../src/live/CataloguePanel.vue'
import SiteResult from './SiteResult.vue'
import RuntimePanel from '../src/live/RuntimePanel.vue'
import RecordTable from './RecordTable.vue'
import VariablesPanel from './VariablesPanel.vue'
import Commands from './Commands.vue'
import CronJobs from './CronJobs.vue'
import WorkerDialog from './WorkerDialog.vue'
import Domains from './Domains.vue'
import AccessSecrets from './AccessSecrets.vue'
import WritableFolders from './WritableFolders.vue'
import CiAccess from './CiAccess.vue'
import {programFor} from './programs.js'
import {wordpressRow} from './wordpress.js'
import { staticClosed, staticShort } from './staticSite.js'
import PhpRuntimes from './PhpRuntimes.vue'
import ReleaseSource from './ReleaseSource.vue'
import StaticSettings from './StaticSettings.vue'
import ProxyRuntime from './ProxyRuntime.vue'
import DockerRuntime from './DockerRuntime.vue'
import RuntimeSettings from './RuntimeSettings.vue'
import RegistryPanel from './RegistryPanel.vue'
import ReviewPassword from './ReviewPassword.vue'
export default {
  inject: { runtimeAction: { default: null } },
  components: { SystemServices, ServerSettings, BackupDestinations, FirewallRules, SiteDiskUsage, PanelAccess, SiteChecks,MetricAlerts,NotificationSettings,TeamUsers, AuditFilters, ProxyRuntime, DockerRuntime, WordPressPanel, BackupSchedules, CachePolicy, SftpAccounts, TrafficRules, CloudflareReview, TrafficRestrictions, CiAccess, AccessSecrets, WritableFolders, PhpRuntimes, ReleaseSource, CronJobs, WorkerDialog, Commands, Domains, StaticSettings, RuntimeSettings, RegistryPanel, SiteResult, CataloguePanel, RuntimePanel, DashboardPanel, RecordTable, VariablesPanel, ListPager, ReviewPassword },
  setup: useDashboard,
  computed:{scheduleModel(){return this.curr ? this.curr.ops?.schedule : this.s.schedule}},
  methods: {
    // The server connects these panels one after the other.
    tools(title) { return this.s.tools?.panels?.includes(title) === false ? undefined : this.s.tools },
    programFor,
    wordpressRow,
    staticClosed,
    staticShort,
    liveRuntime(p) {
      return this.s.live && !this.curr?.privateRecovery && p === 'Workers'
    }
  }
}
</script>
<template>
  <RegistryPanel v-if="s.area==='server' && s.page==='Settings' && s.tab==='Integrations'" class="card bottom"
    :connected="!!s.access" v-bind="s.access||{}" @action="(...args)=>s.access.open(...args)"/>
  <AccessSecrets v-if="s.area==='server'&&s.page==='Settings'&&s.tab==='Integrations'" panels :model="s.projects" :enabled="s.access?.enabled" @open="s.projects?.open" @enable="s.access.open('enable')"/>
  <div class="card pad bottom taskRow" v-if="s.area==='server' && s.page==='Settings' && s.tab==='Integrations'">
    <strong>CI access</strong><small v-if="!s.ci">Not connected yet</small><UButton variant="link" class="btn" :disabled="!s.ci" @click="go('Settings',null,'CI access')">Manage keys</UButton>
  </div>
  <div class="card" v-if="s.area==='server'&&s.page==='Settings'&&s.tab==='CI access'&&!ready"><CiAccess/></div>
  <WorkerDialog v-if="curr?.ops?.worker?.visible && s.page==='Workers & Cron'" :model="curr.ops.worker" :sample="!s.live" @close="curr.ops.worker.visible=false" @save="curr.ops.worker.save"/>
  <SiteChecks v-if="curr && s.area==='site' && s.page==='Settings' && !curr.staging" :key="curr.id" :site="curr" :model="s.notifications" :denied="s.rights?.manage===false"/>
  <WordPressPanel v-if="s.area==='site' && curr?.wp && s.page==='Settings'" id="wordpress" :key="curr.id"
    :model="curr.ops?.wordpress" :denied="s.rights?.manage===false" :info="curr.wp" :sample="!s.live"
    @action="(...args)=>curr.ops.wordpress.action(...args)" @queue="curr.ops.wordpress.queue($event)"
    @reset="curr.ops.wordpress.reset()" @open="curr.ops.wordpress.open($event)"
    @stage="curr.ops.wordpress.stage()" @review="curr.ops.wordpress.review($event)"
    @activate="(...args)=>curr.ops.wordpress.activate(...args)" @remove="curr.ops.wordpress.remove($event)"/>
  <DashboardPanel
    v-for="({ recs, title, p, t, off: closed }, i) in shownPanels"
    :key="s.area + s.sid + s.page + title"
    :id="sl(title)"
    :title="title"
    :count="title==='SSH & SFTP'?curr.ops?.sftp?.rows?.length:title==='IP and bot rules'?curr.ops?.trafficRules?.rows?.length:title==='CI access'?null:title==='Runtimes'&&s.projects?.runtimes?s.projects.runtimes.rows.length+(s.projects.nodeRuntimes?.rows.length||0)+(s.projects.pythonRuntimes?.rows.length||0):closed || liveRuntime(p) ? null : s.live && title === 'Migrations' ? curr.migrationTotal : recs.rows?.length"
    :show-header="!recs.config"
    :denied="!!curr && (s.rights?.readOnly || s.rights?.blockedPanels?.includes(title) || title==='Build settings'&&s.rights?.server===false)"
    :collapsible="!!curr"
    :initial="i === 0 && !['Backups', 'Files & SSH'].includes(s.page)"
  >
    <template #action>
      <UButton v-if="title==='Runtimes' && !s.projects?.runtimes" class="btn smallbtn" variant="link" disabled>Install · Not connected yet</UButton>
      <UButton
        variant="link"
        color="neutral"
        v-if="title!=='IP and bot rules' && title!=='Variables' && title!=='SSH & SFTP' && !(title==='Schedules' && scheduleModel) && p !== 'Domains' && !liveRuntime(p) && recs.add && !editing && !closed"
        class="btn smallbtn"
        v-bind="recs.add.attrs"
        @click.stop.prevent="!recs.add.attrs?.disabled && recs.add.fn()"
      >
        <Icon v-if="recs.add.icon" :name="recs.add.icon" :size="15" />
        {{ recs.add.name }}
      </UButton>
    </template>
    <p v-if="p === 'Backups' && !curr && recs.add?.attrs?.disabled && recs.add.attrs.title" class="banner" role="status">
      {{ recs.add.attrs.title }}
    </p>
    <TrafficRestrictions v-if="curr && title==='Security'" :model="curr.ops?.traffic" :sample="!s.live" @save="curr.ops.traffic.save($event)" @routing="go('Routing',curr)"/>
    <TrafficRules v-else-if="curr && title==='IP and bot rules'" :model="curr.ops?.trafficRules" :sample="!s.live" @save="curr.ops.trafficRules.save($event)" @remove="curr.ops.trafficRules.remove($event)"/>
    <SftpAccounts v-else-if="curr && title==='SSH & SFTP'" :model="curr.ops?.sftp" :sample="!s.live" :generate="curr.ops?.sftp?.generate" @save="curr.ops.sftp.save($event)" @reset="curr.ops.sftp.reset()"/>
    <CachePolicy v-else-if="curr && title==='Cache'" :model="curr.ops?.cache" :sample="!s.live" @save="curr.ops.cache.save($event)" @purge="curr.ops.cache.purge($event)" @reset="curr.ops.cache.reset()"/>
    <BackupSchedules v-else-if="title==='Schedules' && scheduleModel" :model="scheduleModel" :sample="!s.live" @save="scheduleModel.save($event)" @reset="scheduleModel.reset()"/>
    <CiAccess v-else-if="title==='CI access'" :sites="active" :keys="s.ci?.keys" :model="s.ci" @open="s.ci.open($event)" @stop="(site,key)=>s.ci.confirm(site,'stop',key)" @allow="(site,key)=>s.ci.confirm(site,'allow',key)" @discard="(site,key)=>s.ci.discard(site,key)"/>
    <template v-else-if="title==='Runtimes' && s.projects?.runtimes">
    <PhpRuntimes :model="s.projects?.runtimes" @install="s.projects?.runtimes.install" @use="s.projects?.runtimes.use"/>
    <PhpRuntimes runtime="Node.js" :model="s.projects.nodeRuntimes" @install="s.projects.nodeRuntimes.install($event)" @use="s.projects.nodeRuntimes.use"/>
    <PhpRuntimes runtime="Python" :model="s.projects.pythonRuntimes" @install="(...x) => s.projects.pythonRuntimes.install(...x)" @use="(...x) => s.projects.pythonRuntimes.use(...x)"/>
    </template>
    <div v-else-if="title==='Build settings' && curr.type===2 && !curr.project" class="pad">
      <UButton class="btn" variant="link" disabled>Edit release source</UButton> {{ staticClosed(curr) }}
    </div>
    <div v-else-if="title==='Build settings' && (curr.type===5 || curr.type===1 && curr.project)" class="pad">{{curr.project?'Upload files · ZIP':'Docker image'}}</div>
    <div v-else-if="title==='Build settings' && curr.sourceKind==='wordpress'" class="pad">New WordPress</div>
    <ReleaseSource v-else-if="title==='Build settings'&&(curr.type===0||curr.type===6||curr.type===2&&curr.project)&&s.projects" :project="curr.project" :model="curr.ops?.source" :sample="!s.live" @edit="curr.ops.source.edit?.()" @save="s.projects.source(curr,$event)"/>
    <Domains v-else-if="p==='Domains' && curr.ops" :model="curr.ops.domains" :private-site="curr.privatePreview" :sample="!s.live"
    @action="curr.ops.domains.action" @lookup="curr.ops.domains.lookup" @close="curr.ops.domains.close"/>
    <Commands :program="curr.type===1 && !curr.project ? undefined : programFor(curr.type)" v-else-if="title==='Commands'" :sample="!s.live" :model="curr.ops?.commands" :no-database="!curr.db.length"
      @edit="curr.ops.commands.edit()" @save="curr.ops.commands.save($event)"/>
    <CronJobs :read-only="s.rights?.manage===false" v-else-if="title==='Cron jobs'" :model="curr.ops?.cron" :sample="!s.live" :scheduler="curr.ops?.cron?.scheduler ?? curr.scheduler" :paused="curr.ops?.cron?.paused ?? s.flow?.deploying(curr)" @action="curr.ops.cron.action" @close="curr.ops.cron.close"/>
    <p v-else-if="closed" class="empty">Not connected yet</p>
    <template v-else-if="liveRuntime(p)">
     <RuntimePanel :site="curr" :title="title"/>
     <UButton v-if="title==='Worker groups' && !curr.ops?.worker" disabled variant="link" class="btn" title="Not connected yet">Own command · Not connected yet</UButton>
    </template>
    <template v-else>
    <div class="taskRow pad" v-if="p==='Domains' && !curr.ops">
      <UButton v-for="op in ['Add domains','Install certificate','Make main','Edit','Remove']" class="btn" variant="link" disabled title="Not connected yet">{{op}}</UButton>
      <small>Not connected yet</small>
    </div>
    <div class="banner" v-if="p === 'Workers' && t === 'Worker groups' && health(curr)">
      A worker is missing. The active scheduler can keep running.
      <UButton variant="link" color="neutral" class="link" v-bind="off('runChecks')" @click="runChecks(curr)">Reconcile workers</UButton>
    </div>
    <div class="banner" v-if="p === 'Jobs' && s.paused">
      Queue paused. New captures wait until the queue resumes.
    </div>
    <div class="banner" v-if="t === 'Restore'">
      {{ curr?.restoreNote || 'Restores require the local CLI. Review a recovery point for next steps.' }}
      <UButton v-if="curr?.restoreSteps" variant="link" color="neutral" class="link" @click="reviewRestore(curr)">Review steps</UButton>
    </div>
    <div class="between tools" v-if="p === 'Files'">
      <UButton variant="link" color="neutral" class="link" @click="s.folder = '/'">
        <Icon name="folder" />
        Root {{ s.folder }}
      </UButton>
      <UButton
        variant="link"
        color="neutral"
        v-if="s.folder !== '/public'"
        class="btn"
        @click="fileAdd(curr, false, true)"
      >
        New file
      </UButton>
      <UButton
        variant="link"
        color="neutral"
        v-if="s.folder !== '/public'"
        class="btn"
        @click="fileAdd(curr, true)"
      >
        New folder
      </UButton>
    </div>
    <div class="pad row wrap" v-if="p === 'Integrations' && t === 'Snapshots'">
      <UButton disabled variant="link" class="btn">Create snapshot</UButton>
      <UButton disabled variant="link" class="btn">Add snapshot policy</UButton> Not connected yet
    </div>
    <div v-if="title==='Build settings'&&curr.type===0&&!s.projects" class="taskRow pad">{{s.live?'Not connected yet':'A site made from an image stays one. Create a new site to use files.'}}<UButton class="btn" variant="link" disabled>Edit release source</UButton></div>
    <div class="pad config" v-if="recs?.config && !(s.live && title==='Build settings' && curr.type===2)">
      <ProxyRuntime v-if="title==='Runtime' && curr.type===4" :key="curr.id"
        :info="curr.proxy || {upstream:curr.settings?.Upstream,address:curr.settings?.['Pinned address'],health:curr.settings?.['Health path']}"
        :model="curr.ops?.proxy" :blocked="s.rights?.server===false || !!s.flow?.deploying(curr)" @save="curr.ops.proxy.save($event)" @reset="curr.ops.proxy.reset()"/>
      <StaticSettings v-else-if="title==='Runtime' && curr.type===2" :model="curr.ops?.staticSettings" :blocked="!!s.flow?.deploying(curr)"
        @edit="curr.ops.staticSettings.reset()" @save="curr.ops.staticSettings.save($event)"/>
      <RuntimeSettings :stop-first="!!curr.ops?.docker?.stopFirst" :program="curr.type===1 && !curr.project && !curr.programRuntime ? undefined : programFor(curr.type)" :start="curr.ops?.start" :sample="!s.live" @reset-start="curr.ops.start.reset()" @save-start="curr.ops.start.save($event)" :php-model="curr.ops?.php" @save-php="curr.ops.php.save($event)" @edit-php="curr.ops.php.edit()" @routing="go('Routing',curr)" :project="curr.project" :version="curr.version" @version="s.projects.version(curr)" v-else-if="title==='Runtime' && s.runtime" :key="curr.id"
        :rows="s.runtime.rows(curr)" :free="s.runtime.free" :workers="curr.workers" :scheduler="curr.scheduler" :variables="!!(curr.restartRequired || curr.stored?.pending)" :php="curr.php || s.live && curr.type===0"
        :blocked="s.flow?.deploying(curr)?'Wait for the deployment to finish.':''"
        :extra="recs.fields.filter(([k])=>!(curr.type===3 && k==='Source') && !['HTTP port','Health path','Memory limit','Grace period','Engine'].includes(k)).map(row=>curr.wp ? wordpressRow(row,curr.wp) : row)"
        v-bind="curr.runtimeState||{}" @edit="curr.runtimeState={}" @save="s.runtime.save(curr,$event)">
        <DockerRuntime v-if="curr.type===3" :source="curr.settings?.Source" :model="curr.ops?.docker" :sample="!s.live"
          :blocked="!!s.flow?.deploying(curr)" @save="curr.ops.docker.save($event)" @reset="curr.ops.docker.reset()"/>
      </RuntimeSettings>
      <div v-else class="between">
        <h2>{{ recs.config }}</h2>
        <UButton
          variant="link"
          color="neutral"
          v-if="editing?.key !== title"
          class="btn"
          v-bind="recs.attrs"
          @click="!recs.attrs?.disabled && inlineAt(title, recs.edit)"
        >
          <Icon name="pencil" />
          Edit
        </UButton>
      </div>
      <WritableFolders :type="curr.type" v-if="title==='Runtime' && (curr.type===0 && (curr.project||!s.projects) || programFor(curr.type) && curr.project)" :start="programFor(curr.type)?.entry?.(curr.project.startCommand,curr.project)" settings :sample="!s.live" :root="curr.ops?.folders?.root??curr.settings['Root directory']" :model-value="curr.ops?.folders?.rows" :model="curr.ops?.folders" @save="curr.ops?.folders?.save" @close="curr.ops?.folders?.close" @delete-data="curr.ops?.folders?.deleteData"/>
      <template v-if="editing?.key === title">
        <form class="editArea" @submit.prevent="saveEdit" @keydown.esc.stop="editing = null" autocomplete="off">
          <p v-if="editing.text">{{ editing.text }}</p>
          <dl>
            <div v-for="[key, opts, min, max] in editing.fields">
              <dt>
                <label :for="'draft-' + sl(key)">{{ key }}</label>
                <small v-if="fieldHelp[key]">{{ fieldHelp[key] }}</small>
              </dt>
              <dd>
                <USelect
                  v-if="Array.isArray(opts)"
                  :items="opts"
                  :id="'draft-' + sl(key)"
                  :aria-label="key"
                  v-model="editing.values[key]"
                  required
                  class="ksSelect"
                  :selected-icon="checkmark"
                  :ui="{ content: 'ksChoices' }"
                >
                  <template #trailing><Icon name="chevron-down" :size="15" /></template>
                </USelect>
                <UInput
                  class="ksInput"
                  v-else
                  :id="'draft-' + sl(key)"
                  :aria-label="key"
                  v-model="editing.values[key]"
                  :type="opts || 'text'"
                  :min="min"
                  :max="max"
                  required
                />
              </dd>
            </div>
            <div v-if="editing.values.Schedule === 'Custom'">
              <dt>Cron expression</dt>
              <dd><UInput class="ksInput" v-model="editing.values.Expression" required /></dd>
            </div>
          </dl>
          <dl v-if="recs.locked">
            <div v-for="[key, value] in recs.fields.filter(([k]) => recs.locked.includes(k))" :key="key">
              <dt>{{ key }}<small>Not connected yet</small></dt>
              <dd><UInput :aria-label="key" disabled :model-value="value" /></dd>
            </div>
          </dl>
          <p class="red" role="alert" v-if="editing.error">{{ editing.error }}</p>
          <div class="end">
            <UButton type="button" color="neutral" variant="outline" @click="editing = null">Cancel</UButton>
            <UButton type="submit" :disabled="!hasChanges">{{ editing.label }}</UButton>
          </div>
        </form>
      </template>
      <template v-else>
        <p v-if="recs.tip && !(title==='Runtime' && (s.runtime||curr?.type===2||curr?.type===4))">{{ recs.tip }}</p>
        <dl v-if="!(title==='Runtime' && (s.runtime||curr?.type===2||curr?.type===4))">
          <div v-for="[k, v] in recs.fields">
            <dt>
              {{ k }}
              <small v-if="k==='Engine' && curr?.php">{{ curr.project ? 'Set by Keelstead' : 'Set by the image' }}</small>
              <small v-else-if="recs.locked?.includes(k)">Not connected yet</small>
              <small v-else-if="fieldHelp[k]">{{ fieldHelp[k] }}</small>
            </dt>
            <dd>{{ v }}</dd>
          </div>
        </dl>
        <div class="row wrap taskGap" v-if="p === 'Settings' && curr">
          <UButton variant="link" color="neutral" class="btn" v-if="s.live && curr.container && curr.stored"
            :disabled="curr.stored.uploads || curr.privateRecovery || !!curr.wp && !curr.wp.project" :title="curr.wp && !curr.wp.project ? 'WordPress keeps its uploads already.' : undefined" @click="runtimeAction(curr,'uploads-enable')">Enable persistent uploads</UButton>
          <UButton v-if="s.live && curr.container && !curr.staging && !curr.stopped" variant="link" color="neutral" class="btn"
            :disabled="!curr.rev || curr.privateRecovery || s.update.results[curr.id]?.kind === 'working'" @click="restartSite(curr)">Restart</UButton>
          <UButton v-if="!s.live && s.flow && curr.container && !curr.stopped" variant="link" color="neutral" class="btn"
            :disabled="s.rights?.readOnly || s.flow.deploying(curr)" @click="s.flow.restart(curr)">Restart</UButton>
          <UButton variant="link" color="neutral" class="btn" v-bind="off('stopSite')" :disabled="off('stopSite').disabled || s.live && !!staticClosed(curr)" @click="stopSite(curr)">
            {{ curr.stopped ? 'Start site' : 'Stop site' }}{{s.live ? staticShort(curr) : ''}}
          </UButton>
          <UButton variant="link" color="neutral" class="btn red" v-bind="off('retire')" :disabled="curr.privateRecovery || off('retire').disabled" @click="retire(curr)">Retire site</UButton>
        </div>
      </template>
      <div v-if="s.live && title==='Runtime' && !s.runtime && ![2,4].includes(curr.type)" class="taskRow taskGap">
        <UButton class="primary" variant="link" disabled title="Not connected yet">Save and restart</UButton>
        <UButton class="btn" variant="link" disabled title="Not connected yet">Save for later</UButton>
        <small>Not connected yet</small>
      </div>
      <SiteResult v-if="p === 'Settings' && curr" place="Settings" />
    </div>
    <!-- What the variables wait for. Above the list, which can be long. -->
    <div v-if="title==='Variables'" id="variable-notes"></div>
    <VariablesPanel v-if="title==='Variables' && recs?.rows && !closed" :records="recs" @action="action => action.fn()" />
    <SystemServices v-if="title==='System services'" :model="tools('System services')" :rows="s.services" :code="s.access?.enabled"/>
    <ServerSettings v-if="title==='General'" :model="s.storage?.server||tools('General')" :settings="s.storage?s.storage.server.settings:s.settings" :facts="s.storage?s.storage.server.facts:s.live?s.serverCard?.facts||[]:serverCard.facts"/>
    <BackupDestinations v-if="title==='Destinations'" :model="s.storage?.places||tools('Destinations')" :rows="s.destinations" :code="s.access?.enabled"/>
    <FirewallRules v-if="title==='Firewall'" :model="tools('Firewall')" :code="s.access?.enabled"/>
    <PanelAccess v-if="title==='Panel access'" :model="s.panelAccess" :people="s.roles" :code="s.access?.enabled"/>
    <NotificationSettings v-if="title==='Notifications'" :model="s.notifications" :code="s.access?.enabled"/>
    <MetricAlerts v-if="title==='Alerts'" :model="s.notifications" :code="s.access?.enabled" @notifications="go('Settings',null,'Notifications')"/>
    <TeamUsers v-if="title==='Users & roles'" :model="s.accounts" :rows="s.roles" :sites="s.accounts?.sites || active" :keys="s.accounts?.keys || s.ci?.keys" :code="s.access?.enabled"
      @open="r=>r.label==='CI keys'?s.ci.open(r.a,true):go(r.page,r.a,r.part)"/>
    <AuditFilters v-if="title==='Audit trail'" :people="auditPeople" :sites="auditSites" :filter="auditFilter"/>
    <RecordTable
      v-if="title!=='Variables' && recs?.rows"
      :records="recs"
      :edit-index="editing ? recs.rows.findIndex((_, i) => editing.key === title + i) : -1"
      @action="
        (action, index) =>
          ['Edit', 'Scale'].includes(action.name) ? inlineAt(title + index, action.fn) : action.fn()
      "
    >
      <form class="editArea" @submit.prevent="saveEdit" @keydown.esc.stop="editing = null" autocomplete="off">
        <p v-if="editing.text">{{ editing.text }}</p>
        <dl>
          <div v-for="[key, opts, min, max] in editing.fields">
            <dt>
              <label :for="'draft-' + sl(key)">{{ key }}</label>
            </dt>
            <dd>
              <USelect
                v-if="Array.isArray(opts)"
                :items="opts"
                :id="'draft-' + sl(key)"
                :aria-label="key"
                v-model="editing.values[key]"
                required
                class="ksSelect"
                :selected-icon="checkmark"
                :ui="{ content: 'ksChoices' }"
              >
                <template #trailing><Icon name="chevron-down" :size="15" /></template>
              </USelect>
              <UInput
                class="ksInput"
                v-else
                :id="'draft-' + sl(key)"
                :aria-label="key"
                v-model="editing.values[key]"
                :type="opts || 'text'"
                :min="min"
                :max="max"
                required
              />
            </dd>
          </div>
          <div v-if="editing.values.Schedule === 'Custom'">
            <dt>Cron expression</dt>
            <dd><UInput class="ksInput" v-model="editing.values.Expression" required /></dd>
          </div>
        </dl>
        <ReviewPassword v-if="!s.live && editing.reviewPassword?.(editing.values)" />
        <p class="red" role="alert" v-if="editing.error">{{ editing.error }}</p>
        <div class="end">
          <UButton type="button" color="neutral" variant="outline" @click="editing = null">Cancel</UButton>
          <UButton type="submit">{{ editing.label }}</UButton>
        </div>
      </form>
    </RecordTable>
    <SiteDiskUsage v-if="title==='Disk usage'" :model="s.storage?.disks||tools('Disk usage')" :code="s.access?.enabled"/>
    <div v-if="s.live && !s.storage && !tools('Destinations') && t==='Recovery points' && !curr?.privateRecovery" class="pad">
      <label class="taskField">Destination<select disabled class="taskInput"><option>Only on this server</option></select></label>
      <small>Not connected yet</small>
    </div>
    <CataloguePanel v-if="s.live && !curr?.privateRecovery && (t==='Recovery points' || t==='Disk usage')"
      :site="curr" :disk="t==='Disk usage'" :places="s.backupPlaces?.(curr)"
      @retention="go('Storage & backups', null, 'Server recovery points')" />
    <ListPager v-if="s.live && title === 'Migrations' && curr.migrationTotal" kind="Migration"
      :total="curr.migrationTotal" :number="curr.migrationPage" :size="curr.migrationSize"
      @go="pageMigrations(curr,$event,curr.migrationSize)" @resize="pageMigrations(curr,1,$event)" />
    </template>
  </DashboardPanel>
  <CloudflareReview v-if="s.area==='server'&&s.page==='Security'&&s.tab==='Firewall'" :model="s.cloudflare" :sample="!s.live" @apply="s.cloudflare.apply($event)"/>
</template>
