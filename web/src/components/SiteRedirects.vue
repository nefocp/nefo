<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from './Icon.vue'
import Modal from './Modal.vue'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'

// SiteRedirects is a website's list of redirect rules (Websites → Redirect;
// internal/hosting/webrules.go): an address or everything below it, on any
// of the website's domains or one of them, goes to another address. The
// first rule that matches wins, so the list can be reordered.
const props = defineProps({ site: { type: Object, required: true } })
const emit = defineEmits(['saved'])
const { t } = useI18n()

const MAX = 100
const CODES = [301, 302, 307, 308]

const rules = ref(null)
const error = ref('')
const busy = ref(false)
const form = ref(null) // { index, rule } of the rule being edited (index -1: a new one)
const formError = ref('')

async function load() {
  try {
    rules.value = (await api('GET', `api/sites/${props.site.id}/redirects`)).rules || []
  } catch (e) {
    error.value = errorMessage(e)
  }
}
onMounted(load)

// The website's names a rule can be limited to (no wildcards).
const hosts = computed(() => [props.site.domain, ...(props.site.aliases || [])].filter((h) => h && !h.startsWith('*.')))
const scheme = computed(() => (props.site.ssl ? 'https' : 'http'))
const tryURL = (r) => `${scheme.value}://${r.host || props.site.domain}${r.from}`
const fromText = (r) => (r.prefix && r.from !== '/' ? r.from + '/…' : r.prefix ? '/…' : r.from)
// The target, with "…" where the rest of the path goes (before the query).
const toText = (r) => {
  if (!r.rest) return r.to
  const i = r.to.indexOf('?')
  const [path, query] = i < 0 ? [r.to, ''] : [r.to.slice(0, i), r.to.slice(i)]
  return path + (path.endsWith('/') ? '…' : '/…') + query
}

async function put(list) {
  const res = await api('PUT', `api/sites/${props.site.id}/redirects`, { rules: list })
  rules.value = res.rules || []
  if (res.site) emit('saved', res.site)
}

function open(i) {
  formError.value = ''
  const r = i >= 0 ? rules.value[i] : { from: '', prefix: false, host: '', to: '', code: 301, keep_query: true, rest: false }
  form.value = { index: i, rule: { ...r, from: r.prefix && r.from !== '/' ? r.from + '/' : r.from } }
}

