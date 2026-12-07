<script setup>
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'
import { formatDateTime } from '../format.js'
import Modal from './Modal.vue'
import RowActions from './RowActions.vue'
import Icon from './Icon.vue'

// DockerRegistries keeps the credentials of private registries. The
// password or token is never shown back: the list has its last
// characters, and the edit form leaves it empty to keep it. "Test" signs
// in with the form's credentials (or the saved ones) and keeps nothing.
const { t, locale } = useI18n()

const data = ref(null) // { registries, max }
const error = ref('')
const notice = ref('')
const editing = ref(null) // { id, host, username, secret, savedHost }
const formError = ref('')
const formOk = ref('')
const saving = ref(false)
const testing = ref(0) // the id under test, or -1 for the form

async function load() {
  try {
    data.value = await api('GET', 'api/docker/registries')
    error.value = ''
  } catch (e) {
    error.value = errorMessage(e)
  }
}

function add() {
  formError.value = ''
  formOk.value = ''
  editing.value = { id: 0, host: '', username: '', secret: '', savedHost: '' }
}

function edit(r) {
  formError.value = ''
  formOk.value = ''
  editing.value = { id: r.id, host: r.host, username: r.username, secret: '', savedHost: r.host }
}

async function save() {
  formError.value = ''
  formOk.value = ''
  saving.value = true
  const f = editing.value
  const body = { host: f.host.trim(), username: f.username.trim(), secret: f.secret }
  try {
    if (f.id) await api('PUT', `api/docker/registries/${f.id}`, body)
    else await api('POST', 'api/docker/registries', body)
    notice.value = t('docker.reg_saved', { host: body.host })
    editing.value = null
    await load()
  } catch (e) {
    formError.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

// testForm signs in with what the form holds; a saved registry's secret is
// used when the field is empty.
async function testForm() {
  formError.value = ''
  formOk.value = ''
  testing.value = -1
  const f = editing.value
  try {
    const res = await api('POST', 'api/docker/registries/test', { id: f.id, host: f.host.trim(), username: f.username.trim(), secret: f.secret })
    formOk.value = t('docker.reg_test_ok', { host: res.host })
  } catch (e) {
    formError.value = errorMessage(e)
  } finally {
    testing.value = 0
  }
}

async function test(r) {
  error.value = ''
  notice.value = ''
  testing.value = r.id
  try {
    const res = await api('POST', 'api/docker/registries/test', { id: r.id })
    notice.value = t('docker.reg_test_ok', { host: res.host })
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    testing.value = 0
  }
}

async function remove(r) {
  error.value = ''
  notice.value = ''
  if (!window.confirm(t('docker.reg_delete_confirm', { host: r.host }))) return
  try {
    await api('DELETE', `api/docker/registries/${r.id}`)
    await load()
  } catch (e) {
    error.value = errorMessage(e)
  }
}

onMounted(load)
defineExpose({ add })
</script>

<template>
  <div>
    <p v-if="error" class="alert alert-crit pre-wrap" role="alert">{{ error }}</p>
    <p v-if="notice" class="alert alert-ok" role="status">{{ notice }}</p>
    <section class="card">
      <div class="card-head">
        <h2>{{ t('docker.reg_title') }}</h2>
        <span v-if="data?.registries.length" class="muted small">{{ t('docker.reg_count', { n: data.registries.length, max: data.max }) }}</span>
      </div>
      <p class="muted small">{{ t('docker.reg_intro') }}</p>
      <p class="muted small">{{ t('docker.reg_how') }}</p>
      <span v-if="!data && !error" class="skel" style="height: 120px; border-radius: 12px"></span>
      <div v-else-if="data && !data.registries.length" class="empty">
        <div class="empty-icon"><Icon name="key" :size="26" /></div>
        <p class="empty-lead">{{ t('docker.reg_none') }}</p>
        <button class="btn btn-primary" @click="add"><Icon name="plus" />{{ t('docker.reg_add') }}</button>
      </div>
      <div v-else-if="data" class="table-wrap">
        <table class="table">
          <thead>
            <tr>
              <th>{{ t('docker.reg_col_host') }}</th>
              <th>{{ t('docker.reg_user') }}</th>
              <th>{{ t('docker.reg_secret') }}</th>
              <th>{{ t('docker.reg_col_added') }}</th>
              <th class="actions"><span class="sr-only">{{ t('databases.actions') }}</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in data.registries" :key="r.id">
              <td>
                <strong class="mono">{{ r.host }}</strong>
                <div v-if="r.host === 'docker.io'" class="muted small">Docker Hub</div>
              </td>
              <td class="mono small">{{ r.username }}</td>
              <td class="mono small">{{ r.secret }}</td>
              <td class="nowrap small">{{ formatDateTime(r.created, locale) }}</td>
              <td class="actions">
                <RowActions :actions="[
                  { label: testing === r.id ? t('docker.reg_testing') : t('docker.reg_test'), icon: 'check', inline: true, disabled: testing !== 0, onClick: () => test(r) },
                  { label: t('docker.reg_edit'), icon: 'edit', onClick: () => edit(r) },
                  { label: t('websites.delete'), icon: 'trash', danger: true, onClick: () => remove(r) },
                ]" />
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <Modal v-if="editing" :title="editing.id ? t('docker.reg_edit_title', { host: editing.savedHost }) : t('docker.reg_add_title')" @close="editing = null">
      <form class="stack" autocomplete="off" @submit.prevent="save">
        <label class="field">
          <span>{{ t('docker.reg_host') }}</span>
          <input v-model="editing.host" class="input mono" placeholder="ghcr.io" required maxlength="255" autocomplete="off" spellcheck="false" />
          <small class="muted">{{ t('docker.reg_host_hint') }}</small>
        </label>
        <label class="field">
          <span>{{ t('docker.reg_user') }}</span>
          <input v-model="editing.username" class="input mono" required maxlength="255" autocomplete="off" spellcheck="false" />
        </label>
        <label class="field">
          <span>{{ t('docker.reg_secret') }}</span>
          <input
            v-model="editing.secret"
            class="input mono"
            type="password"
            :required="!editing.id || editing.host.trim().toLowerCase() !== editing.savedHost"
            :placeholder="editing.id ? t('docker.reg_secret_keep') : ''"
            maxlength="8192"
            autocomplete="new-password"
          />
          <small v-if="editing.id && editing.host.trim().toLowerCase() !== editing.savedHost" class="muted">{{ t('docker.reg_secret_again') }}</small>
        </label>
        <p v-if="formOk" class="alert alert-ok" role="status">{{ formOk }}</p>
        <p v-if="formError" class="alert alert-crit pre-wrap" role="alert">{{ formError }}</p>
        <div class="modal-actions">
          <button type="button" class="btn" :disabled="testing !== 0 || !editing.host.trim() || !editing.username.trim()" @click="testForm">
            <Icon name="check" />{{ testing === -1 ? t('docker.reg_testing') : t('docker.reg_test') }}
          </button>
          <span class="toolbar-gap"></span>
          <button type="button" class="btn btn-ghost" @click="editing = null">{{ t('common.cancel') }}</button>
          <button class="btn btn-primary" :disabled="saving">{{ t('docker.reg_save') }}</button>
        </div>
      </form>
    </Modal>
  </div>
</template>

<style scoped>
.modal-actions .toolbar-gap { flex: 1; }
</style>
