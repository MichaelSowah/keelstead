<script>
import {localTime} from './team.js'
import { useDashboard } from './context.js'
import WorkspaceNav from '../src/WorkspaceNav.vue'
import KeelsteadLogo from './KeelsteadLogo.vue'
export default { components: { WorkspaceNav, KeelsteadLogo }, setup: useDashboard,methods:{localTime} }
</script>
<template>
  <header v-if="!s.login" class="topbar" :inert="s.mobile">
    <div class="frame top">
      <UButton variant="link" color="neutral" class="brand" @click="s.accountOpen=false;go()" aria-label="Keelstead home">
        <KeelsteadLogo header />
      </UButton>
      <WorkspaceNav
        :section="s.area === 'server' ? 'server' : 'sites'"
        :compact="ui.narrow"
        :sites-only="s.rights?.server===false"
        @sites="s.accountOpen=false;go()"
        @server="s.accountOpen=false;showServer()"
      />
      <div class="headerTools">
        <UButton v-if="s.rights?.server===false && s.rights.audit" class="link" variant="link" @click="go('Activity',null,'Audit trail')">Activity</UButton>
        <UButton
          variant="link"
          color="neutral"
          class="commandButton"
          aria-label="Search Keelstead"
          @click="utility('palette')"
        >
          <Icon name="search" :size="16" />
          <span>Search…</span>
          <kbd>⌘ K</kbd>
        </UButton>
        <UButton
          variant="link"
          color="neutral"
          class="utility"
          @click="utility('guide')"
          aria-label="Quick guide"
          title="Quick guide"
        >
          <Icon name="circle-help" :size="18" />
        </UButton>
        <UButton
          variant="link"
          color="neutral"
          class="utility"
          @click="utility('alerts')"
          :aria-label="'Needs attention, ' + issues.length + ' issues'"
          title="Needs attention"
        >
          <Icon name="bell" :size="18" />
          <i v-if="issues.length" />
        </UButton>
        <div class="account">
          <UPopover v-model:open="s.account" :content="{ align: 'end', sideOffset: 12 }" :ui="{ content: 'ksPop' }">
            <UButton
              variant="link"
              color="neutral"
              class="accountbtn"
              aria-label="Account"
              :aria-expanded="s.account"
            >
              <span class="avatar">{{ initials }}</span>
            </UButton>
            <template #content>
              <div class="card menu userMenu">
                <div class="profileIntro">
                  <strong>{{ s.accounts?.me?.Name || s.settings['Display name'] }}</strong>
                  <small>{{ s.role }} · Session expires at {{ s.expiresAt?localTime(s.expiresAt):s.expiry }}</small>
                </div>
                <UButton
                  variant="link"
                  color="neutral"
                  class="option"
                  @click="
                    () => {
                      s.account = false
                      accountEdit()
                    }
                  "
                >
                  <Icon name="user" />
                  Account settings
                </UButton>
                <UButton class="option" variant="link" :disabled="!s.access" :title="!s.access?'Not connected yet':undefined"
                  @click="s.account=false;s.access.open(s.access.enabled?'disable':'enable')">
                  <Icon name="shield-check"/>Turn {{s.access?.enabled?'off':'on'}} two-factor login
                </UButton>
                <UButton
                  variant="link"
                  color="neutral"
                  class="option"
                  v-if="s.rights?.server!==false"
                  @click="
                    () => {
                      s.account = false
                      go('Security')
                    }
                  "
                >
                  <Icon name="shield-check" />
                  Server security
                </UButton>
                <UButton variant="link" color="neutral" class="option menuGuide" @click="utility('guide')">
                  <Icon name="circle-help" />
                  Quick guide
                </UButton>
                <div class="appearance">
                  <small>Appearance</small>
                  <div>
                    <UButton
                      variant="link"
                      color="neutral"
                      v-for="[name, icon] in [
                        ['System', 'monitor'],
                        ['Light', 'sun'],
                        ['Dark', 'moon']
                      ]"
                      :aria-label="name + ' mode'"
                      :aria-pressed="prefs.theme === name"
                      @click="prefs.theme = name"
                    >
                      <Icon :name="icon" :size="15" />
                      {{ name }}
                    </UButton>
                  </div>
                </div>
                <UButton
                  variant="link"
                  color="neutral"
                  class="option"
                  @click="
                    () => {
                      s.account = false
                      accountEdit()
                    }
                  "
                >
                  <Icon name="clock" />
                  Time zone
                  <small>{{ s.accounts?.me?.Zone || s.settings['Time zone'] }}</small>
                </UButton>
                <UButton variant="link" color="neutral" class="option signout" @click="logout()">
                  <Icon name="log-out" />
                  Sign out
                </UButton>
              </div>
            </template>
          </UPopover>
        </div>
      </div>
    </div>
  </header>
</template>
