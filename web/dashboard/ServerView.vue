<script>
import { useDashboard } from './context.js'
import SectionTabs from './SectionTabs.vue'
import NotConnected from './NotConnected.vue'
export default { components: { SectionTabs, NotConnected }, setup: useDashboard }
</script>
<template>
  <template v-if="s.area === 'server'">
    <div class="serverLead">
      <h1>{{ s.page === 'Overview' ? 'Server overview' : s.page }}</h1>
      <p v-if="description">{{ description }}</p>
    </div>
    <SectionTabs
      v-if="serverTabs.length > 1"
      :label="s.page"
      :items="serverTabs"
      :current="s.tab"
      @change="selectServerTab"
    />
    <NotConnected v-if="!ready" />
    <template v-else>
    <template v-if="s.page === 'Overview' && s.tab === 'Summary'">
      <div v-if="s.rights?.server !== false && s.panelAccess?.suggest" class="banner taskRow bottom domainSuggestion" role="status">
        <span>Recommended: set a panel domain to open this dashboard at your own address.</span>
        <UButton class="link" variant="link" @click="go('Security', null, 'Panel access')">Set panel domain</UButton>
        <UButton class="ic" variant="link" aria-label="Dismiss suggestion" @click="s.panelAccess.dismiss()"><Icon name="x" /></UButton>
      </div>
      <div class="card pad bottom serverFacts">
        <div class="row">
          <span class="servericon"><Icon name="server" /></span>
          <h2>{{ serverCard.name }}</h2>
          <span class="badge">{{ serverCard.status }}</span>
        </div>
        <div class="facts">
          <div v-for="[k, v] in serverCard.facts">
            <small>{{ k }}</small>
            <strong>{{ v }}</strong>
          </div>
        </div>
      </div>
      <div class="metrics">
        <UButton
          variant="link"
          color="neutral"
          v-for="([title, ico, value, unit, sub], i) in metrics"
          @click="showMetric(i)"
          class="card metric"
        >
          <div class="between">
            <span class="row">
              <Icon :name="ico" :size="16" />
              {{ title }}
            </span>
            <Icon name="arrow-up-right" :size="15" />
          </div>
          <div class="val">
            {{ metricVal(i) }}
            <span>{{ unit }}</span>
            <small v-if="i === 1 || i === 2">/ {{ sub }}</small>
            <small v-else>{{ sub }}</small>
          </div>
          <svg v-if="history && metricData(i)" viewBox="0 0 240 52" preserveAspectRatio="none">
            <defs>
              <linearGradient :id="'grad' + i" x1="0" x2="0" y1="0" y2="1">
                <stop stop-color="currentColor" stop-opacity=".23" />
                <stop offset="1" stop-color="currentColor" stop-opacity=".02" />
              </linearGradient>
            </defs>
            <path :d="metricArea(i)" :fill="'url(#grad' + i + ')'" />
            <path
              :d="metricData(i)"
              fill="none"
              stroke="currentColor"
              stroke-width="1.9"
              vector-effect="non-scaling-stroke"
            />
          </svg>
        </UButton>
      </div>
      <div class="between timing">
        <span class="row">
          <Icon name="history" :size="14" />
          {{ s.updated ? 'Updating…' : history ? 'Updated just now' : 'Read when the page opened' }}
        </span>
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

      <div v-if="s.flow?.mysql" class="card pad bottom databaseHealth">
        <div class="between"><h2>Database health</h2><UButton variant="link" class="link" @click="go('Services')">Services <Icon name="arrow-right" :size="14" /></UButton></div>
        <div class="between" v-for="item in s.services.filter(v=>v.desc==='Database')" :key="item.name">
          <span>{{item.name}} {{item.version}}</span>
          <span v-if="item.name==='MySQL' && s.flow.mysqlMissing" class="badge neutral">Not installed</span>
          <span v-else class="badge" :class="{warn:!item.on}">{{item.on?'Running':'Stopped'}}</span>
        </div>
        <p v-if="s.flow.mysqlMissing">Install MySQL on the server. <code>{{s.flow.mysql.command}}</code></p>
      </div>
      <div v-if="issues.length" class="card attentionList">
        <h2>
          Needs attention
          <span class="count">{{ issues.length }}</span>
        </h2>
        <UButton
          variant="link"
          color="neutral"
          v-for="issue in issues"
          class="guideLink"
          @click="go(issue.page, issue.tab?null:issue.a, issue.tab)"
        >
          <Icon :name="issue.icon" />
          <strong>{{ issue.a.name }}</strong>
          <span>{{ issue.message }}</span>
          <small>{{ issue.page }}</small>
          <Icon name="arrow-right" />
        </UButton>
      </div>
    </template>
    </template>
  </template>
</template>

<style scoped>
.databaseHealth .between + .between {margin-top:14px;padding-top:14px;border-top:1px solid var(--line)}
.databaseHealth p {margin-top:12px;overflow-wrap:anywhere}
.domainSuggestion { background: var(--light); color: var(--ink); }
.domainSuggestion .ic { margin-left: auto; }
</style>
