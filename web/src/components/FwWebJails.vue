<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from './Icon.vue'
import JobLog from './JobLog.vue'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'
import { useJob } from '../composables/useJob.js'

// FwWebJails is the website jails of fail2ban (internal/security/webjails.go):
// WordPress sign-in, scanners and password-protected folders, read from the
// websites' access logs, with the addresses that are never blocked.
const emit = defineEmits(['saved'])
const { t } = useI18n()

const info = ref(null)
const cfg = ref(null)
const ignoreText = ref('')
const error = ref('')
const notice = ref('')
const busy = ref(false)
const { job, running, watch: watchJob, resume, clear: clearJob } = useJob(async (j) => {
  if (j.status === 'succeeded') notice.value = t('fwjail.saved')
  await load()
  emit('saved')
})

const JAILS = [
  { key: 'wordpress', icon: 'wordpress' },
  { key: 'scan', icon: 'search' },
  { key: 'auth', icon: 'lock' },
]

async function load() {
  try {
    const res = await api('GET', 'api/security/fail2ban/web')
    info.value = res
    cfg.value = JSON.parse(JSON.stringify(res.settings))
    if (cfg.value.xmlrpc == null) cfg.value.xmlrpc = true
    ignoreText.value = (res.settings.ignore || []).join('\n')
  } catch (e) {
    error.value = errorMessage(e)
  }
}

onMounted(async () => {
  await load()
  resume(['fail2ban_web'])
})

const ignoreList = computed(() => ignoreText.value.split(/[\s,]+/).map((s) => s.trim()).filter(Boolean))
const myIPListed = computed(() => !info.value?.your_ip || ignoreList.value.includes(info.value.your_ip) || info.value.your_ip_ignored)

function addMyIP() {
  if (!info.value?.your_ip || ignoreList.value.includes(info.value.your_ip)) return
  ignoreText.value = [...ignoreList.value, info.value.your_ip].join('\n')
}

function resetJail(key) {
  const d = info.value.defaults[key]
  cfg.value[key] = { ...cfg.value[key], maxretry: d.maxretry, findtime: d.findtime, bantime: d.bantime }
}

