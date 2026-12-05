<script setup>
import { ref, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'
import { toast } from '../toast.js'
import { hasRateLimit } from '../webservers.js'

// SiteCloudflareIP is the switch for a website behind Cloudflare's proxy
// (internal/hosting/realip.go): the web server takes the visitor's address
// from CF-Connecting-IP, trusted only from Cloudflare's addresses. Not
// offered on OpenLiteSpeed, whose only way would trust headers visitors can
// set. Saved sites go up with "saved".
const props = defineProps({
  site: { type: Object, required: true },
  server: { type: String, default: 'nginx' },
  busy: { type: Boolean, default: false },
})
const emit = defineEmits(['saved'])
const { t } = useI18n()
const saving = ref(false)
const ols = computed(() => props.server === 'openlitespeed')
const on = computed(() => !!props.site.cf_real_ip && !ols.value)

async function toggle() {
  saving.value = true
  try {
    emit('saved', await api('PUT', `api/sites/${props.site.id}/cloudflare-ip`, { enabled: !on.value }))
  } catch (e) {
    toast(errorMessage(e), 'crit', 7000)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="opt cfip">
    <div class="opt-text">
      <div class="opt-title">{{ t('cfip.title') }}</div>
      <div v-if="ols" class="opt-hint">{{ t('cfip.ols') }}</div>
      <template v-else>
        <div class="opt-hint">{{ hasRateLimit(server) ? t('cfip.hint') : t('cfip.hint_norate') }}</div>
        <div v-if="server === 'apache' && site.geo_mode && !on" class="opt-hint">{{ t('cfip.apache_geo') }}</div>
      </template>
    </div>
    <button
      type="button"
      class="switch"
      role="switch"
      :aria-checked="on"
      :aria-label="t('cfip.title')"
      :disabled="ols || saving || busy"
      @click="toggle"
    ></button>
  </div>
</template>

<style scoped>
/* Lined up with the cards above and below it in the drawer. */
.cfip { margin-bottom: 16px; padding: 14px 22px; border-radius: var(--radius); }
@media (max-width: 900px) { .cfip { padding: 14px 16px; } }
.cfip .opt-hint + .opt-hint { margin-top: 4px; }
</style>
