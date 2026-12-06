<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from './Icon.vue'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'
import { toast } from '../toast.js'

// SitePHPSlow is part of a website's PHP tab: PHP-FPM's slow log (the stack
// trace of requests slower than a threshold, shown on the Logs tab) and the
// hard time limit of a request (request_terminate_timeout). Both are off
// until turned on.
const props = defineProps({ site: { type: Object, required: true } })
const emit = defineEmits(['logs'])
const { t } = useI18n()

const state = ref(null)
const slowOn = ref(false)
const slow = ref(5)
const limitOn = ref(false)
const limit = ref(300)
const error = ref('')
const busy = ref(false)

function fill(res) {
  state.value = res
  slowOn.value = res.slowlog > 0
  slow.value = res.slowlog || 5
  limitOn.value = res.terminate > 0
  limit.value = res.terminate || Math.max(res.min_terminate, (res.max_execution_time || 300) * 2)
}

async function load() {
  try {
    fill(await api('GET', `api/sites/${props.site.id}/php-slowlog`))
    error.value = ''
  } catch (e) {
    error.value = errorMessage(e)
  }
}

const changed = computed(() => {
  const s = state.value
  if (!s) return false
  return (slowOn.value ? Number(slow.value) : 0) !== s.slowlog || (limitOn.value ? Number(limit.value) : 0) !== s.terminate
})

async function save() {
  error.value = ''
  busy.value = true
  try {
    fill(await api('PUT', `api/sites/${props.site.id}/php-slowlog`, {
      slowlog: slowOn.value ? Number(slow.value) : 0,
      terminate: limitOn.value ? Number(limit.value) : 0,
    }))
    toast(t('php.saved'))
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

onMounted(load)
</script>

<template>
  <form v-if="state" class="php-slow stack" @submit.prevent="save">
    <h3 class="php-slow-title"><Icon name="clock" :size="16" />{{ t('php.slow.title') }}</h3>
    <p v-if="error" class="alert alert-crit pre-wrap" role="alert">{{ error }}</p>
    <p class="muted small">{{ t('php.slow.intro') }}</p>
    <div class="slow-row">
      <label class="check"><input v-model="slowOn" type="checkbox" /><span>{{ t('php.slow.enable') }}</span></label>
      <span v-if="slowOn" class="row slow-num">
        <label class="small" for="php-slow-s">{{ t('php.slow.threshold') }}</label>
        <input id="php-slow-s" v-model="slow" class="input input-sm" type="number" :min="state.min_slowlog" :max="state.max_slowlog" required />
        <span class="small muted">{{ t('php.slow.seconds') }}</span>
      </span>
    </div>
    <p v-if="slowOn && state.slowlog" class="small">
      <button type="button" class="btn btn-sm btn-ghost" @click="emit('logs')"><Icon name="logs" :size="14" />{{ t('php.slow.view') }}</button>
    </p>
    <div class="slow-row">
      <label class="check"><input v-model="limitOn" type="checkbox" /><span>{{ t('php.slow.terminate') }}</span></label>
      <span v-if="limitOn" class="row slow-num">
        <input id="php-slow-t" v-model="limit" class="input input-sm" type="number" :min="state.min_terminate" :max="state.max_terminate" required :aria-label="t('php.slow.terminate')" />
        <span class="small muted">{{ t('php.slow.seconds') }}</span>
      </span>
    </div>
    <small class="muted">{{ t('php.slow.terminate_hint', { s: state.max_execution_time }) }}</small>
    <div class="modal-actions">
      <button class="btn btn-primary" :disabled="busy || !changed">{{ t('files.save') }}</button>
    </div>
  </form>
  <p v-else-if="error" class="alert alert-crit pre-wrap" role="alert">{{ error }}</p>
</template>

<style scoped>
.php-slow { margin-top: 18px; padding-top: 16px; border-top: 1px solid var(--border); }
.php-slow-title { display: flex; align-items: center; gap: 8px; margin: 0; font-size: 14px; }
.php-slow-title .icon { color: var(--accent); }
.slow-row { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; }
.slow-num { align-items: center; gap: 6px; }
.slow-num .input { width: 6em; }
</style>
