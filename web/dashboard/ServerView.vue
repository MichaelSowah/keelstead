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
      <div class="card pad bottom serverFacts">
        <div class="row">
          <span class="servericon"><Icon name="server" /></span>
          <h2>{{ s.settings.Hostname }}</h2>
          <span class="badge">Online</span>
        </div>
        <div class="facts">
          <div
            v-for="[k, v] in [
              ['System', 'Ubuntu 24.04 LTS'],
              ['Address', '192.0.2.10'],
              ['Region', s.settings['Server region']],
              ['Hardware', '4 vCPUs · 8 GB RAM']
            ]"
          >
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
          <svg viewBox="0 0 240 52" preserveAspectRatio="none">
            <defs>
              <linearGradient :id="'grad' + i" x1="0" x2="0" y1="0" y2="1">
                <stop stop-color="currentColor" stop-opacity=".23" />
                <stop offset="1" stop-color="currentColor" stop-opacity=".02" />
              </linearGradient>
            </defs>
            <path :d="metricData(i) + ' L240 52 H0Z'" :fill="'url(#grad' + i + ')'" />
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
          {{ s.updated ? 'Updating…' : 'Updated just now' }}
        </span>
        <div class="ranges">
          <UButton
            variant="link"
            color="neutral"
            v-for="(r, i) in ranges"
            :class="{ picked: s.range === i }"
            @click="s.range = i"
          >
            {{ r }}
          </UButton>
        </div>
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
          @click="go(issue.page, issue.a)"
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
