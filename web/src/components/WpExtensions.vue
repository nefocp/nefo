<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, ApiError } from '../api.js'
import { errorMessage } from '../errors.js'
import { useJob } from '../composables/useJob.js'
import Icon from './Icon.vue'
import Modal from './Modal.vue'
import JobLog from './JobLog.vue'

// WpExtensions lists a WordPress site's plugins and themes and installs
// (from wordpress.org or a zip file), activates, deactivates and deletes
// them with wp-cli on the server. Installs and deletes are jobs with a log.
const props = defineProps({
  site: { type: Object, required: true }, // { id, domain }
})
const emit = defineEmits(['close', 'changed'])

const { t } = useI18n()
const kind = ref('plugin')
const list = ref(null) // { plugins, themes }
const error = ref('')
const notice = ref('')
const busyName = ref('')
const slug = ref('')
const activate = ref(true)
const upload = ref(null) // { percent }
const fileInput = ref(null)
const del = ref(null) // { kind, name }
const typed = ref('')
const backup = ref(true)
const removeData = ref(true) // a plugin's uninstall routine runs, as in WP Admin
const { job, running, watch: watchJob, clear: clearJob } = useJob(async (j) => {
  if (j.status === 'succeeded') {
    notice.value = t(j.kind === 'wp_extension_delete' ? 'wp.ext_deleted' : 'wp.ext_installed')
    slug.value = ''
  }
  await load()
  emit('changed')
})

async function load() {
  try {
    list.value = await api('GET', `api/wordpress/${props.site.id}/extensions`)
    error.value = ''
  } catch (e) {
    error.value = errorMessage(e)
    if (!list.value) list.value = { plugins: [], themes: [] }
  }
}
onMounted(load)

const items = computed(() => (kind.value === 'plugin' ? list.value?.plugins : list.value?.themes) || [])

function clear() {
  error.value = ''
  notice.value = ''
}

async function install() {
  clear()
  clearJob()
  try {
    const res = await api('POST', `api/wordpress/${props.site.id}/extensions`, { kind: kind.value, slug: slug.value.trim().toLowerCase(), activate: activate.value })
    watchJob(res.job)
  } catch (e) {
    error.value = errorMessage(e)
  }
}

function chooseZip() {
  clear()
  fileInput.value.value = ''
  fileInput.value.click()
}

function sendZip(file) {
  return new Promise((resolve, reject) => {
    const body = new FormData()
    body.append('file', file, file.name)
    const xhr = new XMLHttpRequest()
    xhr.open('POST', `api/wordpress/${props.site.id}/extensions/upload?kind=${kind.value}&activate=${activate.value ? 1 : 0}`)
    xhr.setRequestHeader('X-Requested-With', 'panel')
    xhr.upload.onprogress = (ev) => {
      if (ev.lengthComputable) upload.value = { percent: Math.round((ev.loaded / ev.total) * 100) }
    }
    xhr.onload = () => {
      let data = null
      try {
        data = JSON.parse(xhr.responseText)
      } catch {
        // not JSON
      }
      if (xhr.status >= 200 && xhr.status < 300) resolve(data)
      else reject(new ApiError(xhr.status, data?.error || 'unknown', data))
    }
    xhr.onerror = () => reject(new ApiError(0, 'network', null))
    xhr.send(body)
  })
}

async function onZip(ev) {
  const file = ev.target.files?.[0]
  if (!file) return
  clearJob()
  upload.value = { percent: 0 }
  try {
    const res = await sendZip(file)
    watchJob(res.job)
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    upload.value = null
  }
}

async function setActive(e, on) {
  clear()
  busyName.value = e.name
  try {
    await api('PUT', `api/wordpress/${props.site.id}/extensions/${kind.value}/${encodeURIComponent(e.name)}`, { active: on })
    notice.value = t(on ? 'wp.ext_activated' : 'wp.ext_deactivated', { name: e.title || e.name })
    await load()
    emit('changed')
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    busyName.value = ''
  }
}

function askDelete(e) {
  clear()
  del.value = { kind: kind.value, name: e.name, title: e.title || e.name }
  typed.value = ''
  backup.value = true
  removeData.value = true
}

