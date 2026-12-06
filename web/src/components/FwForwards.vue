<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from './Icon.vue'
import Modal from './Modal.vue'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'

// FwForwards is port forwarding through ufw (internal/security/forward.go):
// a port of this server passes its connections on to another port of this
// server or of another host. The server names the risks of a new forward
// (a database port, a port the firewall limits, another host) and adds it
// only once they are confirmed.
const { t } = useI18n()

const info = ref(null)
const error = ref('')
const notice = ref('')
const show = ref(false)
const form = ref(null)
const formError = ref('')
const warnings = ref([])
const service = ref('')
const busy = ref(false)

const blank = () => ({ proto: 'tcp', port: '', where: 'local', to_addr: '', to_port: '', comment: '' })

async function load() {
  try {
    info.value = await api('GET', 'api/security/forwards')
  } catch (e) {
    error.value = errorMessage(e)
  }
}
onMounted(load)

function open() {
  error.value = ''
  notice.value = ''
  formError.value = ''
  warnings.value = []
  form.value = blank()
  show.value = true
}

async function submit(confirm) {
  formError.value = ''
  busy.value = true
  const f = form.value
  try {
    const res = await api('POST', 'api/security/forwards', {
      proto: f.proto,
      port: Number(f.port),
      to_addr: f.where === 'remote' ? f.to_addr.trim() : '',
      to_port: Number(f.to_port),
      comment: f.comment,
      confirm,
    })
    if (!res.added) {
      warnings.value = res.warnings || []
      service.value = res.service || ''
      return
    }
    show.value = false
    notice.value = t('fwd.added')
    await load()
  } catch (e) {
    formError.value = errorMessage(e)
    warnings.value = []
  } finally {
    busy.value = false
  }
}

async function remove(f) {
  if (!window.confirm(t('fwd.delete_confirm', { rule: ruleText(f) }))) return
  error.value = ''
  notice.value = ''
  try {
    await api('DELETE', `api/security/forwards/${f.id}`)
    notice.value = t('fwd.removed')
    await load()
  } catch (e) {
    error.value = errorMessage(e)
  }
}

const target = (f) => (f.to_addr ? `${f.to_addr}:${f.to_port}` : `${t('fwd.this_server')} :${f.to_port}`)
const ruleText = (f) => `${f.port}/${f.proto} → ${target(f)}`
const warnText = (w) => t(`fwd.warn_${w}`, { port: form.value?.to_port, service: service.value })
const list = computed(() => info.value?.forwards || [])
// Any change to the form asks the server again.
const dirty = () => (warnings.value = [])
</script>

