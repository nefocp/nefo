<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Modal from './Modal.vue'
import Icon from './Icon.vue'
import { api, ApiError } from '../api.js'
import { errorMessage } from '../errors.js'

// "Move this server": restoring a panel backup. The panel reads the
// backup and lists what it would create here, item by item (software,
// websites from their newest backups, their settings, cron jobs, programs,
// firewall rules and forwards, website jails, country blocking, alerts,
// storages, schedules). Nothing changes until the
// admin ticks items and confirms with the old server's name; the restore
// applies only ticked items whose digest is still the one shown here.
// Items that run commands or decide where data goes are shown verbatim and,
// for a backup found on a storage, start unticked.
const props = defineProps({
  backup: { type: Object, required: true },
  busy: { type: Boolean, default: false },
})
const emit = defineEmits(['close', 'started'])
const { t, te, locale } = useI18n()

const plan = ref(null)
const error = ref('')
const reading = ref(false)
const passphrase = ref('')
const askPassphrase = ref(!props.backup.local && (props.backup.encrypted || []).length > 0)
const ticked = ref({})
const confirmText = ref('')

async function read() {
  reading.value = true
  error.value = ''
  try {
    const p = await api('POST', `api/backups/${props.backup.id}/panel-preview`, passphrase.value ? { passphrase: passphrase.value } : {})
    plan.value = p
    const on = {}
    for (const it of p.items) if (it.status === 'new' && it.default) on[it.id] = true
    ticked.value = on
  } catch (e) {
    if (e instanceof ApiError && ['backup_need_passphrase', 'backup_wrong_passphrase'].includes(e.code)) askPassphrase.value = true
    error.value = errorMessage(e)
  } finally {
    reading.value = false
  }
}
onMounted(read)

// The groups in the order the restore applies them.
const groupOrder = ['software', 'sites', 'certificates', 'site_settings', 'sftp', 'git', 'monitors', 'redis', 'cron', 'daemons', 'firewall', 'security', 'alerts', 'storages', 'dns', 'mail', 'panel', 'docker', 'schedules']
const groups = computed(() => {
  const items = plan.value?.items || []
  return groupOrder
    .map((g) => ({ id: g, items: items.filter((it) => it.group === g) }))
    .filter((g) => g.items.length)
})
const applicable = (it) => it.status === 'new'
const count = computed(() => Object.values(ticked.value).filter(Boolean).length)
const total = computed(() => (plan.value?.items || []).filter(applicable).length)

function setGroup(g, on) {
  const next = { ...ticked.value }
  for (const it of g.items) if (applicable(it)) next[it.id] = on && (!it.risky || !plan.value.found || !!next[it.id])
  ticked.value = next
}

const kindLabel = (k) => (te(`backups.kind_${k}`) ? t(`backups.kind_${k}`) : k)
const remoteLabel = (r) => t(r === 'sftp' ? 'backups.remote_sftp' : r === 'gdrive' ? 'backups.remote_gdrive' : 'backups.remote_s3')

