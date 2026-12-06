<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'
import { providerMark, providerColor } from '../dns.js'
import Icon from './Icon.vue'
import Modal from './Modal.vue'

// Settings → DNS providers: the accounts whose zones the DNS page, "point
// DNS here", the e-mail helper and DNS validation of certificates use.
// Secret credentials are never shown again once saved, only their last
// characters. Nothing is sent to a provider until the admin saves or tests
// an account.
const { t, te, locale } = useI18n()
const accounts = ref(null)
const providers = ref([])
const error = ref('')
const notice = ref('')
const tests = ref({}) // account id → { zones, shared } or { error }
const testing = ref(0)

async function load() {
  try {
    const res = await api('GET', 'api/settings/dns-providers')
    accounts.value = res.accounts || []
    providers.value = res.providers || []
  } catch (e) {
    error.value = errorMessage(e)
  }
}
onMounted(load)

const info = (kind) => providers.value.find((p) => p.kind === kind) || { kind, name: kind, fields: [] }
const title = (a) => (a.label ? `${a.name} (${a.label})` : a.name)
const full = computed(() => (accounts.value || []).length >= 20)
const formatDate = (v) => new Date(v).toLocaleDateString(locale.value, { dateStyle: 'medium' })

// ---- add and edit ----
const form = ref(null) // { id, provider, label, creds, replace }
const formError = ref('')
const busy = ref(false)
const formInfo = computed(() => (form.value?.provider ? info(form.value.provider) : null))
// Credentials are sent when adding, or when replacing them.
const sendCreds = computed(() => !!form.value && (!form.value.id || form.value.replace))

function openNew() {
  formError.value = ''
  notice.value = ''
  form.value = { id: 0, provider: '', label: '', creds: {}, replace: true }
}

function openEdit(a) {
  formError.value = ''
  notice.value = ''
  form.value = { id: a.id, provider: a.provider, label: a.label, creds: {}, replace: false }
}

function pick(kind) {
  if (form.value.provider === kind) return
  form.value.provider = kind
  form.value.creds = {}
  formError.value = ''
}

