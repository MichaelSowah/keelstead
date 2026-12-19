<script>
import { useDashboard } from './context.js'
export default { setup: useDashboard }
</script>
<template>
  <div v-if="s.mobile && !s.login" class="drawerShade" @click="closeServer" />
  <aside
    v-if="!s.login && s.area === 'server'"
    class="ksRail"
    id="server-nav"
    :class="{ expanded: s.mobile }"
    aria-label="Server navigation"
  >
    <div class="railHeading">
      <UTooltip v-bind="railTip" :disabled="!compactRail" :text="s.settings.Hostname">
        <UButton
          variant="link"
          color="neutral"
          class="crumb"
          :aria-label="s.settings.Hostname"
          @click="utility('hosts')"
        >
          <Icon name="server" :size="17" />
          <span>{{ s.settings.Hostname }}</span>
          <Icon v-if="!compactRail" name="chevrons-up-down" :size="14" />
        </UButton>
      </UTooltip>
      <UButton
        variant="link"
        color="neutral"
        class="ic railClose"
        aria-label="Close navigation"
        @click="closeServer"
      >
        <Icon name="x" />
      </UButton>
    </div>
    <nav class="serverMenu">
      <template v-for="[group, entries] in groupedServer" :key="group">
        <h4>
          <span>{{ group }}</span>
        </h4>
        <UTooltip v-for="[n, i] in entries" :key="n" v-bind="railTip" :disabled="!compactRail" :text="n">
          <UButton
            variant="link"
            color="neutral"
            class="railItem"
            @click="go(n)"
            :aria-label="n"
            :class="{ active: n === s.page }"
            :aria-current="s.page === n ? 'page' : undefined"
          >
            <Icon :name="i" />
            <span>{{ n }}</span>
          </UButton>
        </UTooltip>
      </template>
    </nav>
    <div class="railEnd">
      <UTooltip v-bind="railTip" :disabled="!compactRail" text="Quick guide">
        <UButton variant="link" color="neutral" class="railItem" aria-label="Quick guide" @click="utility('guide')">
          <Icon name="book-open" />
          <span>Quick guide</span>
        </UButton>
      </UTooltip>
      <UTooltip v-if="!ui.narrow" v-bind="railTip" :disabled="!compactRail" text="Expand sidebar">
        <UButton
          variant="link"
          color="neutral"
          class="railItem railToggle"
          :aria-label="compactRail ? 'Expand sidebar' : 'Collapse sidebar'"
          aria-controls="server-nav"
          :aria-expanded="!compactRail"
          @click="prefs.collapsed = !prefs.collapsed"
        >
          <Icon :name="compactRail ? 'panel-left-open' : 'panel-left-close'" />
          <span>Collapse sidebar</span>
        </UButton>
      </UTooltip>
    </div>
  </aside>
</template>