// Titles the server writes in English are named here.
function title(it) {
  const [kind, arg] = [it.id.split(':')[0], it.id.slice(it.id.indexOf(':') + 1)]
  switch (kind) {
    case 'site_nginx': return t('backups.move_item_nginx', { site: it.site })
    case 'site_proxy': return t('backups.move_item_proxy', { site: it.site })
    case 'fw_on': return t('backups.move_item_fw_on')
    case 'fw_install': return t('backups.move_item_fw_install')
    case 'fail2ban': return 'fail2ban'
    case 'fail2ban_web': return t('fwjail.title')
    case 'country_block': return t('fwcountry.title')
    case 'malware_schedule': return t('scansched.title')
    case 'alerts': return t('backups.move_item_alerts')
    case 'mail_relay': return t('backups.move_item_mail_relay')
    case 'history_retention': return t('backups.move_item_history_retention')
    case 'db_trash_days': return t('databases.trash.title')
    case 'storage': return remoteLabel(arg)
    case 'schedule': {
      const [k, target] = [it.title.split(' ')[0], it.title.slice(it.title.indexOf(' ') + 1)]
      return target === '*' ? t(`backups.all_${k}`) : `${kindLabel(k)} · ${target}`
    }
    case 'cron': return it.title || t('backups.move_item_cron')
    case 'daemon': return it.title || t('backups.move_item_daemon')
    case 'docker_network': return t('backups.move_item_network', { name: it.title })
    case 'docker_registry': return t('backups.move_item_registry', { host: it.title })
  }
  return it.title
}
function reason(it) {
  if (!it.reason) return ''
  const [r, arg] = it.reason.split(':')
  const key = `backups.move_reason_${r}`
  return te(key) ? t(key, { name: arg || '' }) : it.reason
}
const statusLabel = (s) => t(`backups.move_status_${s}`)
// The panel's settings come with their number of days.
function detail(it) {
  const n = Number(it.detail)
  if (it.id === 'history_retention') return t('dash.keep_days', { n })
  if (it.id === 'db_trash_days') return t('databases.trash.kept_for', { n }, n)
  return it.detail
}
// Commands, rules and addresses are shown as they are; other details
// (versions, dates) in the item's line.
const verbatim = (it) => it.risky || (it.detail || '').includes('\n')

const when = computed(() => (plan.value ? new Date(plan.value.created_at).toLocaleString(locale.value, { dateStyle: 'medium', timeStyle: 'short' }) : ''))
const target = computed(() => props.backup.target)

async function start() {
  error.value = ''
  const items = {}
  for (const it of plan.value.items) if (ticked.value[it.id] && applicable(it)) items[it.id] = it.digest
  try {
    const body = { confirm: confirmText.value.trim(), items }
    if (passphrase.value) body.passphrase = passphrase.value
    emit('started', await api('POST', `api/backups/${props.backup.id}/panel-restore`, body))
  } catch (e) {
    error.value = errorMessage(e)
  }
}
</script>

