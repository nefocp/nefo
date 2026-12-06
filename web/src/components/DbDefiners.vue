<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Modal from './Modal.vue'
import Icon from './Icon.vue'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'

// DbDefiners lists the stored programs and views of the panel's databases
// that run as an account outside their database (the security check links
// here), and starts the job that makes them run as their database's import
// account. Those the panel leaves alone say why.
const emit = defineEmits(['close', 'started'])
const { t, te } = useI18n()

const objects = ref(null)
const error = ref('')
const busy = ref(false)

const fixable = computed(() => (objects.value || []).filter((o) => !o.manual))

onMounted(async () => {
  try {
    objects.value = (await api('GET', 'api/db/definers')).objects || []
  } catch (e) {
    error.value = errorMessage(e)
  }
})

async function fix() {
  error.value = ''
  busy.value = true
  try {
    const res = await api('POST', 'api/db/definers/fix', {})
    emit('started', res.job ?? res)
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

const kind = (k) => (te('databases.definer_kind.' + k) ? t('databases.definer_kind.' + k) : k)
const action = (o) => (o.manual ? t('databases.definers_manual.' + o.manual) : t('databases.definers_changed'))
</script>

<template>
  <Modal wide :title="t('databases.definers_title')" @close="emit('close')">
    <p v-if="error" class="alert alert-crit pre-wrap" role="alert">{{ error }}</p>
    <div v-if="objects === null && !error" class="skel" style="height: 120px; border-radius: 12px"></div>
    <template v-else-if="objects">
      <p v-if="!objects.length" class="alert alert-ok" role="status">{{ t('databases.definers_none') }}</p>
      <template v-else>
        <p>{{ t('databases.definers_intro') }}</p>
        <div class="table-wrap def-wrap">
          <table class="table def-table">
            <thead>
              <tr>
                <th>{{ t('databases.col_name') }}</th>
                <th>{{ t('databases.definers_col_object') }}</th>
                <th>{{ t('databases.definers_col_definer') }}</th>
                <th>{{ t('databases.definers_col_action') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="o in objects" :key="o.db + '/' + o.kind + '/' + o.name">
                <td class="mono def-db" :data-label="t('databases.col_name')">{{ o.db }}</td>
                <td class="def-obj"><span class="muted">{{ kind(o.kind) }}</span> <span class="mono">{{ o.name }}</span><span v-if="o.table" class="muted small"> ({{ o.table }})</span></td>
                <td class="mono def-definer" :data-label="t('databases.definers_col_definer')">{{ o.definer }}</td>
                <td class="def-act"><span class="status-pill" :class="o.manual ? 'warn' : 'ok'">{{ action(o) }}</span></td>
              </tr>
            </tbody>
          </table>
        </div>
        <p class="muted small">{{ t('databases.definers_fix_note') }}</p>
      </template>
    </template>
    <div class="modal-actions">
      <button type="button" class="btn btn-ghost" @click="emit('close')">{{ t('common.close') }}</button>
      <button v-if="fixable.length" type="button" class="btn btn-primary" :disabled="busy" @click="fix">
        <Icon name="shieldCheck" :size="15" />{{ t('databases.definers_fix', { n: fixable.length }, fixable.length) }}
      </button>
    </div>
  </Modal>
</template>

<style scoped>
/* The table reaches the dialog's edges, not past them (a sideways scroll). */
.def-wrap { margin: 0 -20px; }
/* Names can be long (64 characters, user@host): they wrap instead of
   widening the dialog. */
.def-table td { overflow-wrap: anywhere; }
.def-table .def-act { overflow-wrap: normal; }
.def-table .status-pill { white-space: normal; padding-top: 3px; padding-bottom: 3px; }
/* Phones: one card per object, the database and the account labelled. */
@media (max-width: 640px) {
  .def-wrap { margin: 0 -16px; }
  .def-table thead { display: none; }
  .def-table tbody tr { display: grid; grid-template-columns: minmax(0, 1fr); gap: 4px; padding: 12px 16px; border-bottom: 1px solid var(--border); }
  .def-table.table tbody td { padding: 0; border: 0; }
  .def-table .def-db::before, .def-table .def-definer::before { content: attr(data-label) ': '; color: var(--muted); font-family: var(--font); }
  .def-table .def-act { margin-top: 2px; }
}
</style>
