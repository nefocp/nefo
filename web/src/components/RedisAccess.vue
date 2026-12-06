<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from './Icon.vue'
import Modal from './Modal.vue'
import JobLog from './JobLog.vue'
import CopyField from './CopyField.vue'
import RowActions from './RowActions.vue'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'
import { list } from '../data.js'
import { useJob } from '../composables/useJob.js'

// RedisAccess is who may use Redis (top of the Redis tab): securing a Redis
// without a password, the shared password, and each website's own access
// (a Redis user limited to its key prefix and database), with the lines to
// paste in wp-config.php. See internal/software/redissecure.go.
const emit = defineEmits(['changed'])
const { t } = useI18n()

const st = ref(null)
const sites = ref([])
const error = ref('')
const notice = ref('')

const { job, running: jobRunning, watch: watchJob, resume, clear: clearJob } = useJob(async (j) => {
  await load()
  if (j.status === 'succeeded') {
    notice.value = t('redis.secure_done')
    emit('changed')
  }
})

async function load() {
  try {
    const [s, w] = await Promise.all([api('GET', 'api/redis/access'), api('GET', 'api/sites').catch(() => ({ sites: [] }))])
    st.value = s
    sites.value = list(w.sites)
    error.value = ''
  } catch (e) {
    error.value = errorMessage(e)
  }
}

const accesses = computed(() => list(st.value?.accesses))
const freeSites = computed(() => sites.value.filter((s) => !accesses.value.some((a) => a.site_id === s.id)))

// ---- securing ----
const securing = ref(false)
const secureError = ref('')

async function secure() {
  secureError.value = ''
  try {
    watchJob(await api('POST', 'api/redis/secure', {}))
    securing.value = false
  } catch (e) {
    secureError.value = errorMessage(e)
  }
}

// ---- shared password ----
const shared = ref(null)
async function showShared() {
  try {
    shared.value = (await api('GET', 'api/redis/password')).password
  } catch (e) {
    error.value = errorMessage(e)
  }
}

// ---- websites' accesses ----
const adding = ref(false)
const addSite = ref(0)
const addBusy = ref(false)
const addError = ref('')
const shown = ref(null) // the access whose settings are shown, with its password

function openAdd() {
  addError.value = ''
  addSite.value = freeSites.value[0]?.id || 0
  adding.value = true
}

async function create() {
  addBusy.value = true
  addError.value = ''
  try {
    shown.value = await api('POST', 'api/redis/access', { site_id: addSite.value })
    adding.value = false
    notice.value = t('redis.access_created', { domain: shown.value.domain })
    await load()
    emit('changed')
  } catch (e) {
    addError.value = errorMessage(e)
  } finally {
    addBusy.value = false
  }
}

async function showSettings(a) {
  error.value = ''
  try {
    shown.value = await api('GET', `api/redis/access/${a.id}`)
  } catch (e) {
    error.value = errorMessage(e)
  }
}

async function remove(a) {
  if (!window.confirm(t('redis.access_remove_confirm', { domain: a.domain || a.username, db: a.db }))) return
  error.value = ''
  notice.value = ''
  try {
    await api('DELETE', `api/redis/access/${a.id}`)
    if (shown.value?.id === a.id) shown.value = null
    notice.value = t('redis.access_removed', { domain: a.domain || a.username })
    await load()
    emit('changed')
  } catch (e) {
    error.value = errorMessage(e)
  }
}

const actions = (a) => [
  { label: t('redis.access_settings'), icon: 'key', inline: true, onClick: () => showSettings(a) },
  { label: t('redis.access_remove'), icon: 'trash', danger: true, onClick: () => remove(a) },
]

