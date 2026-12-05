<script setup>
import { useI18n } from 'vue-i18n'
import Icon from './Icon.vue'
import { blocked, clearBlocked } from '../dbtools.js'

// What to do when the browser cannot reach the database tools' port (see
// dbtools.js): which port to open, or the link to click.
const { t } = useI18n()
const name = () => (blocked.tool === 'adminer' ? 'Adminer' : 'phpMyAdmin')
</script>

<template>
  <div v-if="blocked.reason" class="alert alert-warn alert-row dbtool-blocked" role="alert">
    <div class="alert-row-text">
      <strong>{{ blocked.reason === 'popup' ? t('databases.dbtool_popup_title', { tool: name() }) : t('databases.dbtool_blocked_title', { port: blocked.port }) }}</strong>
      <p v-if="blocked.reason === 'timeout'">{{ t('databases.dbtool_blocked_timeout', { port: blocked.port, panel: blocked.panel }) }}</p>
      <p v-else-if="blocked.reason === 'refused'">{{ t('databases.dbtool_blocked_refused', { port: blocked.port, panel: blocked.panel }) }}</p>
      <p v-else>{{ t('databases.dbtool_popup', { tool: name() }) }}</p>
      <a class="btn btn-sm" :href="blocked.url" target="_blank" rel="noopener noreferrer" @click="blocked.reason === 'popup' && clearBlocked()">
        <Icon name="external" :size="15" />{{ blocked.reason === 'popup' ? t('databases.dbtool_popup_open', { tool: name() }) : blocked.url }}
      </a>
    </div>
    <button type="button" class="icon-btn" :aria-label="t('common.close')" @click="clearBlocked"><Icon name="x" /></button>
  </div>
</template>

<style scoped>
.dbtool-blocked {
  align-items: flex-start;
}
.dbtool-blocked p {
  margin: 4px 0 8px;
}
.dbtool-blocked .btn {
  /* .btn does not wrap: a long address would run out of the notice on a phone */
  max-width: 100%;
  white-space: normal;
  text-align: left;
  overflow-wrap: anywhere;
}
</style>
