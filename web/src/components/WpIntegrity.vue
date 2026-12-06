<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'
import { useJob } from '../composables/useJob.js'
import { formatDateTime } from '../format.js'
import Icon from './Icon.vue'
import Modal from './Modal.vue'
import JobLog from './JobLog.vue'

// WpIntegrity checks a WordPress site's files against the checksums
// wordpress.org publishes for its core and its plugins, shows what differs,
// and reinstalls the core (same version) after a backup.
const props = defineProps({
  site: { type: Object, required: true }, // { id, domain }
})
const emit = defineEmits(['close'])

const { t, locale } = useI18n()
const result = ref(undefined) // undefined: loading; null: never checked
const error = ref('')
const reinstall = ref(false)
const typed = ref('')
const removeAdded = ref(true)
const { job, running, watch: watchJob, clear: clearJob } = useJob(load)

async function load() {
  try {
    result.value = (await api('GET', `api/wordpress/${props.site.id}/integrity`)).result
  } catch (e) {
    error.value = errorMessage(e)
    if (result.value === undefined) result.value = null
  }
}
onMounted(load)

async function check() {
  error.value = ''
  clearJob()
  try {
    watchJob((await api('POST', `api/wordpress/${props.site.id}/integrity`)).job)
  } catch (e) {
    error.value = errorMessage(e)
  }
}

async function startReinstall() {
  error.value = ''
  clearJob()
  try {
    const res = await api('POST', `api/wordpress/${props.site.id}/reinstall-core`, { confirm: typed.value.trim(), remove_added: removeAdded.value })
    reinstall.value = false
    typed.value = ''
    watchJob(res.job)
  } catch (e) {
    error.value = errorMessage(e)
  }
}

