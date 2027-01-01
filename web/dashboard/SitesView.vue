<script>
import { useDashboard } from './context.js'
import SitesToolbar from '../src/SitesToolbar.vue'
import ListPager from '../src/ListPager.vue'
import { computed, ref, watch } from 'vue'

export default {
  components: { SitesToolbar, ListPager },
  setup() {
    const model = useDashboard()
    const { ui, prefs, shown } = model
    const number = ref(1)
    const size = ref(25)
    watch(() => [ui.query, ui.filter, ui.type, prefs.sort, size.value], () => { number.value = 1 })
    watch(() => shown.value.length, count => {
      number.value = Math.min(number.value, Math.max(1, Math.ceil(count / size.value)))
    })
    const visible = computed(() => shown.value.slice((number.value - 1) * size.value, number.value * size.value))
    return { ...model, number, size, visible }
  }
}
</script>
<template>
  <template v-if="s.area === 'sites'">
    <div class="between pageLead">
      <div class="row">
        <h1>Sites</h1>
        <span class="count">{{ active.length }}</span>
      </div>
      <UButton variant="link" color="neutral" class="primary" v-if="s.rights?.add!==false" v-bind="off('create')" @click="create">
        <Icon name="plus" :size="16" />
        Add site
      </UButton>
    </div>
    <UTabs
      class="filterTabs"
      aria-label="Filter by status"
      variant="link"
      :content="false"
      v-model="ui.filter"
      :items="counts.map(([label, count]) => ({ label, count, value: label }))"
    >
      <template #trailing="{ item }">
        <span :class="{ caution: item.count && ['Needs attention', 'No backup'].includes(item.label) }">
          {{ item.count }}
        </span>
      </template>
    </UTabs>
    <SitesToolbar
      extended
      v-model:search="ui.query"
      v-model:type="ui.type"
      v-model:sort="prefs.sort"
      :layout="prefs.grid ? 'Grid' : 'List'"
      @update:layout="prefs.grid = $event === 'Grid'"
      :type-items="siteTypes.map((value) => ({ label: value, value }))"
      :sort-items="
        ['Default', 'Domain', 'Oldest backup'].map((value) => ({
          label: value === 'Default' ? 'Sort by' : value,
          value
        }))
      "
    >
      <USelect
        class="refSelect statusMenu"
        variant="none"
        v-model="ui.filter"
        aria-label="Filter by status"
        :items="
          counts.map(([value, count]) => ({
            value,
            label: (value === 'Needs attention' ? 'Attention' : value) + ' (' + count + ')'
          }))
        "
        :ui="{ content: 'ksChoices' }"
      />
    </SitesToolbar>
    <div v-if="shown.length" class="siteCollection" :class="prefs.grid ? 'siteGrid' : 'card siteList'">
      <div v-if="!prefs.grid" class="sLine columnNames">
        <span>Domain</span>
        <span>Type</span>
        <span>Live revision</span>
        <span>Status</span>
        <span>Last backup</span>
        <span />
      </div>
      <div v-for="a in visible" :key="a.id" class="siteItem">
        <UButton
          variant="link"
          color="neutral"
          class="sLine siteEntry"
          @click="go('Overview', a)"
          :aria-label="a.name"
          :aria-describedby="'meta-' + a.id"
        >
          <span class="sDomain">
            <Mark :site="a" />
            <strong>{{ a.name }}</strong>
          </span>
          <span class="siteFacts">
            <span class="sType">
              <small v-if="prefs.grid">Runtime</small>
              {{ a.kind }}{{ (a.php || a.type === 0) ? ' ' + a.version : '' }}
              <span v-if="a.staging" class="badge neutral">Staging</span>
            </span>
            <span class="sRev">
              <small v-if="prefs.grid">{{ a.registered ? 'Revision' : 'Live revision' }}</small>
              <Icon name="git-commit-horizontal" :size="15" />
              r{{ a.rev }}
            </span>
          </span>
          <span class="stateLabel" :class="{ off: a.stopped || a.registered, problem: !a.stopped && health(a) }">
            <Icon v-if="health(a) && !a.stopped" name="triangle-alert" :size="14" />
            <i v-else />
            {{ prefs.grid ? markStatus(a) : statusText(a) }}
          </span>
          <span v-if="prefs.grid" class="siteFoot">
            <span class="sBackup" :class="{ missing: a.age === null }" :title="stamp(a.age)">
              <template v-if="a.age === null">
                <Icon name="cloud-off" :size="15" />
                No backup yet
              </template>
              <template v-else>
                <Icon name="history" :size="15" />
                Last backup {{ when(a.age) }}
              </template>
            </span>
            <span v-if="!a.stopped && health(a)" class="workerWarning">{{ statusText(a) }}</span>
          </span>
          <span v-if="!prefs.grid" class="sBackup" :class="{ missing: a.age === null }" :title="stamp(a.age)">
            <Icon v-if="a.age === null" name="cloud-off" :size="14" />
            <span>Last backup ·</span>
            {{ when(a.age) }}
          </span>
          <span class="sr-only" :id="'meta-' + a.id">
            {{ a.kind }}, revision {{ a.rev }}
            <template>, {{ statusText(a) }}, last backup {{ when(a.age) }}</template>
          </span>
        </UButton>
        <UDropdownMenu
          :items="siteActions(a)"
          :external-icon="false"
          :content="{ align: 'end', sideOffset: 5, collisionPadding: 10 }"
          :ui="{ content: 'ksMenu siteMenu' }"
        >
          <UButton variant="link" color="neutral" class="siteMore" :aria-label="'Quick actions for ' + a.name">
            <Icon name="ellipsis" :size="19" />
          </UButton>
        </UDropdownMenu>
      </div>
    </div>
    <div v-else class="card empty">
      <h2>{{ active.length ? 'No matching sites' : s.loading ? 'Loading sites…' : s.rights?.server===false?'No sites yet. Ask an administrator for access.':'No sites here.' }}</h2>
      <UButton variant="link" color="neutral" v-if="active.length" class="link gap" @click="resetSites">
        Clear filters
      </UButton>
    </div>
    <ListPager v-if="shown.length" class="sitePager" kind="Site" :number="number" :size="size"
      :total="shown.length" :partial="s.moreSites" @go="number = $event" @resize="size = $event" />
    <div v-if="s.moreSites" class="resultNote">
      Filters and counts cover loaded sites only.
      <UButton variant="link" class="link" :disabled="s.authBusy" @click="loadMoreSites">Load more sites</UButton>
    </div>
    <div v-if="ui.query || ui.filter !== 'All sites' || ui.type !== 'All types'" class="resultNote" role="status">
      {{ shown.length === active.length ? shown.length : shown.length + ' of ' + active.length }}
      {{ active.length === 1 ? 'site' : 'sites' }}
      <UButton variant="link" color="neutral" class="link" @click="resetSites">Clear filters</UButton>
    </div>
  </template>
</template>
