<script>
import {overLimit} from './server.js'
import {fullCopy} from './wordpress.js'
import OperatorFields from './OperatorFields.vue'
import {submitted} from './access.js'
import { stagingOnly, databaseBlock } from './database.js'
import StagingPolicies from './StagingPolicies.vue'
import { useDashboard } from './context.js'
export default {
  components:{StagingPolicies,OperatorFields}, setup:useDashboard,
  data:()=>({ selection:null, fullCopy }),
  computed:{
    copyMode(){
      const site=this.curr
      if(!site?.prepared || this.selection?.id!==site.prepared.id)return 'empty'
      if(this.selection.mode==='full' && site.wp)return 'full'
      return this.selection.mode==='masked' && site.prepared.policy?'masked':'empty'
    }
  },
  methods:{
    stagingOnly,databaseBlock,overLimit,
    createFullCopy(event){
      const site=this.curr
      if(this.s?.rights?.manage===false || overLimit(site) || this.copyMode!=='full' || !site.ops?.wordpress?.fullCopy || site.ops.wordpress.busy)return
      const {password}=submitted(event)
      site.ops.wordpress.fullCopy({stageDomain:site.prepared.domain,baselineId:site.prepared.id,password})
    }
  }
}
</script>
<template>
  <div class="stack" v-if="s.page === 'Staging'">
    <div class="card pad" v-for="a in stages.filter((x) => x.id === curr.id)">
      <div class="between wrap">
        <h2>Release comparison</h2>
        <span
          class="badge"
          :class="{
            warn: a.rev !== a.stage.baseline || !a.stage.checks || a.stage.migration === 'Incompatible migration' || !!databaseBlock(a)
          }"
        >
          <i class="dot"></i>
          {{
            a.rev !== a.stage.baseline
              ? 'Production changed'
              : a.stage.testing
                ? 'Testing…'
                : !a.stage.checks
                  ? 'Checks required'
                  : a.stage.migration === 'Incompatible migration'
                    ? 'Migration blocked'
                    : databaseBlock(a) ? 'Database action required' : 'Ready to promote'
          }}
        </span>
      </div>
      <p v-if="s.live && a.stage.checks" role="status">Checked {{ a.stage.checkedAt }} · Valid for two minutes. Promotion checks both sites again.</p>
      <div class="compare">
        <div>
          <span class="row">
            <Icon name="globe" />
            Production · r{{ a.rev }}
          </span>
          <h2>{{ a.kind }} {{ a.version }}</h2>
          <p>{{ a.name }}</p>
        </div>
        <Icon name="arrow-right" />
        <div>
          <span class="row">
            <Icon name="lock" />
            Private staging · s{{ a.stage.revision }}
          </span>
          <h2>{{ a.kind }} {{ a.stage.version }}</h2>
          <p>{{ a.stage.name }}</p>
          <p v-if="a.stage.reviewUpdate">{{ a.stage.source }}</p>
        </div>
      </div>
      <div class="spec">
        <div v-if="a.stage.pending" class="siteDestination">
          <small>{{ directory.label }} after promotion</small>
          <strong>{{ destination(a, a.stage.pending, a.stage.baseline + 1) }}</strong>
        </div>
        <div v-if="a.stage.folder" class="siteDestination">
          <small>{{ directory.label }} after promotion</small>
          <strong>{{ a.stage.folder }}</strong>
        </div>
        <div
          v-for="[k, v] in [
            ['Cloned from', 'r' + a.stage.baseline],
            ['Database', a.stage.mask],
            ['Uploads', a.stage.uploads],
            ['Outbound traffic', a.stage.egress],
            ['Expiry', a.stage.expires],
            ['Schema', a.stage.migration]
          ]"
        >
          <small>{{ k }}</small>
          <strong>{{ v }}</strong>
        </div>
      </div>
      <template v-if="a.stage.databases?.length">
        <details class="copyDatabases">
          <summary>Staging databases ({{a.stage.databases.length}})</summary>
          <div v-for="name in a.stage.databases" :key="name" class="between">
            <strong>{{name}}</strong><small>{{stagingOnly(a).includes(name)?'Only in staging':'Staging copy'}}</small>
          </div>
          <p>The copies have separate owner and application passwords. Users added to production have no access here.</p>
        </details>
        <div v-if="stagingOnly(a).length" class="banner">
          Only in staging · {{stagingOnly(a).join(', ')}}. Promotion keeps production’s databases. Check that your release works without these.
        </div>
      </template>
      <div v-if="s.live" class="row wrap gap stageEvidence">
        <label>Migration evidence
          <USelect class="ksSelect" :items="[a.stage.migration]" :model-value="a.stage.migration" aria-label="Migration evidence" />
        </label>
        <label>Outbound traffic
          <USelect class="ksSelect" :items="[{label:a.stage.egress,value:'current'}, {label:'Test services only · Not connected yet',value:'test',disabled:true}]" model-value="current" aria-label="Outbound traffic" />
        </label>
        <small v-if="a.type === 4">Approve a separate test upstream under Edit release.</small>
      </div>
      <div class="banner" v-if="a.rev !== a.stage.baseline">
        A production hotfix landed after this copy was made. Refresh staging and rerun checks.
      </div>
      <div class="banner" v-else-if="a.stage.migration === 'Incompatible migration'">
        Use a backward-compatible migration before promoting.
      </div>
      <div class="between wrap gap">
        <div class="row wrap">
          <UButton v-if="openSite" variant="link" color="neutral" class="btn" :disabled="!a.stage.revision"
            :title="a.stage.revision ? undefined : 'Nothing is active in this copy yet. Choose Edit release first.'"
            @click="openSite({ id: a.stage.id, name: a.stage.name, staging: true })">
            <Icon name="arrow-up-right" /> Open preview
          </UButton>
          <UButton variant="link" color="neutral" class="btn" v-bind="off('changeStage')" @click="changeStage(a)">Edit release</UButton>
          <UButton variant="link" color="neutral" class="btn" :disabled="s.rights?.manage===false || overLimit(a) || !!databaseBlock(a)" @click="clone(a)">Refresh copy</UButton>
          <UButton variant="link" color="neutral" class="ic" title="Remove staging" aria-label="Remove staging" v-bind="off('dropStage')" @click="dropStage(a)">
            <Icon name="trash-2" />
          </UButton>
        </div>
        <div class="row wrap">
          <UButton variant="link" color="neutral" class="btn" @click="testStage(a)" :disabled="s.rights?.readOnly || a.stage.testing">
            {{ a.stage.testing ? 'Testing…' : 'Run checks' }}
          </UButton>
          <UButton
            variant="link"
            color="neutral"
            class="primary"
            @click="promote(a)"
            :disabled="
              s.rights?.manage===false || overLimit(a) || !!databaseBlock(a) || a.rev !== a.stage.baseline || !a.stage.checks || a.stage.migration === 'Incompatible migration'
            "
          >
            Review promotion
            <Icon name="arrow-right" />
          </UButton>
        </div>
      </div>
    </div>
    <StagingPolicies v-if="s.live && (curr?.stage || curr?.stagingOf)" :key="curr.id" :site="curr" />
    <div class="card empty" v-if="curr?.stagingOf">
      <h2>Staging copy</h2>
      <p>This is the private staging copy of {{ curr.stagingOf.name }}.</p>
      <div class="row wrap gap stageCopyActions">
        <UButton v-if="openSite && curr.rev && !curr.stopped" variant="link" color="neutral" class="primary gap" @click="openSite(curr)">
          <Icon name="arrow-up-right" />
          Open preview
        </UButton>
        <UButton variant="link" color="neutral" class="btn gap" @click="go('Staging', curr.stagingOf)">
          <Icon name="globe" />
          Open {{ curr.stagingOf.name }}
        </UButton>
        <UButton v-if="s.live && curr.staging" variant="link" color="neutral" class="btn gap"
          v-bind="off('dropStage')" @click="retire(curr)">
          <Icon name="trash-2" />
          Remove staging
        </UButton>
      </div>
    </div>
    <div class="card empty" v-else-if="curr ? !curr.stage : !stages.length">
      <h2>Test a release privately</h2>
      <p>Create a staging copy with isolated storage and credentials.</p>
      <template v-if="s.live && curr?.prepared">
        <h3>{{ curr.prepared.domain }} · r{{ curr.rev }}</h3>
        <p>Private .test route · Empty uploads · Manual retirement</p>
        <div class="row wrap gap stageAllocation">
          <label>Database
            <USelect class="ksSelect" aria-label="Staging database"
              :items="[{ label: 'Start empty', value: 'empty' }, { label: curr.prepared.policy ? 'Masked copy' : 'Masked copy · Requires an approved policy', value: 'masked', disabled: !curr.prepared.policy },
                ...(curr.wp?[{label:'Full copy',value:'full'}]:[])]"
              :model-value="copyMode"
              @update:model-value="selection={id:curr.prepared.id,mode:$event}" />
          </label>
          <form v-if="copyMode==='full'" :key="curr.prepared.id" @submit.prevent="createFullCopy">
            <p class="banner">{{fullCopy}}</p>
            <fieldset :disabled="s.rights?.manage===false || overLimit(curr) || !curr.ops?.wordpress?.fullCopy || curr.ops.wordpress.busy">
              <OperatorFields/>
              <UButton type="submit" class="primary">Create private copy</UButton>
            </fieldset>
            <p v-if="!curr.ops?.wordpress?.fullCopy">Not connected yet</p>
            <p v-else-if="curr.ops.wordpress.error" class="red" role="alert">{{curr.ops.wordpress.error}}</p>
          </form>
          <UButton v-else-if="copyMode==='masked'" class="primary" :disabled="s.rights?.manage===false || overLimit(curr)" @click="clone(curr, 'stage-seed')">Create masked copy</UButton>
          <UButton v-else class="primary" :disabled="s.rights?.manage===false || overLimit(curr)" @click="clone(curr, 'stage-create')">Create private copy</UButton>
        </div>
      </template>
      <UButton variant="link" color="neutral" :class="curr?.prepared ? 'btn gap' : 'primary gap'" :disabled="s.rights?.manage===false || overLimit(curr) || !!databaseBlock(curr)" @click="clone(curr)">
        <Icon name="git-branch" />
        Clone to staging
      </UButton>
    </div>
  </div>
</template>

<style scoped>
.copyDatabases {margin-block:18px;font-size:14px;overflow-wrap:anywhere}
.copyDatabases summary {cursor:pointer;font-weight:560}
.copyDatabases div {padding-block:10px;border-bottom:1px solid var(--line)}
.copyDatabases p,.copyDatabases small {color:var(--sub)}
.copyDatabases p {margin-top:10px}
</style>