async function save() {
  error.value = ''
  notice.value = ''
  busy.value = true
  try {
    const body = { ...cfg.value, ignore: ignoreList.value }
    for (const j of JAILS) {
      const s = body[j.key]
      body[j.key] = { on: !!s.on, maxretry: Number(s.maxretry), findtime: Number(s.findtime), bantime: Number(s.bantime) }
    }
    const res = await api('PUT', 'api/security/fail2ban/web', body)
    if (res?.id && res?.status) {
      watchJob(res)
    } else {
      notice.value = t('fwjail.saved')
      await load()
      emit('saved')
    }
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

const cfSites = computed(() => info.value?.cloudflare_sites || [])
const anyOn = computed(() => cfg.value && JAILS.some((j) => cfg.value[j.key].on))
</script>

<template>
  <section class="panel">
    <div class="panel-head">
      <h2 class="panel-title"><Icon name="globe" :size="17" />{{ t('fwjail.title') }}</h2>
      <span v-if="info" class="muted small">{{ info.logs ? t('fwjail.logs', { n: info.logs }, info.logs) : t('fwjail.no_logs') }}</span>
    </div>
    <div v-if="!info && !error" class="panel-body"><span class="skel" style="height: 120px; border-radius: 12px; display: block"></span></div>
    <form v-else class="panel-body stack" @submit.prevent="save">
      <p class="muted small flush">{{ t('fwjail.body') }}</p>
      <p v-if="error" class="alert alert-crit pre-wrap flush" role="alert">{{ error }}</p>
      <p v-if="notice" class="alert alert-ok flush" role="status">{{ notice }}</p>
      <JobLog v-if="job" :job="job" @close="clearJob" />
      <template v-if="cfg">
        <div v-for="j in JAILS" :key="j.key" class="jail" :class="{ on: cfg[j.key].on }">
          <div class="opt jail-head">
            <span class="jail-ico"><Icon :name="j.icon" :size="17" /></span>
            <div class="opt-text">
              <div class="opt-title">{{ t(`fwjail.name_${j.key}`) }} <span class="mono muted small">nefo-{{ j.key }}</span></div>
              <div class="opt-hint">{{ t(`fwjail.hint_${j.key}`) }}</div>
            </div>
            <button type="button" class="switch" role="switch" :aria-checked="cfg[j.key].on" :aria-label="t(`fwjail.name_${j.key}`)" @click="cfg[j.key].on = !cfg[j.key].on"></button>
          </div>
          <div v-if="cfg[j.key].on" class="jail-limits">
            <label class="field">
              <span>{{ t('fwjail.maxretry') }}</span>
              <input v-model.number="cfg[j.key].maxretry" class="input mono" type="number" min="1" max="1000" required />
            </label>
            <label class="field">
              <span>{{ t('fwjail.findtime') }}</span>
              <input v-model.number="cfg[j.key].findtime" class="input mono" type="number" min="1" max="1440" required />
            </label>
            <label class="field">
              <span>{{ t('fwjail.bantime') }}</span>
              <input v-model.number="cfg[j.key].bantime" class="input mono" type="number" min="1" max="43200" required />
            </label>
            <button type="button" class="btn btn-sm btn-ghost jail-reset" @click="resetJail(j.key)">{{ t('fwjail.defaults') }}</button>
            <label v-if="j.key === 'wordpress'" class="check jail-xmlrpc">
              <input v-model="cfg.xmlrpc" type="checkbox" />
              <span>{{ t('fwjail.xmlrpc') }}<small class="muted">{{ t('fwjail.xmlrpc_hint') }}</small></span>
            </label>
          </div>
        </div>

        <label class="field">
          <span>{{ t('fwjail.ignore') }}</span>
          <textarea v-model="ignoreText" class="input mono" rows="3" spellcheck="false" autocomplete="off" placeholder="203.0.113.7&#10;198.51.100.0/24"></textarea>
          <small class="muted">{{ t('fwjail.ignore_hint') }}</small>
        </label>
        <div v-if="!myIPListed" class="alert alert-warn alert-row flush">
          <span>{{ t('fwjail.ip_not_ignored', { ip: info.your_ip }) }}</span>
          <button type="button" class="btn btn-sm" @click="addMyIP"><Icon name="plus" :size="14" />{{ t('fwjail.add_my_ip', { ip: info.your_ip }) }}</button>
        </div>

        <div v-if="cfSites.length" class="alert alert-info flush cf">
          <p>{{ t('fwjail.cf_body') }}</p>
          <ul>
            <li v-for="s in cfSites" :key="s.domain"><strong>{{ s.domain }}</strong> <span class="muted small">({{ s.real_ip ? t('fwjail.cf_realip') : t('fwjail.cf_seen') }})</span></li>
          </ul>
        </div>

        <p class="muted small flush">{{ t('fwjail.cost', { n: info.logs }, info.logs) }}</p>
        <p v-if="anyOn && !info.running" class="alert alert-warn flush">{{ t('fwjail.not_running') }}</p>
        <div><button class="btn btn-primary" :disabled="busy || running"><Icon name="check" :size="15" />{{ t('files.save') }}</button></div>
      </template>
    </form>
  </section>
</template>

<style scoped>
.flush { margin: 0; }
.jail { border: 1px solid var(--border); border-radius: 12px; overflow: hidden; }
.jail .opt { border: 0; border-radius: 0; }
.jail.on { border-color: color-mix(in srgb, var(--accent) 40%, var(--border)); }
.jail-ico { width: 34px; height: 34px; border-radius: 10px; display: grid; place-items: center; flex: none; background: var(--accent-soft); color: var(--accent); }
.jail-limits { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)) auto; gap: 12px; align-items: end; padding: 12px 14px; border-top: 1px solid var(--border); background: var(--surface-2); }
.jail-reset { justify-self: start; }
.jail-xmlrpc { grid-column: 1 / -1; align-items: flex-start; }
.jail-xmlrpc input { margin-top: 2px; }
.jail-xmlrpc small { display: block; font-weight: 400; }
.alert-row { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.cf p { margin: 0 0 6px; }
.cf ul { margin: 0; padding-left: 18px; }
@media (max-width: 640px) {
  .jail-limits { grid-template-columns: 1fr 1fr; }
}
</style>