// The lines of wp-config.php for the Redis Object Cache plugin.
const php = (s) => "'" + String(s).replace(/\\/g, '\\\\').replace(/'/g, "\\'") + "'"
const wpConfig = computed(() => {
  const a = shown.value
  if (!a) return ''
  return [
    "define( 'WP_REDIS_HOST', '127.0.0.1' );",
    "define( 'WP_REDIS_PORT', 6379 );",
    `define( 'WP_REDIS_PASSWORD', [ ${php(a.username)}, ${php(a.password)} ] );`,
    `define( 'WP_REDIS_DATABASE', ${a.db} );`,
    `define( 'WP_REDIS_PREFIX', ${php(a.prefix)} );`,
    "define( 'WP_REDIS_SELECTIVE_FLUSH', true );",
    // Without it the plugin shows a Redis error instead of the pages when
    // Redis can't be reached (stopped, or the access removed).
    "define( 'WP_REDIS_GRACEFUL', true );",
  ].join('\n')
})

const copied = ref(false)
async function copyConfig() {
  try {
    await navigator.clipboard.writeText(wpConfig.value)
    copied.value = true
    setTimeout(() => (copied.value = false), 1500)
  } catch {
    // the lines are on screen to copy by hand
  }
}

onMounted(async () => {
  await load()
  resume(['redis_secure'])
})
defineExpose({ load })
</script>

<template>
  <div v-if="st?.installed" class="redis-access">
    <p v-if="error" class="alert alert-crit pre-wrap" role="alert">{{ error }}</p>
    <p v-if="notice" class="alert alert-ok" role="status">{{ notice }}</p>
    <JobLog v-if="job" :job="job" @close="clearJob" />

    <!-- The panel can't manage Redis's users. -->
    <section v-if="!st.managed && st.blocked" class="card">
      <div class="card-head">
        <h2><Icon name="lock" :size="17" class="accent-ico" />{{ t('redis.access_title') }}</h2>
      </div>
      <p v-if="!st.password" class="alert alert-warn">{{ t('redis.open_text') }}</p>
      <p class="muted" style="margin: 0">{{ t('redis.blocked_' + (st.blocked === 'redis_too_old' ? 'old' : 'custom'), { detail: st.blocked_detail }) }}</p>
    </section>

    <!-- No password, or one password for every website. -->
    <section v-else-if="!st.managed" class="card" :class="{ 'access-open': !st.password }">
      <div class="card-head">
        <h2>
          <Icon :name="st.password ? 'lock' : 'alert'" :size="17" :class="st.password ? 'accent-ico' : 'ico-warn'" />
          {{ st.password ? t('redis.has_password_title') : t('redis.open_title') }}
        </h2>
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': !st.password }" :disabled="jobRunning" @click="secureError = ''; securing = true">
          <Icon name="shield" :size="15" />{{ st.password ? t('redis.manage_button') : t('redis.secure_button') }}
        </button>
      </div>
      <p style="margin: 0">{{ st.password ? t('redis.has_password_text') : t('redis.open_text') }}</p>
    </section>

    <!-- The panel manages Redis's users. -->
    <section v-else class="card">
      <div class="card-head">
        <h2><Icon name="lock" :size="17" class="accent-ico" />{{ t('redis.access_title') }}</h2>
        <span class="muted small">{{ t('redis.access_count', { n: accesses.length, max: st.max }) }}</span>
      </div>
      <ul class="access-facts">
        <li><Icon name="shield" :size="14" />{{ st.own_db ? t('redis.managed_text') : t('redis.managed_text_anydb') }}</li>
        <li v-if="st.socket"><Icon name="link" :size="14" /><span>{{ t('redis.socket', { path: st.socket }) }}</span></li>
      </ul>
      <div class="shared">
        <span class="shared-label">{{ t('redis.shared_label') }}</span>
        <template v-if="shared === null">
          <button v-if="st.shared_known" type="button" class="btn btn-sm" @click="showShared"><Icon name="eye" :size="15" />{{ t('redis.shared_show') }}</button>
          <span v-else class="muted small">{{ t('redis.shared_unknown') }}</span>
        </template>
        <CopyField v-else-if="shared" :label="''" :value="shared" />
        <span v-else class="muted small">{{ t('redis.shared_unknown') }}</span>
        <p class="muted small" style="margin: 0">{{ t('redis.shared_hint') }}</p>
      </div>

      <div v-if="accesses.length" class="table-wrap access-table">
        <table class="table acc-table">
          <thead>
            <tr>
              <th>{{ t('redis.col_site') }}</th>
              <th>{{ t('redis.col_user') }}</th>
              <th>{{ t('redis.col_db') }}</th>
              <th>{{ t('redis.col_prefix') }}</th>
              <th class="actions"><span class="sr-only">{{ t('databases.actions') }}</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="a in accesses" :key="a.id" :class="{ 'row-selected': shown?.id === a.id }">
              <td class="acc-site">
                <RouterLink v-if="a.domain" :to="{ name: 'websites', query: { site: String(a.site_id) } }">{{ a.domain }}</RouterLink>
                <span v-else class="muted">—</span>
              </td>
              <td class="mono acc-cell" :data-label="t('redis.col_user')">{{ a.username }}</td>
              <td class="mono acc-cell" :data-label="t('redis.col_db')">{{ a.db }}</td>
              <td class="mono acc-cell" :data-label="t('redis.col_prefix')">{{ a.prefix }}</td>
              <td class="actions acc-act"><RowActions :actions="actions(a)" /></td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-else class="muted">{{ t('redis.no_access') }}</p>
      <div>
        <button type="button" class="btn btn-sm btn-primary" :disabled="accesses.length >= st.max" @click="openAdd"><Icon name="plus" :size="15" />{{ t('redis.access_add') }}</button>
      </div>
    </section>

    <!-- One website's settings. -->
    <section v-if="shown" class="card creds-card">
      <div class="card-head">
        <h2><Icon name="key" :size="17" class="accent-ico" />{{ t('redis.access_settings_title', { domain: shown.domain || shown.username }) }}</h2>
        <button class="icon-btn" :aria-label="t('common.close')" @click="shown = null"><Icon name="x" /></button>
      </div>
      <div class="creds">
        <CopyField :label="t('redis.access_server')" value="127.0.0.1:6379" />
        <CopyField :label="t('redis.access_user')" :value="shown.username" />
        <CopyField :label="t('redis.access_password')" :value="shown.password" />
        <CopyField :label="t('redis.access_db')" :value="String(shown.db)" />
        <CopyField :label="t('redis.access_prefix')" :value="shown.prefix" />
      </div>
      <p class="small" style="margin: 14px 0 6px">{{ t('redis.access_wp') }}</p>
      <pre class="log wp-lines">{{ wpConfig }}</pre>
      <p><button type="button" class="btn btn-sm" @click="copyConfig">{{ copied ? t('common.copied') : t('common.copy') }}</button></p>
      <p class="muted small" style="margin: 0">{{ t('redis.access_other') }}</p>
    </section>

    <Modal v-if="securing" :title="st.password ? t('redis.manage_title') : t('redis.secure_title')" @close="securing = false">
      <p v-if="secureError" class="alert alert-crit pre-wrap" role="alert">{{ secureError }}</p>
      <p>{{ t('redis.secure_what') }}</p>
      <ul class="secure-list">
        <li>{{ t('redis.secure_1') }}</li>
        <li>{{ t('redis.secure_2') }}</li>
        <li>{{ t('redis.secure_3') }}</li>
      </ul>
      <p :class="st.password ? '' : 'alert alert-warn'">{{ st.password ? t('redis.secure_change_kept') : t('redis.secure_change_none') }}</p>
      <div class="modal-actions">
        <button type="button" class="btn btn-ghost" @click="securing = false">{{ t('common.cancel') }}</button>
        <button type="button" class="btn btn-primary" :disabled="jobRunning" @click="secure">{{ t('redis.secure_confirm') }}</button>
      </div>
    </Modal>

    <Modal v-if="adding" :title="t('redis.access_add_title')" @close="adding = false">
      <p v-if="addError" class="alert alert-crit pre-wrap" role="alert">{{ addError }}</p>
      <p>{{ t('redis.access_add_text') }}</p>
      <form v-if="freeSites.length" class="stack" @submit.prevent="create">
        <label class="field">
          <span>{{ t('redis.access_site') }}</span>
          <select v-model="addSite" class="input">
            <option v-for="s in freeSites" :key="s.id" :value="s.id">{{ s.domain }}</option>
          </select>
        </label>
        <div class="modal-actions">
          <button type="button" class="btn btn-ghost" @click="adding = false">{{ t('common.cancel') }}</button>
          <button class="btn btn-primary" :disabled="addBusy || !addSite">{{ t('redis.access_create') }}</button>
        </div>
      </form>
      <p v-else class="muted">{{ t('redis.access_none_left') }}</p>
    </Modal>
  </div>
</template>

<style scoped>
.redis-access { display: flex; flex-direction: column; gap: 16px; margin-bottom: 16px; }
.redis-access .card-head h2 { display: flex; align-items: center; gap: 9px; }
/* The close button stays next to a long title on a phone. */
.creds-card .card-head { flex-wrap: nowrap; align-items: flex-start; }
.creds-card .card-head h2 { min-width: 0; overflow-wrap: anywhere; }
.access-open { border-color: var(--warn-g); }
.ico-warn { color: var(--warn); }
.access-facts { list-style: none; margin: 0 0 12px; padding: 0; display: flex; flex-direction: column; gap: 6px; }
.access-facts li { display: flex; align-items: center; gap: 8px; overflow-wrap: anywhere; }
.shared { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; margin-bottom: 14px; }
.shared-label { font-weight: 600; }
.shared p { flex-basis: 100%; }
.access-table { margin: 0 -18px 12px; }
@media (max-width: 900px) { .access-table { margin-left: -16px; margin-right: -16px; } }
/* Phones: one card per access, its menu next to the website, so nothing
   needs scrolling sideways. */
@media (max-width: 640px) {
  .acc-table thead { display: none; }
  .acc-table tbody tr { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 4px 12px; padding: 12px 16px; border-bottom: 1px solid var(--border); }
  .acc-table.table tbody td { padding: 0; border: 0; overflow-wrap: anywhere; }
  .acc-table .acc-site, .acc-table .acc-cell { grid-column: 1; }
  .acc-table .acc-act { grid-column: 2; grid-row: 1 / span 4; align-self: start; }
  .acc-table .acc-cell::before { content: attr(data-label) ': '; color: var(--muted); font-family: var(--font); }
  .acc-table tbody tr.row-selected { background: var(--accent-soft); }
}
.wp-lines { white-space: pre; overflow-x: auto; margin: 0 0 8px; }
.secure-list { margin: 0 0 12px; padding-left: 20px; display: flex; flex-direction: column; gap: 4px; }
</style>