async function confirmDelete() {
  const d = del.value
  clearJob()
  try {
    const res = await api('DELETE', `api/wordpress/${props.site.id}/extensions/${d.kind}/${encodeURIComponent(d.name)}`, { confirm: typed.value.trim(), backup: backup.value, remove_data: d.kind === 'plugin' && removeData.value })
    del.value = null
    watchJob(res.job)
  } catch (e) {
    del.value = null
    error.value = errorMessage(e)
  }
}

const statusPill = (e) => ({ active: 'ok', 'active-network': 'ok', parent: 'info' })[e.status] || ''
const statusLabel = (e) => t(`wp.ext_status_${e.status === 'active-network' ? 'active' : e.status}`)
const deletable = (e) => !(kind.value === 'theme' && (e.status === 'active' || e.status === 'parent'))
</script>

<template>
  <Modal wide :title="t('wp.ext_title', { domain: site.domain })" @close="emit('close')">
    <div class="stack">
      <p v-if="error" class="alert alert-crit pre-wrap" role="alert">{{ error }}</p>
      <p v-if="notice" class="alert alert-ok" role="status">{{ notice }}</p>
      <JobLog v-if="job" :job="job" embedded @close="clearJob" />

      <div class="ext-tools">
        <div class="tabs" role="tablist" :aria-label="t('wp.ext_kind')">
          <button type="button" role="tab" :aria-selected="kind === 'plugin'" @click="kind = 'plugin'; clear()">
            {{ t('wp.ext_plugins') }} <span v-if="list" class="muted">{{ list.plugins.length }}</span>
          </button>
          <button type="button" role="tab" :aria-selected="kind === 'theme'" @click="kind = 'theme'; clear()">
            {{ t('wp.ext_themes') }} <span v-if="list" class="muted">{{ list.themes.length }}</span>
          </button>
        </div>
      </div>

      <form class="ext-install" @submit.prevent="install">
        <label class="field ext-slug">
          <span>{{ kind === 'plugin' ? t('wp.ext_slug_plugin') : t('wp.ext_slug_theme') }}</span>
          <input v-model="slug" class="input mono" :placeholder="kind === 'plugin' ? 'classic-editor' : 'astra'" autocomplete="off" autocapitalize="off" spellcheck="false" required maxlength="100" pattern="[a-z0-9][a-z0-9\-]*" />
        </label>
        <label class="check ext-activate"><input v-model="activate" type="checkbox" /><span>{{ t('wp.ext_activate_after') }}</span></label>
        <div class="row ext-buttons">
          <button class="btn btn-primary" :disabled="running || !slug.trim()"><Icon name="download" />{{ t('wp.ext_install') }}</button>
          <button type="button" class="btn" :disabled="running || !!upload" @click="chooseZip"><Icon name="upload" />{{ upload ? t('wp.ext_uploading', { percent: upload.percent }) : t('wp.ext_upload') }}</button>
          <input ref="fileInput" type="file" accept=".zip,application/zip" hidden @change="onZip" />
        </div>
      </form>
      <p class="muted small ext-hint">{{ kind === 'plugin' ? t('wp.ext_hint_plugin') : t('wp.ext_hint_theme') }}</p>

      <p v-if="list === null" class="muted"><span class="spinner" aria-hidden="true"></span> {{ t('wp.ext_loading') }}</p>
      <p v-else-if="!items.length" class="muted">{{ kind === 'plugin' ? t('wp.ext_none_plugin') : t('wp.ext_none_theme') }}</p>
      <div v-else class="table-wrap ext-table">
        <table class="table">
          <thead>
            <tr>
              <th>{{ t('wp.ext_col_name') }}</th>
              <th class="ext-wide">{{ t('pg.wp_version') }}</th>
              <th class="ext-wide">{{ t('wp.ext_col_status') }}</th>
              <th class="actions"><span class="sr-only">{{ t('databases.actions') }}</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="e in items" :key="e.name">
              <td>
                <div class="ext-name">{{ e.title || e.name }}</div>
                <div class="mono small muted">{{ e.name }}</div>
                <!-- On a phone, version and status go under the name (their columns are hidden). -->
                <div class="ext-narrow">
                  <span class="mono small">{{ e.version || '—' }}</span>
                  <span class="status-pill" :class="statusPill(e)">{{ statusLabel(e) }}</span>
                  <span v-if="e.update_version" class="tag tag-warn">{{ t('wp.ext_update', { version: e.update_version }) }}</span>
                </div>
              </td>
              <td class="nowrap ext-wide">
                <span class="mono small">{{ e.version || '—' }}</span>
                <span v-if="e.update_version" class="tag tag-warn ext-upd">{{ t('wp.ext_update', { version: e.update_version }) }}</span>
              </td>
              <td class="ext-wide"><span class="status-pill" :class="statusPill(e)">{{ statusLabel(e) }}</span></td>
              <td class="actions">
                <div class="row ext-actions">
                  <template v-if="kind === 'plugin'">
                    <button v-if="e.status === 'active' || e.status === 'active-network'" type="button" class="btn btn-sm" :disabled="!!busyName || running" @click="setActive(e, false)">
                      <span v-if="busyName === e.name" class="spinner" aria-hidden="true"></span>{{ t('wp.ext_deactivate') }}
                    </button>
                    <button v-else type="button" class="btn btn-sm" :disabled="!!busyName || running" @click="setActive(e, true)">
                      <span v-if="busyName === e.name" class="spinner" aria-hidden="true"></span>{{ t('wp.ext_activate') }}
                    </button>
                  </template>
                  <button v-else-if="e.status === 'inactive'" type="button" class="btn btn-sm" :disabled="!!busyName || running" @click="setActive(e, true)">
                    <span v-if="busyName === e.name" class="spinner" aria-hidden="true"></span>{{ t('wp.ext_activate') }}
                  </button>
                  <button type="button" class="icon-btn icon-btn-sm danger" :disabled="!deletable(e) || running" :title="deletable(e) ? t('wp.ext_delete') : t('wp.ext_theme_in_use')" :aria-label="t('wp.ext_delete_named', { name: e.name })" @click="askDelete(e)">
                    <Icon name="trash" :size="15" />
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <Modal v-if="del" danger :title="t('wp.ext_delete_title', { name: del.title })" @close="del = null">
      <form class="stack" @submit.prevent="confirmDelete">
        <p>{{ del.kind === 'plugin' ? t('wp.ext_delete_body_plugin', { domain: site.domain }) : t('wp.ext_delete_body_theme', { domain: site.domain }) }}</p>
        <div v-if="del.kind === 'plugin'">
          <label class="check"><input v-model="removeData" type="checkbox" /><span>{{ t('wp.ext_remove_data') }}</span></label>
          <p class="muted small ext-check-hint">{{ t('wp.ext_remove_data_hint') }}</p>
        </div>
        <label class="check"><input v-model="backup" type="checkbox" /><span>{{ t('wp.ext_backup_first') }}</span></label>
        <label class="field">
          <span>{{ t('wp.ext_delete_confirm', { name: del.name }) }}</span>
          <input v-model="typed" class="input mono" autocomplete="off" autocapitalize="off" spellcheck="false" required maxlength="200" />
        </label>
        <div class="modal-actions">
          <button type="button" class="btn btn-ghost" @click="del = null">{{ t('common.cancel') }}</button>
          <button class="btn btn-danger btn-solid" :disabled="typed.trim() !== del.name"><Icon name="trash" />{{ t('wp.ext_delete') }}</button>
        </div>
      </form>
    </Modal>
  </Modal>
</template>

<style scoped>
.ext-tools { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.ext-install { display: flex; align-items: flex-end; gap: 12px; flex-wrap: wrap; }
.ext-slug { flex: 1 1 220px; margin: 0; }
.ext-activate { margin-bottom: 9px; }
.ext-buttons { gap: 8px; }
.ext-hint { margin: -4px 0 0; }
.ext-table { max-height: 52vh; overflow: auto; border: 1px solid var(--border); border-radius: 12px; }
.ext-table .table th:first-child, .ext-table .table td:first-child { padding-left: 14px; }
.ext-table .table th:last-child, .ext-table .table td:last-child { padding-right: 14px; }
.ext-name { font-weight: 650; }
.ext-upd { margin-left: 6px; }
.ext-actions { gap: 6px; justify-content: flex-end; flex-wrap: nowrap; }
.status-pill.info { background: var(--info-soft, var(--surface-2)); color: var(--info, var(--muted)); }
.ext-narrow { display: none; }
.ext-check-hint { margin: 2px 0 0 25px; }
@media (max-width: 640px) {
  .ext-wide { display: none; }
  .ext-narrow { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; margin-top: 6px; }
}
</style>