async function submit() {
  formError.value = ''
  busy.value = true
  const f = form.value
  const r = { ...f.rule, from: f.rule.from.trim(), to: f.rule.to.trim(), code: Number(f.rule.code), rest: f.rule.prefix && f.rule.rest }
  const list = [...rules.value]
  if (f.index >= 0) list[f.index] = r
  else list.push(r)
  try {
    await put(list)
    form.value = null
  } catch (e) {
    formError.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

async function change(list) {
  error.value = ''
  busy.value = true
  try {
    await put(list)
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

function move(i, d) {
  const list = [...rules.value]
  ;[list[i], list[i + d]] = [list[i + d], list[i]]
  change(list)
}

function remove(i) {
  const r = rules.value[i]
  if (!window.confirm(t('webrules.redirect_delete_confirm', { from: fromText(r), to: r.to }))) return
  change(rules.value.filter((_, j) => j !== i))
}
</script>

<template>
  <div class="stack">
    <div class="card-head flush-head">
      <h3 class="sub-title flush">{{ t('webrules.redirects_title') }}</h3>
      <button v-if="rules && rules.length < MAX" type="button" class="btn btn-sm" :disabled="busy" @click="open(-1)"><Icon name="plus" :size="14" />{{ t('webrules.redirect_add') }}</button>
    </div>
    <p class="muted small flush">{{ t('webrules.redirects_body') }}</p>
    <p v-if="error" class="alert alert-crit pre-wrap flush" role="alert">{{ error }}</p>
    <p v-if="rules?.length && site.disabled" class="alert alert-warn flush">{{ t('webrules.redirects_suspended') }}</p>
    <p v-else-if="rules?.length && site.redirect_url" class="alert alert-warn flush">{{ t('webrules.redirects_overridden') }}</p>
    <span v-if="!rules && !error" class="skel" style="height: 60px; border-radius: 12px; display: block"></span>

    <ol v-if="rules?.length" class="rules">
      <li v-for="(r, i) in rules" :key="i + r.from + r.host" class="rule">
        <span class="num muted small" aria-hidden="true">{{ i + 1 }}</span>
        <div class="what">
          <div class="line">
            <span class="mono from">{{ fromText(r) }}</span>
            <Icon name="arrowRight" :size="13" class="muted" />
            <span class="mono to">{{ toText(r) }}</span>
          </div>
          <div class="tags">
            <span class="tag tag-info">{{ r.code }}</span>
            <span v-if="r.host" class="tag"><Icon name="globe" :size="11" />{{ r.host }}</span>
            <span v-if="r.prefix" class="tag">{{ r.rest ? t('webrules.tag_rest') : t('webrules.tag_prefix') }}</span>
            <span v-if="!r.keep_query" class="tag">{{ t('webrules.tag_no_query') }}</span>
          </div>
        </div>
        <div class="acts">
          <a class="icon-btn icon-btn-sm" :href="tryURL(r)" target="_blank" rel="noopener noreferrer" :aria-label="t('webrules.redirect_try', { url: tryURL(r) })" :title="t('webrules.redirect_try', { url: tryURL(r) })"><Icon name="external" :size="15" /></a>
          <button type="button" class="icon-btn icon-btn-sm" :aria-label="t('webrules.move_up')" :title="t('webrules.move_up')" :disabled="busy || i === 0" @click="move(i, -1)"><Icon name="up" :size="15" /></button>
          <button type="button" class="icon-btn icon-btn-sm" :aria-label="t('webrules.move_down')" :title="t('webrules.move_down')" :disabled="busy || i === rules.length - 1" @click="move(i, 1)"><Icon name="down" :size="15" /></button>
          <button type="button" class="icon-btn icon-btn-sm" :aria-label="t('webrules.redirect_edit')" :title="t('webrules.redirect_edit')" :disabled="busy" @click="open(i)"><Icon name="edit" :size="15" /></button>
          <button type="button" class="icon-btn icon-btn-sm danger" :aria-label="t('webrules.redirect_delete')" :title="t('webrules.redirect_delete')" :disabled="busy" @click="remove(i)"><Icon name="trash" :size="15" /></button>
        </div>
      </li>
    </ol>
    <p v-else-if="rules" class="muted flush">{{ t('webrules.redirects_none') }}</p>

    <Modal v-if="form" :title="form.index >= 0 ? t('webrules.redirect_edit') : t('webrules.redirect_add')" @close="form = null">
      <form class="stack" @submit.prevent="submit">
        <p v-if="formError" class="alert alert-crit pre-wrap flush" role="alert">{{ formError }}</p>
        <label class="field">
          <span>{{ t('webrules.from') }}</span>
          <input v-model="form.rule.from" class="input mono" placeholder="/old-page" maxlength="200" autocomplete="off" spellcheck="false" required />
          <small class="muted">{{ t('webrules.from_hint') }}</small>
        </label>
        <fieldset class="choice">
          <legend class="sr-only">{{ t('webrules.from') }}</legend>
          <label class="check"><input v-model="form.rule.prefix" type="radio" :value="false" /><span>{{ t('webrules.match_exact') }}</span></label>
          <label class="check"><input v-model="form.rule.prefix" type="radio" :value="true" /><span>{{ t('webrules.match_prefix') }}</span></label>
        </fieldset>
        <label v-if="hosts.length > 1" class="field">
          <span>{{ t('webrules.host') }}</span>
          <select v-model="form.rule.host" class="input">
            <option value="">{{ t('webrules.host_any') }}</option>
            <option v-for="h in hosts" :key="h" :value="h">{{ h }}</option>
          </select>
        </label>
        <label class="field">
          <span>{{ t('webrules.to') }}</span>
          <input v-model="form.rule.to" class="input mono" placeholder="https://example.com/new-page" maxlength="1000" autocomplete="off" spellcheck="false" required />
          <small class="muted">{{ t('webrules.to_hint') }}</small>
        </label>
        <label v-if="form.rule.prefix" class="check"><input v-model="form.rule.rest" type="checkbox" /><span>{{ t('webrules.rest') }}</span></label>
        <label class="field">
          <span>{{ t('webrules.code') }}</span>
          <select v-model.number="form.rule.code" class="input">
            <option v-for="c in CODES" :key="c" :value="c">{{ t('webrules.code_' + c) }}</option>
          </select>
        </label>
        <label class="check"><input v-model="form.rule.keep_query" type="checkbox" /><span>{{ t('webrules.keep_query') }}</span></label>
        <div class="modal-actions">
          <button type="button" class="btn btn-ghost" @click="form = null">{{ t('common.cancel') }}</button>
          <button class="btn btn-primary" :disabled="busy">{{ t('files.save') }}</button>
        </div>
      </form>
    </Modal>
  </div>
</template>

<style scoped>
.flush { margin: 0; }
.flush-head { margin-bottom: 0; }
.rules { list-style: none; margin: 0; padding: 0; border: 1px solid var(--border); border-radius: 12px; }
.rule { display: flex; align-items: center; gap: 10px; padding: 10px 12px; border-top: 1px solid var(--border); flex-wrap: wrap; }
.rule:first-child { border-top: 0; }
.num { width: 20px; text-align: right; flex: none; }
.what { flex: 1 1 260px; min-width: 0; display: flex; flex-direction: column; gap: 5px; }
.line { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; min-width: 0; }
.from { font-weight: 600; word-break: break-all; }
.to { word-break: break-all; color: var(--text-2); }
.tags { display: flex; gap: 4px; flex-wrap: wrap; }
.acts { display: flex; gap: 2px; margin-left: auto; }
fieldset.choice { border: 0; padding: 0; margin: -4px 0 0; display: flex; flex-wrap: wrap; gap: 4px 22px; }
</style>
