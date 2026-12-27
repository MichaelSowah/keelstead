<script>
import { useDashboard } from './context.js'
import SectionTabs from './SectionTabs.vue'
export default { components: { SectionTabs }, setup: useDashboard }
</script>
<template>
  <div class="siteBack">
    <UButton variant="link" color="neutral" class="link backLink" @click="go()">
      <Icon name="arrow-left" :size="15" />
      Sites
    </UButton>
    <UButton variant="link" color="neutral" class="crumb switchSite" @click="utility('switch')">
      Switch site
      <Icon name="chevrons-up-down" :size="14" />
    </UButton>
  </div>
  <div class="between siteTitle wrap">
    <div class="row">
      <Mark :site="curr" />
      <div>
        <div class="row wrap">
          <h1>{{ curr.name }}</h1>
          <span class="badge" :class="{ warn: health(curr), neutral: curr.stopped || curr.registered }">
            <i class="dot"></i>
            {{ statusText(curr) }}
          </span>
        </div>
        <p>{{ curr.kind }} {{ (curr.php || curr.type === 0) ? curr.version : '' }} · {{ curr.registered ? 'Not deployed yet' : (curr.privatePreview ? 'Preview r' : 'Live revision r') + curr.rev }}</p>
      </div>
    </div>
    <slot v-if="!unread" name="actions">
      <div class="row">
        <UButton variant="link" color="neutral" class="btn" v-if="s.live && s.page === 'Overview' && curr.rev > 0" @click="rollback(curr)">Roll back</UButton>
        <UButton variant="link" color="neutral" class="btn" v-if="s.page === 'Overview'" v-bind="off('deploy')" @click="deploy(curr)">
          <Icon name="rocket" />
          Deploy
        </UButton>
        <UButton
          variant="link"
          color="neutral"
          class="primary"
          @click="backup(curr)"
          :disabled="s.page === 'Backups' && ((curr.capture && !curr.capture.done) || s.error?.site === curr.id)"
        >
          <Icon name="cloud-upload" />
          {{ curr.capture && !curr.capture.done ? 'Backup in progress' : 'Back up' }}
        </UButton>
      </div>
    </slot>
  </div>
  <SectionTabs label="Site" :items="tabs" :current="s.page" @change="go($event, curr)" />
  <div v-if="s.page !== 'Overview' && s.page !== 'Routing'" class="sectionLead">
    <h2>{{ s.page }}</h2>
    <p v-if="description">{{ description }}</p>
  </div>
</template>