const counts = (list) => {
  const n = { modified: 0, added: 0, missing: 0 }
  for (const i of list || []) n[i.problem] = (n[i.problem] || 0) + 1
  return n
}
const core = computed(() => counts(result.value?.core))
const coreAdded = computed(() => (result.value?.core || []).filter((i) => i.problem === 'added' && /^wp-(admin|includes)\//.test(i.path)).length)
const plugins = computed(() => {
  const by = {}
  for (const i of result.value?.plugins || []) (by[i.plugin] ||= []).push(i)
  return Object.entries(by).map(([name, files]) => ({ name, files }))
})
const checkedPlugins = computed(() => Math.max(0, (result.value?.plugin_total || 0) - (result.value?.skipped?.length || 0)))
const problemTag =(p) => ({ modified: 'tag-warn', added: 'tag-crit', missing: 'tag-info' })[p] || ''
const confirmed = computed(() => typed.value.trim().toLowerCase().replace(/\.$/, '') === props.site.domain)
</script>

<template>
  <Modal wide :title="t('wp.int_title', { domain: site.domain })" @close="emit('close')">
    <div class="stack">
      <p v-if="error" class="alert alert-crit pre-wrap" role="alert">{{ error }}</p>
      <p class="muted small int-intro">{{ t('wp.int_body') }}</p>
      <JobLog v-if="job" :job="job" embedded @close="clearJob" />

      <div class="row int-head">
        <span v-if="result" class="muted small">{{ t('wp.int_checked', { time: formatDateTime(result.checked_at, locale), version: result.version, locale: result.locale }) }}</span>
        <span v-else-if="result === null" class="muted small">{{ t('wp.int_never') }}</span>
        <span class="gap"></span>
        <button type="button" class="btn btn-primary" :disabled="running" @click="check"><Icon name="shieldCheck" />{{ result ? t('wp.int_check_again') : t('wp.int_check') }}</button>
      </div>

      <p v-if="result === undefined" class="muted"><span class="spinner" aria-hidden="true"></span></p>

      <template v-if="result">
        <section class="int-block">
          <h3 class="int-h">{{ t('wp.int_core') }}</h3>
          <p v-if="result.core_error" class="alert alert-warn pre-wrap">{{ t('wp.int_core_error', { detail: result.core_error }) }}</p>
          <p v-else-if="!result.core?.length" class="int-ok"><span class="status-pill ok">{{ t('wp.int_core_ok') }}</span></p>
          <template v-else>
            <p class="row int-sum">
              <span v-if="core.modified" class="tag tag-warn">{{ t('wp.int_n_modified', { n: core.modified }, core.modified) }}</span>
              <span v-if="core.added" class="tag tag-crit">{{ t('wp.int_n_added', { n: core.added }, core.added) }}</span>
              <span v-if="core.missing" class="tag tag-info">{{ t('wp.int_n_missing', { n: core.missing }, core.missing) }}</span>
            </p>
            <ul class="int-files">
              <li v-for="i in result.core" :key="i.path"><span class="tag" :class="problemTag(i.problem)">{{ t(`wp.int_${i.problem}`) }}</span> <span class="mono">{{ i.path }}</span></li>
            </ul>
          </template>
        </section>

        <section class="int-block">
          <h3 class="int-h">{{ t('wp.int_plugins') }}</h3>
          <p v-if="result.plugin_error" class="alert alert-warn pre-wrap">{{ t('wp.int_plugin_error', { detail: result.plugin_error }) }}</p>
          <p v-else-if="!plugins.length" class="int-ok">
            <span v-if="checkedPlugins" class="status-pill ok">{{ t('wp.int_plugins_ok', { n: checkedPlugins }, checkedPlugins) }}</span>
            <span v-else class="muted small">{{ t('wp.int_plugins_none') }}</span>
          </p>
          <div v-for="p in plugins" :key="p.name" class="int-plugin">
            <div class="mono int-pname">{{ p.name }}</div>
            <ul class="int-files">
              <li v-for="i in p.files" :key="i.path"><span class="tag" :class="problemTag(i.problem)">{{ t(`wp.int_${i.problem}`) }}</span> <span class="mono">{{ i.path }}</span></li>
            </ul>
          </div>
          <p v-if="result.skipped?.length" class="muted small">{{ t('wp.int_skipped', { names: (result.skipped || []).join(', ') }) }}</p>
          <p v-if="plugins.length" class="muted small">{{ t('wp.int_plugin_fix') }}</p>
        </section>
        <p v-if="result.truncated" class="muted small">{{ t('wp.int_truncated') }}</p>
      </template>

      <section class="int-block int-reinstall">
        <h3 class="int-h">{{ t('wp.int_reinstall') }}</h3>
        <p class="small">{{ t('wp.int_reinstall_body') }}</p>
        <button v-if="!reinstall" type="button" class="btn btn-danger" :disabled="running" @click="reinstall = true"><Icon name="refresh" />{{ t('wp.int_reinstall_open') }}</button>
        <form v-else class="stack" @submit.prevent="startReinstall">
          <label class="check"><input v-model="removeAdded" type="checkbox" /><span>{{ coreAdded ? t('wp.int_remove_added_n', { n: coreAdded }, coreAdded) : t('wp.int_remove_added') }}</span></label>
          <label class="field">
            <span>{{ t('websites.delete_confirm', { domain: site.domain }) }}</span>
            <input v-model="typed" class="input mono" autocomplete="off" autocapitalize="off" spellcheck="false" required maxlength="253" />
          </label>
          <div class="modal-actions">
            <button type="button" class="btn btn-ghost" @click="reinstall = false">{{ t('common.cancel') }}</button>
            <button class="btn btn-danger btn-solid" :disabled="running || !confirmed"><Icon name="refresh" />{{ t('wp.int_reinstall_start') }}</button>
          </div>
        </form>
      </section>
    </div>
  </Modal>
</template>

<style scoped>
.int-intro { margin: 0; }
.int-head { gap: 10px; }
.gap { flex: 1; }
.int-block { border-top: 1px solid var(--border); padding-top: 12px; }
.int-h { font-size: 14px; font-weight: 750; margin: 0 0 8px; }
.int-ok { margin: 0; }
.int-sum { gap: 6px; margin: 0 0 8px; }
.int-files { list-style: none; margin: 0; padding: 0; display: grid; gap: 4px; max-height: 220px; overflow: auto; font-size: 12.5px; }
.int-files li { display: flex; gap: 8px; align-items: baseline; word-break: break-all; }
.int-files .tag { flex: none; }
.int-plugin { margin-bottom: 10px; }
.int-pname { font-weight: 650; margin-bottom: 4px; }
.int-reinstall .btn { align-self: flex-start; }
.tag-info { background: var(--info-soft); color: var(--info); }
</style>