<template>
  <Modal wide danger :title="t('backups.move_title', { server: target })" @close="emit('close')">
    <div class="stack">
      <p class="mv-intro">{{ t('backups.move_intro') }}</p>
      <p v-if="plan?.found" class="alert alert-warn">{{ t('backups.move_found_warn') }}</p>
      <form v-if="askPassphrase" class="field" @submit.prevent="read">
        <label for="move-passphrase">{{ t('backups.restore_passphrase') }}</label>
        <div class="row">
          <input id="move-passphrase" v-model="passphrase" class="input mono grow" type="password" autocomplete="off" spellcheck="false" />
          <button class="btn btn-sm" :disabled="reading">{{ t('backups.restore_found_read') }}</button>
        </div>
        <small class="muted">{{ t('backups.restore_passphrase_hint') }}</small>
      </form>
      <p v-if="reading" class="muted small" role="status">{{ t('backups.move_reading') }}</p>
      <p v-if="error" class="alert alert-crit pre-wrap" role="alert">{{ error }}</p>

      <template v-if="plan && !reading">
        <dl class="kv mv-kv">
          <div><dt>{{ t('backups.move_from') }}</dt><dd class="mono">{{ plan.server }}</dd></div>
          <div v-if="plan.os"><dt>{{ t('backups.move_os') }}</dt><dd>{{ plan.os }}</dd></div>
          <div><dt>{{ t('backups.col_created') }}</dt><dd>{{ when }}</dd></div>
          <div><dt>{{ t('backups.move_to') }}</dt><dd class="mono">{{ plan.this_server }}</dd></div>
        </dl>
        <p class="muted small">{{ t('backups.move_order') }}</p>

        <section v-for="g in groups" :key="g.id" class="mv-group">
          <header class="mv-group-head">
            <h3>{{ t(`backups.move_group_${g.id}`) }}</h3>
            <div v-if="g.items.filter(applicable).length > 1" class="mv-group-actions">
              <button type="button" class="btn btn-ghost btn-sm" @click="setGroup(g, true)">{{ t('backups.move_tick_all') }}</button>
              <button type="button" class="btn btn-ghost btn-sm" @click="setGroup(g, false)">{{ t('backups.move_tick_none') }}</button>
            </div>
          </header>
          <ul class="mv-items">
            <li v-for="it in g.items" :key="it.id" class="mv-item" :class="{ off: !applicable(it), risky: it.risky && applicable(it) }">
              <label class="mv-line">
                <input v-model="ticked[it.id]" type="checkbox" :disabled="!applicable(it)" />
                <span class="mv-text">
                  <span class="mv-title" :class="{ mono: it.group === 'firewall' && it.id.startsWith('fw_rule') }">{{ title(it) }}</span>
                  <span v-if="it.site && it.group !== 'sites' && title(it) !== it.site" class="mv-site mono">{{ it.site }}</span>
                  <span v-if="it.detail && !verbatim(it)" class="mv-detail">{{ detail(it) }}</span>
                  <span v-if="!applicable(it)" class="status-pill" :class="it.status === 'invalid' ? 'crit' : ''">{{ statusLabel(it.status) }}</span>
                  <span v-else-if="it.risky" class="tag tag-warn mv-tag"><Icon name="shieldAlert" :size="12" />{{ t('backups.move_risky') }}</span>
                </span>
              </label>
              <p v-if="reason(it)" class="mv-reason small">{{ reason(it) }}</p>
              <pre v-if="it.detail && verbatim(it)" class="code-block small mv-pre">{{ it.detail }}</pre>
            </li>
          </ul>
        </section>

        <form class="stack" @submit.prevent="start">
          <label class="field">
            <span>{{ t('websites.delete_confirm', { domain: target }) }}</span>
            <input v-model="confirmText" class="input" autocomplete="off" spellcheck="false" required />
          </label>
          <div class="modal-actions">
            <span class="muted small mv-count">{{ t('backups.move_count', { n: count, total }) }}</span>
            <button type="button" class="btn btn-ghost" @click="emit('close')">{{ t('common.cancel') }}</button>
            <button class="btn btn-danger btn-solid" :disabled="busy || !count || confirmText.trim() !== target"><Icon name="server" />{{ t('backups.move_start') }}</button>
          </div>
        </form>
      </template>
    </div>
  </Modal>
</template>

<style scoped>
.mv-intro { margin: 0; }
.mv-kv { grid-template-columns: repeat(auto-fill, minmax(170px, 1fr)); gap: 10px 18px; }
.mv-group { border: 1px solid var(--border); border-radius: 12px; padding: 10px 12px; }
.mv-group-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; flex-wrap: wrap; }
.mv-group-head h3 { margin: 0; font-size: 14px; }
.mv-group-actions { display: flex; gap: 4px; }
.mv-items { list-style: none; margin: 6px 0 0; padding: 0; display: grid; gap: 2px; }
.mv-item { padding: 6px 4px; border-radius: 8px; }
.mv-item.risky { background: rgb(217 154 11 / 0.08); }
.mv-item.off .mv-title { color: var(--muted); }
.mv-line { display: flex; gap: 10px; align-items: flex-start; cursor: pointer; }
.mv-line input { margin-top: 3px; flex: none; }
.mv-text { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; min-width: 0; }
.mv-title { font-weight: 600; overflow-wrap: anywhere; }
.mv-site, .mv-detail { color: var(--muted); font-size: 12.5px; overflow-wrap: anywhere; }
.mv-tag { min-height: 20px; font-size: 11px; }
.mv-tag .icon { margin-right: 3px; }
.mv-reason { margin: 2px 0 0 26px; color: var(--muted); }
.mv-pre { margin: 6px 0 0 26px; max-height: 180px; white-space: pre-wrap; overflow-wrap: anywhere; }
.mv-count { margin-right: auto; }
@media (max-width: 640px) {
  .mv-reason, .mv-pre { margin-left: 0; }
}
</style>
