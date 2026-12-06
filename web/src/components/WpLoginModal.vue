<script setup>
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'
import Icon from './Icon.vue'
import Modal from './Modal.vue'

// WpLoginModal opens WP Admin in a new tab, signed in as the administrator
// chosen here, with a one-time sign-in that works for a minute
// (wptoolkit/login.go). The token goes to the site in a POST, sent from
// the panel's sign-in page in the new tab: the panel's own pages may only
// send forms to the panel. The new tab gets no link back to this one.
const props = defineProps({
  site: { type: Object, required: true }, // { id, domain, url }
})
const emit = defineEmits(['close'])

const { t } = useI18n()
const admins = ref(null)
const userId = ref(0)
const busy = ref(false)
const error = ref('')
const remembered = `nefo.wp-login.${props.site.id}`

onMounted(async () => {
  try {
    const res = await api('GET', `api/wordpress/${props.site.id}/admins`)
    admins.value = res.admins
    const last = Number(localStorage.getItem(remembered))
    userId.value = res.admins.some((u) => u.id === last) ? last : res.admins[0]?.id || 0
  } catch (e) {
    admins.value = []
    error.value = errorMessage(e)
  }
})

// signinReady waits until the new tab shows the panel's sign-in page.
function signinReady(w) {
  return new Promise((resolve, reject) => {
    const until = Date.now() + 15000
    const tick = () => {
      let ok = false
      try {
        ok = w.document.readyState === 'complete' && w.location.pathname.endsWith('/api/wordpress/signin') && !!w.document.body
      } catch {
        // not there yet
      }
      if (ok) return resolve()
      if (w.closed || Date.now() > until) return reject(new Error('closed'))
      setTimeout(tick, 50)
    }
    tick()
  })
}

async function signIn() {
  error.value = ''
  // Opened at once, while the click still counts: a tab opened after the
  // server's answer would be stopped as a pop-up.
  const w = window.open(`api/wordpress/signin?site=${props.site.id}`, '_blank')
  if (!w) {
    error.value = t('wp.login_blocked')
    return
  }
  try {
    w.opener = null // the WordPress site gets no handle on the panel's tab
  } catch {
    // nothing to undo
  }
  busy.value = true
  try {
    const res = await api('POST', `api/wordpress/${props.site.id}/login`, { user_id: Number(userId.value) })
    localStorage.setItem(remembered, String(userId.value))
    await signinReady(w)
    const d = w.document
    const msg = d.getElementById('msg')
    if (msg) msg.textContent = t('wp.login_opening', { domain: props.site.domain })
    const form = d.createElement('form')
    form.method = 'post'
    form.action = res.url
    form.setAttribute('rel', 'noreferrer')
    const input = d.createElement('input')
    input.type = 'hidden'
    input.name = res.field
    input.value = res.token
    form.appendChild(input)
    d.body.appendChild(form)
    form.submit()
    emit('close')
  } catch (e) {
    try {
      w.close()
    } catch {
      // already closed
    }
    error.value = e?.message === 'closed' ? t('wp.login_tab_closed') : errorMessage(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal :title="t('wp.login_title', { domain: site.domain })" @close="emit('close')">
    <p v-if="error" class="alert alert-crit pre-wrap" role="alert">{{ error }}</p>
    <p v-if="admins === null" class="muted"><span class="spinner" aria-hidden="true"></span> {{ t('wp.loading_admins') }}</p>
    <form v-else class="stack" @submit.prevent="signIn">
      <p v-if="!admins.length && !error" class="alert alert-warn">{{ t('wp.no_admins') }}</p>
      <template v-if="admins.length">
        <label class="field">
          <span>{{ t('wp.admin_user') }}</span>
          <select v-model="userId" class="input" required>
            <option v-for="u in admins" :key="u.id" :value="u.id">{{ u.login }}{{ u.email ? ` (${u.email})` : '' }}</option>
          </select>
        </label>
        <p class="muted small">{{ t('wp.login_body') }}</p>
      </template>
      <div class="modal-actions wp-login-actions">
        <a class="btn btn-ghost" :href="`${site.url}/wp-login.php`" target="_blank" rel="noopener noreferrer"><Icon name="external" />{{ t('wp.login_page') }}</a>
        <span class="gap"></span>
        <button type="button" class="btn btn-ghost" @click="emit('close')">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" :disabled="busy || !admins.length"><Icon name="wordpress" />{{ t('wp.login_go') }}</button>
      </div>
    </form>
  </Modal>
</template>

<style scoped>
.wp-login-actions { flex-wrap: wrap; }
.gap { flex: 1; }
</style>
