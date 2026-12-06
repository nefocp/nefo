<script setup>
import { ref, computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from './Icon.vue'
import JobLog from './JobLog.vue'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'
import { useJob } from '../composables/useJob.js'
import { COUNTRY_CODES, countryName } from '../countries.js'

// FwCountry is server-wide country blocking (internal/security/countryblock.go):
// an nftables table that refuses new connections from the chosen countries
// on all ports or on chosen ones. "Check" shows what it would load and
// whom it would cut before anything changes; the server refuses settings
// that would lock the administrator out.
const { t, locale } = useI18n()

const info = ref(null)
const cb = ref(null)
const allowText = ref('')
const query = ref('')
const plan = ref(null)
const checking = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')
const { job, running, watch: watchJob, resume, clear: clearJob } = useJob(async (j) => {
  if (j.status === 'succeeded') notice.value = t('fwcountry.saved')
  await load()
})

const name = (c) => (c ? countryName(c, locale.value) : t('fwcountry.no_country'))
const fmtDate = (v) => new Date(v).toLocaleDateString(locale.value, { year: 'numeric', month: 'short', day: 'numeric' })
const num = (n) => Number(n || 0).toLocaleString(locale.value)

async function load() {
  try {
    const res = await api('GET', 'api/security/country')
    info.value = res
    cb.value = { ...res.settings, countries: [...(res.settings.countries || [])] }
    allowText.value = (res.settings.allow || []).join('\n')
    plan.value = null
  } catch (e) {
    error.value = errorMessage(e)
  }
}

onMounted(async () => {
  await load()
  resume(['country_block'])
})

const allowList = computed(() => allowText.value.split(/[\s,]+/).map((s) => s.trim()).filter(Boolean))
const body = computed(() => ({ ...cb.value, countries: cb.value.mode ? cb.value.countries : [], allow: allowList.value }))
// Any change makes the last check stale.
watch([cb, allowText], () => (plan.value = null), { deep: true })

const sortedChosen = computed(() => [...(cb.value?.countries || [])].sort((a, b) => name(a).localeCompare(name(b), locale.value)))
const matches = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return []
  return COUNTRY_CODES.filter((c) => !cb.value.countries.includes(c) && (c.toLowerCase() === q || name(c).toLowerCase().includes(q)))
    .sort((a, b) => name(a).localeCompare(name(b), locale.value))
    .slice(0, 8)
})
function add(c) {
  if (!cb.value.countries.includes(c)) cb.value.countries.push(c)
  query.value = ''
}
function remove(c) {
  cb.value.countries = cb.value.countries.filter((x) => x !== c)
}
function onEnter() {
  if (matches.value.length) add(matches.value[0])
}
function addMyIP() {
  const ip = info.value?.your_ip
  if (ip && !allowList.value.includes(ip)) allowText.value = [...allowList.value, ip].join('\n')
}

const gp = computed(() => info.value?.guard_ports || {})
const panelPorts = computed(() => [gp.value.panel, gp.value.tools].filter(Boolean).join(', '))
const noPorts = computed(() => cb.value && !cb.value.all_ports && !cb.value.ssh && !cb.value.panel && !cb.value.web && !cb.value.custom.trim())

async function check() {
  error.value = ''
  notice.value = ''
  checking.value = true
  try {
    plan.value = await api('POST', 'api/security/country/preview', body.value)
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    checking.value = false
  }
}

async function save() {
  error.value = ''
  notice.value = ''
  if (cb.value.mode) {
    const list = sortedChosen.value.map(name).join(', ')
    const msg = cb.value.mode === 'block' ? t('fwcountry.confirm_block', { list }) : t('fwcountry.confirm_allow', { list })
    if (!window.confirm(msg)) return
  }
  saving.value = true
  try {
    const res = await api('PUT', 'api/security/country', body.value)
    if (res?.id && res?.status) {
      watchJob(res)
    } else {
      notice.value = t('fwcountry.off_done')
      await load()
    }
  } catch (e) {
    error.value = errorMessage(e)
    if (e?.code === 'country_locks_out') check()
  } finally {
    saving.value = false
  }
}

const svcName = (s) => ({ ssh: 'SSH', panel: t('fwcountry.svc_panel'), tools: 'phpMyAdmin · Adminer' })[s] || s
const cutCount = computed(() => (plan.value?.sessions || []).filter((s) => s.cut).length)
</script>

