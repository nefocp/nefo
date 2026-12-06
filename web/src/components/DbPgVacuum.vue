<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from './Icon.vue'
import Modal from './Modal.vue'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'
import { formatBytesL, formatNumber, formatDateTime } from '../format.js'
import { list } from '../data.js'

// DbPgVacuum shows the tables of a PostgreSQL database (size, rows, dead
// rows, last vacuum) and runs VACUUM (ANALYZE) or VACUUM FULL on all of
// them as a job, emitted as "started".
const props = defineProps({ db: { type: Object, required: true } })
const emit = defineEmits(['close', 'started'])
const { t, locale } = useI18n()

const tables = ref([])
const loading = ref(true)
const error = ref('')
const busy = ref(false)
const askFull = ref(false)

async function load() {
  loading.value = true
  try {
    tables.value = list((await api('GET', `api/postgres/databases/${props.db.id}/tables`)).tables)
    error.value = ''
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}

const dead = computed(() => tables.value.reduce((a, x) => a + (x.dead_rows || 0), 0))

async function run(full) {
  askFull.value = false
  error.value = ''
  busy.value = true
  try {
    const res = await api('POST', `api/postgres/databases/${props.db.id}/vacuum`, { full })
    emit('started', res.job)
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

const name = (x) => (x.schema === 'public' ? x.name : `${x.schema}.${x.name}`)
onMounted(load)
</script>

<template>
  <Modal wide :title="t('postgres.vacuum.title', { name: db.name })" @close="emit('close')">
    <p v-if="error" class="alert alert-crit pre-wrap" role="alert">{{ error }}</p>
    <p class="muted small">{{ t('postgres.vacuum.intro') }}</p>

    <div v-if="loading" class="skel" style="height: 160px; border-radius: 10px"></div>
    <p v-else-if="!tables.length" class="muted">{{ t('postgres.vacuum.empty') }}</p>
    <div v-else class="table-wrap tables-list">
      <table class="table">
        <thead>
          <tr>
            <th>{{ t('postgres.vacuum.col_table') }}</th>
            <th class="num">{{ t('postgres.vacuum.col_size') }}</th>
            <th class="num">{{ t('postgres.vacuum.col_live') }}</th>
            <th class="num">{{ t('postgres.vacuum.col_dead') }}</th>
            <th>{{ t('postgres.vacuum.col_last') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="x in tables" :key="x.schema + '.' + x.name">
            <td class="mono">{{ name(x) }}</td>
            <td class="num nowrap">{{ formatBytesL(x.size, locale) }}</td>
            <td class="num">{{ formatNumber(x.live_rows, locale) }}</td>
            <td class="num" :class="{ 'text-warn': x.dead_rows > x.live_rows / 5 && x.dead_rows > 1000 }">{{ formatNumber(x.dead_rows, locale) }}</td>
            <td class="nowrap muted">{{ x.last_vacuum ? formatDateTime(x.last_vacuum, locale) : t('postgres.vacuum.never') }}</td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-if="tables.length" class="ops">
      <button type="button" class="btn btn-primary btn-sm" :disabled="busy" @click="run(false)"><Icon name="zap" :size="14" />{{ t('postgres.vacuum.run') }}</button>
      <button type="button" class="btn btn-sm" :disabled="busy" @click="askFull = true"><Icon name="disk" :size="14" />{{ t('postgres.vacuum.full') }}</button>
      <span v-if="dead" class="small muted">{{ t('postgres.vacuum.dead_total', { n: formatNumber(dead, locale) }) }}</span>
    </div>
    <div v-if="askFull" class="alert alert-warn confirm" role="alert">
      <p>{{ t('postgres.vacuum.full_warn') }}</p>
      <div class="row">
        <button type="button" class="btn btn-sm btn-danger btn-solid" :disabled="busy" @click="run(true)">{{ t('postgres.vacuum.full') }}</button>
        <button type="button" class="btn btn-sm btn-ghost" @click="askFull = false">{{ t('common.cancel') }}</button>
      </div>
    </div>
    <div class="modal-actions">
      <button type="button" class="btn btn-ghost" @click="emit('close')">{{ t('common.close') }}</button>
    </div>
  </Modal>
</template>

<style scoped>
.tables-list { max-height: 46vh; overflow: auto; border: 1px solid var(--border); border-radius: 10px; }
.tables-list .table th, .tables-list .table td { padding: 7px 10px; }
.tables-list .table th { position: sticky; top: 0; background: var(--surface); z-index: 1; }
.num { text-align: right; }
.ops { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; margin: 12px 0 8px; }
.confirm p { margin: 0 0 8px; }
.confirm .row { gap: 6px; }
.text-warn { color: var(--warn); font-weight: 600; }
</style>