<template>
  <section class="panel">
    <div class="panel-head">
      <h2 class="panel-title"><Icon name="swap" :size="17" />{{ t('fwd.title') }}</h2>
      <button v-if="info?.ufw_installed" type="button" class="btn btn-sm" @click="open"><Icon name="plus" :size="14" />{{ t('fwd.add') }}</button>
    </div>
    <div class="panel-body stack">
      <p class="muted small flush">{{ t('fwd.body') }}</p>
      <p v-if="error" class="alert alert-crit pre-wrap flush" role="alert">{{ error }}</p>
      <p v-if="notice" class="alert alert-ok flush" role="status">{{ notice }}</p>
      <span v-if="!info && !error" class="skel" style="height: 90px; border-radius: 12px; display: block"></span>
      <template v-if="info">
        <p v-if="!info.ufw_installed" class="alert alert-warn flush">{{ t('firewall.no_ufw') }}</p>
        <template v-else>
          <p v-if="!info.ufw_active && list.length" class="alert alert-warn flush">{{ t('fwd.ufw_off') }}</p>
          <p v-else-if="list.length && !info.loaded" class="alert alert-warn flush">{{ t('fwd.not_loaded') }}</p>
        </template>
      </template>
    </div>
    <div v-if="info?.ufw_installed" class="table-wrap">
      <table class="table">
        <thead>
          <tr>
            <th>{{ t('fwd.col_port') }}</th>
            <th>{{ t('fwd.col_target') }}</th>
            <th>{{ t('firewall.comment') }}</th>
            <th class="actions"><span class="sr-only">{{ t('databases.actions') }}</span></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="f in list" :key="f.id">
            <td><span class="pill mono">{{ f.port }}/{{ f.proto }}</span></td>
            <td><Icon name="arrowRight" :size="13" class="muted" /> <span class="mono small">{{ target(f) }}</span></td>
            <td class="small">{{ f.comment || '—' }}</td>
            <td class="actions">
              <button type="button" class="icon-btn icon-btn-sm danger" :aria-label="t('fwd.remove', { rule: ruleText(f) })" :title="t('fwd.remove', { rule: ruleText(f) })" @click="remove(f)"><Icon name="trash" :size="15" /></button>
            </td>
          </tr>
          <tr v-if="!list.length"><td colspan="4" class="muted">{{ t('fwd.none') }}</td></tr>
        </tbody>
      </table>
    </div>
    <p v-if="info?.ufw_installed" class="muted small notes">{{ t('fwd.notes') }}</p>

    <Modal v-if="show" :title="t('fwd.add')" @close="show = false">
      <form class="stack" @submit.prevent="submit(warnings.length > 0)" @input="dirty" @change="dirty">
        <p v-if="formError" class="alert alert-crit pre-wrap flush" role="alert">{{ formError }}</p>
        <div class="row">
          <label class="field grow">
            <span>{{ t('fwd.port') }}</span>
            <input v-model="form.port" class="input mono" type="number" min="1" max="65535" placeholder="2222" required />
          </label>
          <label class="field grow">
            <span>{{ t('procs.col_proto') }}</span>
            <select v-model="form.proto" class="input">
              <option value="tcp">TCP</option>
              <option value="udp">UDP</option>
            </select>
          </label>
        </div>
        <fieldset class="where">
          <legend>{{ t('fwd.target') }}</legend>
          <label class="check"><input v-model="form.where" type="radio" value="local" /><span>{{ t('fwd.target_local') }}</span></label>
          <label class="check"><input v-model="form.where" type="radio" value="remote" /><span>{{ t('fwd.target_remote') }}</span></label>
        </fieldset>
        <div class="row">
          <label v-if="form.where === 'remote'" class="field grow">
            <span>{{ t('fwd.to_addr') }}</span>
            <input v-model="form.to_addr" class="input mono" placeholder="10.0.0.5" autocomplete="off" required />
          </label>
          <label class="field grow">
            <span>{{ t('fwd.to_port') }}</span>
            <input v-model="form.to_port" class="input mono" type="number" min="1" max="65535" placeholder="22" required />
          </label>
        </div>
        <label class="field">
          <span>{{ t('firewall.comment') }}</span>
          <input v-model="form.comment" class="input" maxlength="60" />
        </label>
        <div v-if="warnings.length" class="alert alert-warn flush" role="alert">
          <strong>{{ t('fwd.warn_title') }}</strong>
          <ul class="warns">
            <li v-for="w in warnings" :key="w">{{ warnText(w) }}</li>
          </ul>
        </div>
        <div class="modal-actions">
          <button type="button" class="btn btn-ghost" @click="show = false">{{ t('common.cancel') }}</button>
          <button class="btn" :class="warnings.length ? 'btn-danger' : 'btn-primary'" :disabled="busy">{{ warnings.length ? t('fwd.add_anyway') : t('firewall.add') }}</button>
        </div>
      </form>
    </Modal>
  </section>
</template>

<style scoped>
.flush { margin: 0; }
.grow { flex: 1; min-width: 140px; }
fieldset.where { border: 0; padding: 0; margin: 0; display: flex; flex-wrap: wrap; gap: 8px 22px; }
fieldset.where legend { width: 100%; font-size: 13px; font-weight: 600; color: var(--text-2); margin-bottom: 6px; padding: 0; }
.warns { margin: 6px 0 0; padding-left: 18px; }
.notes { margin: 0; padding: 10px 18px 14px; }
</style>