async function save() {
  const f = form.value
  busy.value = true
  formError.value = ''
  const body = { label: f.label.trim() }
  if (sendCreds.value) {
    body.credentials = {}
    for (const x of formInfo.value.fields) body.credentials[x.key] = (f.creds[x.key] || '').trim()
  }
  try {
    let id = f.id
    if (f.id) {
      await api('PUT', `api/settings/dns-providers/${f.id}`, body)
      notice.value = t('dnsprov.changed', { account: title({ name: formInfo.value.name, label: body.label }) })
    } else {
      body.provider = f.provider
      const a = await api('POST', 'api/settings/dns-providers', body)
      notice.value = t('dnsprov.added', { account: title(a) })
      id = a.id
    }
    const checked = sendCreds.value
    form.value = null
    delete tests.value[id]
    await load()
    // New credentials: show their zones, and the ones another account
    // also holds.
    if (checked) test({ id })
  } catch (e) {
    // The field's name instead of its key.
    if (e.code === 'dns_credentials_invalid' && te(`dnsprov.field_${e.data?.detail}`)) formError.value = t('errors.dns_credentials_invalid', { detail: fieldLabel(e.data.detail) })
    else formError.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

async function test(a) {
  testing.value = a.id
  try {
    const res = await api('POST', `api/settings/dns-providers/${a.id}/test`)
    tests.value = { ...tests.value, [a.id]: { zones: res.zones || [], shared: res.shared || [] } }
  } catch (e) {
    tests.value = { ...tests.value, [a.id]: { error: errorMessage(e) } }
  } finally {
    testing.value = 0
  }
}

async function remove(a) {
  if (!window.confirm(t('dnsprov.remove_confirm', { account: title(a) }))) return
  error.value = ''
  notice.value = ''
  try {
    await api('DELETE', `api/settings/dns-providers/${a.id}`)
    notice.value = t('dnsprov.removed', { account: title(a) })
    await load()
  } catch (e) {
    error.value = errorMessage(e)
  }
}

const fieldLabel = (key) => t(`dnsprov.field_${key}`)
// What an account's credentials look like now: the secret ones as their
// last characters.
const credText = (a) =>
  info(a.provider)
    .fields.map((x) => a.fields?.[x.key])
    .filter(Boolean)
    .join(' · ')
</script>

<template>
  <section class="panel">
    <div class="panel-head">
      <h2 class="panel-title"><Icon name="cloud" :size="17" />{{ t('dnsprov.title') }}</h2>
      <button type="button" class="btn btn-sm" :disabled="!accounts || full" @click="openNew"><Icon name="plus" :size="14" />{{ t('dnsprov.add') }}</button>
    </div>
    <div class="panel-body stack">
      <p class="muted small" style="margin: 0">{{ t('dnsprov.hint') }}</p>
      <p v-if="error" class="alert alert-crit pre-wrap" role="alert" style="margin: 0">{{ error }}</p>
      <p v-if="notice" class="alert alert-ok" role="status" style="margin: 0">{{ notice }}</p>
    </div>
    <span v-if="!accounts && !error" class="skel" style="height: 120px; margin: 0 18px 18px; display: block; border-radius: 12px"></span>
    <div v-else-if="accounts && !accounts.length" class="empty">
      <div class="empty-icon"><Icon name="cloud" :size="26" /></div>
      <p class="empty-lead">{{ t('dnsprov.none') }}</p>
      <p class="muted">{{ t('dnsprov.none_hint') }}</p>
      <button type="button" class="btn btn-primary" @click="openNew"><Icon name="plus" :size="15" />{{ t('dnsprov.add') }}</button>
    </div>
    <div v-else-if="accounts" class="table-wrap">
      <table class="table prov-table">
        <thead>
          <tr>
            <th>{{ t('dnsprov.col_account') }}</th>
            <th class="col-cred">{{ t('dnsprov.col_credentials') }}</th>
            <th>{{ t('dnsprov.col_check') }}</th>
            <th><span class="sr-only">{{ t('common.more') }}</span></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="a in accounts" :key="a.id">
            <td class="acct-cell">
              <div class="name-ico">
                <span class="tile prov-tile" :style="{ '--pc': providerColor(a.provider) }" aria-hidden="true">{{ providerMark(a.provider) }}</span>
                <div class="name-ico-text">
                  <strong>{{ a.name }}</strong><span v-if="a.label" class="muted"> · {{ a.label }}</span>
                  <div class="name-ico-sub">{{ t('dnsprov.added_on', { date: formatDate(a.created) }) }}</div>
                  <div v-if="credText(a)" class="name-ico-sub mono cred cred-inline">{{ credText(a) }}</div>
                </div>
              </div>
            </td>
            <td class="mono small cred col-cred">{{ credText(a) || '—' }}</td>
            <td class="small check-cell">
              <span v-if="testing === a.id" class="muted">{{ t('dnsprov.checking') }}</span>
              <template v-else-if="tests[a.id]?.error">
                <span class="tag tag-crit">{{ t('dnsprov.check_failed') }}</span>
                <div class="pre-wrap check-error">{{ tests[a.id].error }}</div>
              </template>
              <template v-else-if="tests[a.id]">
                <span class="tag tag-ok">{{ t('dnsprov.check_ok', { n: tests[a.id].zones.length }, tests[a.id].zones.length) }}</span>
                <div v-if="tests[a.id].zones.length" class="muted zones">{{ tests[a.id].zones.join(', ') }}</div>
                <div v-for="s in tests[a.id].shared" :key="s.zone" class="text-warn zones">{{ t('dnsprov.zone_shared', { zone: s.zone, accounts: s.accounts.join(', '), account: s.used_by }) }}</div>
              </template>
              <button v-else type="button" class="btn btn-sm" @click="test(a)">{{ t('dnsprov.check') }}</button>
            </td>
            <td class="num nowrap">
              <button type="button" class="icon-btn icon-btn-sm" :aria-label="t('dnsprov.check_named', { account: title(a) })" :title="t('dnsprov.check_named', { account: title(a) })" :disabled="testing === a.id" @click="test(a)"><Icon name="refresh" :size="15" /></button>
              <button type="button" class="icon-btn icon-btn-sm" :aria-label="t('dnsprov.edit', { account: title(a) })" :title="t('dnsprov.edit', { account: title(a) })" @click="openEdit(a)"><Icon name="edit" :size="15" /></button>
              <button type="button" class="icon-btn icon-btn-sm danger" :aria-label="t('dnsprov.remove', { account: title(a) })" :title="t('dnsprov.remove', { account: title(a) })" @click="remove(a)"><Icon name="trash" :size="15" /></button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <Modal v-if="form" wide :title="form.id ? t('dnsprov.edit_title', { provider: formInfo.name }) : t('dnsprov.add_title')" @close="form = null">
      <form class="stack" @submit.prevent="save">
        <p v-if="formError" class="alert alert-crit pre-wrap" role="alert" style="margin: 0">{{ formError }}</p>
        <div v-if="!form.id" class="field">
          <span>{{ t('dnsprov.provider') }}</span>
          <div class="prov-grid" role="radiogroup" :aria-label="t('dnsprov.provider')">
            <button v-for="p in providers" :key="p.kind" type="button" class="prov" role="radio" :aria-checked="form.provider === p.kind" @click="pick(p.kind)">
              <span class="prov-tile" :style="{ '--pc': providerColor(p.kind) }" aria-hidden="true">{{ providerMark(p.kind) }}</span>
              <span class="prov-name">{{ p.name }}</span>
            </button>
          </div>
        </div>

        <template v-if="formInfo">
          <div class="alert alert-info prov-note">
            <span class="pre-wrap">{{ t(`dnsprov.note_${formInfo.kind}`) }}</span>
            <a v-if="formInfo.token_url" :href="formInfo.token_url" target="_blank" rel="noopener noreferrer" class="prov-link">
              {{ t('dnsprov.open_provider', { provider: formInfo.name }) }}<Icon name="external" :size="13" />
            </a>
          </div>
          <p v-if="!formInfo.proxy" class="muted small" style="margin: 0">{{ t('dnsprov.no_proxy', { provider: formInfo.name }) }}</p>
          <label class="field">
            <span>{{ t('dnsprov.label') }}</span>
            <input v-model="form.label" class="input" maxlength="60" autocomplete="off" :placeholder="t('dnsprov.label_placeholder')" />
            <small class="muted">{{ t('dnsprov.label_hint') }}</small>
          </label>
          <label v-if="form.id" class="check"><input v-model="form.replace" type="checkbox" />{{ t('dnsprov.replace') }}</label>
          <template v-if="sendCreds">
            <label v-for="x in formInfo.fields" :key="x.key" class="field">
              <span>{{ fieldLabel(x.key) }}</span>
              <input
                v-model="form.creds[x.key]"
                class="input mono"
                :type="x.secret ? 'password' : 'text'"
                autocomplete="off"
                spellcheck="false"
                maxlength="512"
                required
                :placeholder="x.key === 'client_ip' ? '203.0.113.10' : ''"
              />
              <small v-if="x.key === 'client_ip'" class="muted">{{ t('dnsprov.client_ip_hint') }}</small>
            </label>
            <small class="muted">{{ t('dnsprov.secret_hint') }}</small>
          </template>
        </template>

        <div class="modal-actions">
          <button type="button" class="btn btn-ghost" @click="form = null">{{ t('common.cancel') }}</button>
          <button class="btn btn-primary" :disabled="busy || !formInfo">{{ sendCreds ? t('dnsprov.save_check') : t('dnsprov.save') }}</button>
        </div>
      </form>
    </Modal>
  </section>
</template>

<style scoped>
.prov-tile { width: 30px; height: 30px; border-radius: 8px; display: grid; place-items: center; flex: none; font-size: 10.5px; font-weight: 800; letter-spacing: 0.02em; color: #fff; background: var(--pc); }
.name-ico .tile.prov-tile { background: var(--pc); color: #fff; }
.cred { max-width: 260px; overflow-wrap: anywhere; }
.check-cell { min-width: 150px; max-width: 320px; }
.check-error { color: var(--crit); margin-top: 4px; font-size: 12px; }
.zones { margin-top: 4px; font-size: 12px; overflow-wrap: anywhere; }
.prov-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(150px, 1fr)); gap: 10px; }
.prov {
  display: flex; align-items: center; gap: 10px; padding: 9px 11px; text-align: left; cursor: pointer;
  border: 1px solid var(--border); border-radius: 12px; background: var(--surface); color: var(--text); font: inherit;
}
.prov:hover { border-color: var(--border-strong); }
.prov[aria-checked='true'] { border-color: var(--accent); box-shadow: 0 0 0 3px var(--accent-soft); }
.prov-name { font-weight: 700; font-size: 13.5px; }
.prov-note { margin: 0; display: flex; flex-direction: column; gap: 6px; align-items: flex-start; }
.prov-link { display: inline-flex; align-items: center; gap: 4px; font-weight: 600; }
/* Phones: each account is a block: the name (with the credentials under
   it) and the buttons on one line, the check result on the whole width
   below. */
.cred-inline { display: none; }
@media (max-width: 640px) {
  .prov-table thead, .col-cred { display: none; }
  .cred-inline { display: block; }
  .prov-table tr { display: grid; grid-template-columns: minmax(0, 1fr) auto; border-bottom: 1px solid var(--border); }
  .prov-table tbody tr:last-child { border-bottom: 0; }
  .prov-table td { border-bottom: 0; }
  .prov-table .acct-cell { order: 1; }
  .prov-table td.num { order: 2; padding-left: 0; }
  .prov-table .check-cell { order: 3; grid-column: 1 / -1; min-width: 0; max-width: none; padding-top: 0; padding-left: 22px; }
  .prov-table .check-cell:empty { display: none; }
}
</style>
