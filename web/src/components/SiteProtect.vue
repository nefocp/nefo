<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from './Icon.vue'
import Modal from './Modal.vue'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'

// SiteProtect is a website's password-protected folders (Websites → Block
// access; internal/hosting/webrules.go): each folder has its users, and PHP
// inside it asks for the password too. The panel shows user names only;
// a user saved without a password keeps the one it has.
const props = defineProps({ site: { type: Object, required: true }, server: { type: String, default: 'nginx' } })
const emit = defineEmits(['saved'])
const { t } = useI18n()

const MAX_PATHS = 20
const MAX_USERS = 20
const WP_ADMIN = '/wp-admin'
const WP_AJAX = '/wp-admin/admin-ajax.php'

const paths = ref(null)
const error = ref('')
const busy = ref(false)
const form = ref(null) // the folder being edited
const formError = ref('')

async function load() {
  try {
    paths.value = (await api('GET', `api/sites/${props.site.id}/protect`)).paths || []
  } catch (e) {
    error.value = errorMessage(e)
  }
}
onMounted(load)

// The folders as the API saves them: users keep their passwords.
const asInput = (p) => ({ id: p.id, path: p.path, except: p.except || [], users: p.users.map((name) => ({ name, password: '' })) })
const shown = (p) => (p === '/' ? p : p + '/')
// A text cut after each slash: on a phone, a long path wraps there, never
// inside a part (.open-part) unless the part alone is wider than the column.
const atSlashes = (s) => s.split('/').map((x, i, a) => (i < a.length - 1 ? x + '/' : x))
const norm = (p) => {
  const v = (p || '').trim()
  return v.length > 1 ? v.replace(/\/+$/, '') : v
}

function open(p) {
  formError.value = ''
  const except = p ? p.except || [] : []
  form.value = {
    id: p?.id || '',
    path: p ? shown(p.path) : '',
    // WordPress calls admin-ajax.php from public pages: new /wp-admin folders keep it open.
    wpAjax: p ? except.includes(WP_AJAX) : true,
    except: except.filter((e) => e !== WP_AJAX).join('\n'),
    users: p ? p.users.map((name) => ({ name, password: '', known: true })) : [{ name: 'admin', password: '', known: false }],
  }
}

const isWpAdmin = computed(() => norm(form.value?.path) === WP_ADMIN)
const suggestions = computed(() => {
  const out = ['/']
  if (props.site.app === 'wordpress') out.push(WP_ADMIN + '/')
  return out.filter((x) => !(paths.value || []).some((p) => p.path === norm(x)))
})

function addUser() {
  if (form.value.users.length < MAX_USERS) form.value.users.push({ name: '', password: '', known: false })
}

async function put(list) {
  const res = await api('PUT', `api/sites/${props.site.id}/protect`, { paths: list })
  paths.value = res.paths || []
  if (res.site) emit('saved', res.site)
}