<template>
  <section class="panel">
    <div class="panel-head">
      <h2 class="panel-title"><Icon name="globe" :size="17" />{{ t('fwcountry.title') }}</h2>
      <span v-if="info" class="row">
        <span class="status-pill" :class="info.loaded ? 'ok' : info.settings.mode ? 'warn' : ''">{{ info.loaded ? t('fwcountry.loaded') : info.settings.mode ? t('fwcountry.not_loaded') : t('drawer.off') }}</span>
        <span v-if="info.loaded" class="muted small">{{ t('fwcountry.dropped', { n: num(info.dropped) }, Number(info.dropped) || 0) }}</span>
      </span>
    </div>
    <div v-if="!info && !error" class="panel-body"><span class="skel" style="height: 160px; border-radius: 12px; display: block"></span></div>
    <form v-else class="panel-body stack" @submit.prevent="save">
      <p class="muted small flush">{{ t('fwcountry.body') }}</p>
      <p v-if="error" class="alert alert-crit pre-wrap flush" role="alert">{{ error }}</p>
      <p v-if="notice" class="alert alert-ok flush" role="status">{{ notice }}</p>
      <JobLog v-if="job" :job="job" @close="clearJob" />

      <template v-if="cb">
        <fieldset class="modes">
          <legend class="sr-only">{{ t('fwcountry.title') }}</legend>
          <label class="check"><input v-model="cb.mode" type="radio" value="" /><span>{{ t('drawer.off') }}</span></label>
          <label class="check"><input v-model="cb.mode" type="radio" value="block" /><span>{{ t('country.mode_block') }}</span></label>
          <label class="check"><input v-model="cb.mode" type="radio" value="allow" /><span>{{ t('country.mode_allow') }}</span></label>
        </fieldset>

        <template v-if="cb.mode">
          <div class="field">
            <span>{{ t('country.countries') }}</span>
            <div class="cc-chips">
              <span v-for="c in sortedChosen" :key="c" class="chip cc-chip" :class="cb.mode === 'block' ? 'cc-block' : 'cc-allow'">
                <span class="mono cc-code">{{ c }}</span>{{ name(c) }}
                <button type="button" class="cc-x" :aria-label="t('country.remove', { name: name(c) })" @click="remove(c)">×</button>
              </span>
              <span v-if="!cb.countries.length" class="muted small">{{ t('country.none_selected') }}</span>
            </div>
            <div class="cc-search">
              <input v-model="query" class="input" type="search" :placeholder="t('country.search')" :aria-label="t('country.search')" autocomplete="off" @keydown.enter.prevent="onEnter" />
              <ul v-if="query.trim()" class="cc-list" role="listbox">
                <li v-for="c in matches" :key="c">
                  <button type="button" class="cc-item" @click="add(c)"><span class="mono cc-code">{{ c }}</span>{{ name(c) }}</button>
                </li>
                <li v-if="!matches.length" class="muted small cc-none">{{ t('country.no_match') }}</li>
              </ul>
            </div>
          </div>

          <fieldset class="ports">
            <legend>{{ t('fwcountry.ports') }}</legend>
            <label class="check"><input v-model="cb.all_ports" type="checkbox" /><span>{{ t('fwcountry.all_ports') }}</span></label>
            <p v-if="cb.all_ports" class="muted small flush indent">{{ t('fwcountry.all_ports_hint', { n: info.ports.udp_below || 32768 }) }}</p>
            <template v-else>
              <label class="check"><input v-model="cb.ssh" type="checkbox" /><span>{{ t('fwcountry.port_ssh', { port: gp.ssh }) }}</span></label>
              <label class="check"><input v-model="cb.panel" type="checkbox" /><span>{{ t('fwcountry.port_panel', { ports: panelPorts }) }}</span></label>
              <label class="check"><input v-model="cb.web" type="checkbox" /><span>{{ t('fwcountry.port_web') }}</span></label>
              <label class="field custom">
                <span>{{ t('fwcountry.port_custom') }}</span>
                <input v-model="cb.custom" class="input mono" placeholder="8080, 3000-3010, 51820/udp" autocomplete="off" />
                <small class="muted">{{ t('fwcountry.port_custom_hint') }}</small>
              </label>
              <p v-if="noPorts" class="alert alert-warn flush">{{ t('errors.country_no_ports') }}</p>
            </template>
          </fieldset>

          <label class="field">
            <span>{{ t('fwcountry.allow') }}</span>
            <textarea v-model="allowText" class="input mono" rows="2" spellcheck="false" autocomplete="off" placeholder="203.0.113.7&#10;198.51.100.0/24"></textarea>
            <small class="muted">{{ t('fwcountry.allow_hint') }}</small>
          </label>
          <div v-if="info.your_ip && !allowList.includes(info.your_ip)" class="row">
            <button type="button" class="btn btn-sm" @click="addMyIP"><Icon name="plus" :size="14" />{{ t('fwcountry.add_my_ip', { ip: info.your_ip }) }}</button>
          </div>

          <!-- the check: what would be loaded, and whom it would cut -->
          <div v-if="plan" class="plan stack-tight">
            <p class="flush"><Icon name="info" :size="15" /> {{ t('fwcountry.plan_ranges', { n: num(plan.ranges), mb: Math.max(1, Math.ceil(plan.memory / 1048576)) }) }}</p>
            <p class="flush">{{ plan.your_country ? t('fwcountry.plan_you', { ip: plan.your_ip, country: name(plan.your_country) }) : t('fwcountry.plan_you_unknown', { ip: plan.your_ip }) }}</p>
            <p v-if="plan.lockout" class="alert alert-crit flush">{{ t('errors.country_locks_out', { detail: plan.lockout }) }}</p>
            <p v-else-if="plan.too_large" class="alert alert-crit flush">{{ t('errors.country_too_large', { detail: num(plan.ranges) }) }}</p>
            <p v-else class="alert alert-ok flush">{{ t('fwcountry.plan_ok') }}</p>
            <div v-if="plan.sessions.length" class="table-wrap">
              <table class="table">
                <caption class="sr-only">{{ t('fwcountry.sessions') }}</caption>
                <thead>
                  <tr>
                    <th>{{ t('fwcountry.sessions') }}</th>
                    <th>{{ t('fwcountry.svc') }}</th>
                    <th>{{ t('country.countries') }}</th>
                    <th>{{ t('fwcountry.next_conn') }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="s in plan.sessions" :key="s.addr + s.port">
                    <td class="mono small">{{ s.addr }}</td>
                    <td>{{ svcName(s.service) }} <span class="muted small mono">{{ s.port }}</span></td>
                    <td class="small">{{ name(s.country) }}</td>
                    <td><span class="status-pill" :class="s.cut ? 'crit' : 'ok'">{{ s.cut ? t('fwcountry.cut') : t('fwcountry.kept') }}</span></td>
                  </tr>
                </tbody>
              </table>
            </div>
            <p v-else class="muted small flush">{{ t('fwcountry.sessions_none') }}</p>
            <p v-if="cutCount" class="muted small flush">{{ t('fwcountry.cut_hint') }}</p>
          </div>
        </template>

        <div class="notes small">
          <p class="muted">{{ t('fwcountry.note_conns') }}</p>
          <p class="muted">{{ t('fwcountry.note_boot') }}</p>
          <p class="muted">{{ t('fwcountry.note_proxy') }}</p>
          <p class="muted">{{ info.data?.month ? t('country.db', { month: info.data.month, date: fmtDate(info.data.fetched) }) : t('fwcountry.db_none') }}</p>
          <p class="muted">
            {{ t('country.data') }} <a :href="info.attribution_url" target="_blank" rel="noopener noreferrer">{{ info.attribution }}</a> ({{ info.license }})
          </p>
        </div>

        <div class="row">
          <button v-if="cb.mode" type="button" class="btn" :disabled="checking || saving || running || !cb.countries.length || noPorts" @click="check"><Icon name="search" :size="15" />{{ checking ? t('fwcountry.checking') : t('fwcountry.check') }}</button>
          <button class="btn btn-primary" :disabled="checking || saving || running || (cb.mode && (!cb.countries.length || noPorts))"><Icon name="check" :size="15" />{{ t('files.save') }}</button>
          <span v-if="saving || checking" class="muted small">{{ t('fwcountry.wait') }}</span>
        </div>
      </template>
    </form>
  </section>
</template>

<style scoped>
.flush { margin: 0; }
fieldset { border: 0; padding: 0; margin: 0; }
.modes { display: flex; flex-wrap: wrap; gap: 8px 22px; }
.ports { display: flex; flex-direction: column; gap: 8px; }
.ports legend { font-size: 13px; font-weight: 600; color: var(--text-2); margin-bottom: 6px; padding: 0; }
.indent { padding-left: 25px; }
.custom { max-width: 420px; margin-top: 4px; }
.cc-chips { display: flex; flex-wrap: wrap; gap: 6px; margin: 4px 0 8px; }
.cc-chip { gap: 6px; padding-right: 4px; }
.cc-block { background: var(--crit-soft); color: var(--crit); }
.cc-allow { background: var(--ok-soft); color: var(--ok); }
.cc-code { font-size: 11.5px; font-weight: 700; opacity: 0.8; }
.cc-x { border: 0; background: transparent; color: inherit; cursor: pointer; font-size: 15px; line-height: 1; padding: 0 4px; border-radius: 4px; }
.cc-x:hover { background: color-mix(in srgb, currentColor 15%, transparent); }
.cc-search { position: relative; max-width: 360px; }
.cc-list { list-style: none; margin: 4px 0 0; padding: 4px; border: 1px solid var(--border); border-radius: 8px; background: var(--surface); box-shadow: var(--shadow-md, 0 4px 14px rgba(0, 0, 0, 0.08)); }
.cc-item { display: flex; gap: 8px; align-items: center; width: 100%; text-align: left; border: 0; background: transparent; color: var(--text); padding: 6px 8px; border-radius: 6px; cursor: pointer; font: inherit; }
.cc-item:hover, .cc-item:focus-visible { background: var(--accent-soft); }
.cc-none { padding: 6px 8px; }
.plan { padding: 12px 14px; border: 1px solid var(--border); border-radius: 12px; background: var(--surface-2); }
.plan .icon { vertical-align: -2px; color: var(--accent); }
.notes p { margin: 0 0 6px; max-width: 80ch; }
</style>