async function submit() {
  formError.value = ''
  busy.value = true
  const f = form.value
  const except = f.except.split(/[\s,]+/).filter(Boolean)
  if (isWpAdmin.value && f.wpAjax) except.push(WP_AJAX)
  const folder = { id: f.id, path: f.path.trim(), except, users: f.users.map((u) => ({ name: u.name.trim(), password: u.password })) }
  const list = (paths.value || []).filter((p) => !f.id || p.id !== f.id).map(asInput)
  try {
    await put([...list, folder])
    form.value = null
  } catch (e) {
    formError.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

async function remove(p) {
  if (!window.confirm(t('webrules.protect_delete_confirm', { path: shown(p.path) }))) return
  error.value = ''
  busy.value = true
  try {
    await put(paths.value.filter((x) => x.id !== p.id).map(asInput))
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="stack">
    <div class="card-head flush-head">
      <h3 class="sub-title flush">{{ t('drawer.block_password') }}</h3>
      <button v-if="paths && paths.length < MAX_PATHS" type="button" class="btn btn-sm" :disabled="busy" @click="open(null)"><Icon name="plus" :size="14" />{{ t('webrules.protect_add') }}</button>
    </div>
    <p class="muted small flush">{{ t('webrules.protect_body') }}</p>
    <p v-if="error" class="alert alert-crit pre-wrap flush" role="alert">{{ error }}</p>
    <span v-if="!paths && !error" class="skel" style="height: 60px; border-radius: 12px; display: block"></span>
    <div v-if="paths" class="table-wrap">
      <table class="table">
        <thead>
          <tr>
            <th>{{ t('webrules.col_folder') }}</th>
            <th>{{ t('webrules.col_users') }}</th>
            <th class="actions"><span class="sr-only">{{ t('databases.actions') }}</span></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="p in paths" :key="p.id">
            <td>
              <span class="pill mono"><Icon name="lock" :size="12" />{{ shown(p.path) }}</span>
              <span v-if="p.path === '/'" class="muted small"> {{ t('webrules.whole_site') }}</span>
              <div v-if="p.except.length" class="muted small open-list"><template v-for="(part, k) in atSlashes(t('webrules.except_list', { paths: p.except.join(', ') }))" :key="k"><span class="open-part">{{ part }}</span><wbr /></template></div>
            </td>
            <td>
              <span class="users"><span v-for="u in p.users" :key="u" class="tag"><Icon name="user" :size="11" />{{ u }}</span></span>
            </td>
            <td class="actions nowrap">
              <button type="button" class="icon-btn icon-btn-sm" :aria-label="t('webrules.protect_edit', { path: shown(p.path) })" :title="t('webrules.protect_edit', { path: shown(p.path) })" :disabled="busy" @click="open(p)"><Icon name="edit" :size="15" /></button>
              <button type="button" class="icon-btn icon-btn-sm danger" :aria-label="t('webrules.protect_delete', { path: shown(p.path) })" :title="t('webrules.protect_delete', { path: shown(p.path) })" :disabled="busy" @click="remove(p)"><Icon name="trash" :size="15" /></button>
            </td>
          </tr>
          <tr v-if="!paths.length"><td colspan="3" class="muted">{{ t('webrules.protect_none') }}</td></tr>
        </tbody>
      </table>
    </div>
    <p v-if="server === 'openlitespeed'" class="muted small flush">{{ t('webrules.protect_ols') }}</p>

    <Modal v-if="form" :title="form.id ? t('webrules.protect_edit', { path: shown(norm(form.path) || '/') }) : t('webrules.protect_add')" @close="form = null">
      <form class="stack" @submit.prevent="submit">
        <p v-if="formError" class="alert alert-crit pre-wrap flush" role="alert">{{ formError }}</p>
        <label class="field">
          <span>{{ t('webrules.folder') }}</span>
          <input v-model="form.path" class="input mono" placeholder="/admin/" maxlength="200" autocomplete="off" spellcheck="false" required />
          <small class="muted">{{ t('webrules.folder_hint') }}</small>
        </label>
        <div v-if="!form.id && suggestions.length" class="row suggest">
          <button v-for="x in suggestions" :key="x" type="button" class="btn btn-sm btn-ghost" @click="form.path = x">
            <span class="mono">{{ x }}</span><span v-if="x === '/'" class="muted">{{ t('webrules.whole_site') }}</span>
          </button>
        </div>
        <label v-if="isWpAdmin" class="check"><input v-model="form.wpAjax" type="checkbox" /><span>{{ t('webrules.wp_ajax') }}</span></label>
        <details class="more" :open="!!form.except">
          <summary>{{ t('webrules.except') }}</summary>
          <label class="field">
            <span class="sr-only">{{ t('webrules.except') }}</span>
            <textarea v-model="form.except" class="input mono" rows="2" :placeholder="(norm(form.path) === '/' ? '' : norm(form.path)) + '/public.php'" spellcheck="false"></textarea>
            <small class="muted">{{ t('webrules.except_hint') }}</small>
          </label>
        </details>

        <fieldset class="users-box">
          <legend>{{ t('webrules.col_users') }}</legend>
          <div v-for="(u, i) in form.users" :key="i" class="user-row">
            <label class="field grow">
              <span :class="{ 'sr-only': i > 0 }">{{ t('access.user') }}</span>
              <input v-model="u.name" class="input" maxlength="64" autocomplete="off" spellcheck="false" :readonly="u.known" :aria-label="t('access.user')" required />
            </label>
            <label class="field grow">
              <span :class="{ 'sr-only': i > 0 }">{{ t('access.password') }}</span>
              <input
                v-model="u.password"
                class="input"
                type="password"
                autocomplete="new-password"
                minlength="8"
                maxlength="72"
                :placeholder="u.known ? t('webrules.password_keep') : t('webrules.password_new')"
                :aria-label="t('access.password')"
                :required="!u.known"
              />
            </label>
            <button type="button" class="icon-btn icon-btn-sm danger" :aria-label="t('webrules.user_remove', { name: u.name || '…' })" :title="t('webrules.user_remove', { name: u.name || '…' })" :disabled="form.users.length === 1" @click="form.users.splice(i, 1)"><Icon name="trash" :size="15" /></button>
          </div>
          <div class="row">
            <button v-if="form.users.length < MAX_USERS" type="button" class="btn btn-sm btn-ghost" @click="addUser"><Icon name="plus" :size="14" />{{ t('webrules.user_add') }}</button>
            <small v-if="form.users.some((u) => u.known)" class="muted">{{ t('webrules.password_keep_hint') }}</small>
          </div>
        </fieldset>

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
.table thead th { border-top: 1px solid var(--border); }
.users { display: inline-flex; flex-wrap: wrap; gap: 4px; }
.open-list { margin-top: 4px; overflow-wrap: anywhere; }
.open-list .open-part { display: inline-block; max-width: 100%; }
.suggest { gap: 6px; margin-top: -6px; }
.users-box { border: 0; padding: 0; margin: 0; display: flex; flex-direction: column; gap: 8px; min-width: 0; }
.users-box legend { font-size: 13px; font-weight: 600; color: var(--text-2); margin-bottom: 6px; padding: 0; }
.user-row { display: flex; align-items: flex-end; gap: 10px; flex-wrap: wrap; }
.user-row .grow { min-width: 130px; }
.user-row .icon-btn { margin-bottom: 4px; }
.more summary { cursor: pointer; font-size: 13px; font-weight: 600; color: var(--text-2); }
.more .field { margin-top: 8px; }
</style>
