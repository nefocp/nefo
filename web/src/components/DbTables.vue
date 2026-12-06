<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from './Icon.vue'
import Modal from './Modal.vue'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'
import { formatBytesL, formatNumber } from '../format.js'
import { list } from '../data.js'

// DbTables shows the tables of a MariaDB or MySQL database (engine, rows,
// sizes) and runs Check, Repair, Optimize or Analyze on the selected
// tables, or all of them, or converts MyISAM and Aria tables to InnoDB:
// each is a job, emitted as "started".
const props = defineProps({
  db: { type: Object, required: true },
  engine: { type: String, default: 'MariaDB' },
})
const emit = defineEmits(['close', 'started'])
const { t, locale } = useI18n()

const tables = ref([])
const loading = ref(true)
const error = ref('')
const busy = ref(false)
const selected = ref([])
const confirmOp = ref('') // optimize or convert: asks first

async function load() {
  loading.value = true
  try {
    tables.value = list((await api('GET', `api/databases/${props.db.id}/tables`)).tables)
    error.value = ''
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}

const allSelected = computed({
  get: () => tables.value.length > 0 && selected.value.length === tables.value.length,
  set: (on) => (selected.value = on ? tables.value.map((x) => x.name) : []),
})
const convertible = computed(() => tables.value.filter((x) => x.convertible))
// The tables an operation works on: the selected ones, or every one.
const target = (op) => {
  const pool = op === 'convert' ? convertible.value : tables.value
  const sel = pool.filter((x) => selected.value.includes(x.name))
  return sel.length ? sel : pool
}
const scope = computed(() => (selected.value.length ? t('databases.tables.on_selected', { n: selected.value.length }, selected.value.length) : t('databases.tables.on_all')))
const hasMyISAM = computed(() => tables.value.some((x) => x.convertible))

async function run(op, ask = false) {
  if (ask) {
    confirmOp.value = op
    return
  }
  confirmOp.value = ''
  error.value = ''
  busy.value = true
  const names = selected.value.length ? target(op).map((x) => x.name) : []
  try {
    const res = await api('POST', `api/databases/${props.db.id}/tables`, { op, tables: names })
    emit('started', res.job)
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

const size = (n) => formatBytesL(n, locale.value)
onMounted(load)
</script>

<template>
  <Modal wide :title="t('databases.tables.title', { name: db.name })" @close="emit('close')">
    <p v-if="error" class="alert alert-crit pre-wrap" role="alert">{{ error }}</p>
    <p class="muted small">{{ t('databases.tables.intro') }}</p>

    <div v-if="loading" class="skel" style="height: 160px; border-radius: 10px"></div>
    <p v-else-if="!tables.length" class="muted">{{ t('databases.tables.empty') }}</p>
    <template v-else>
      <div class="table-wrap tables-list">
        <table class="table">
          <thead>
            <tr>
              <th class="sel"><input v-model="allSelected" type="checkbox" :aria-label="t('databases.tables.select_all')" /></th>
              <th>{{ t('databases.tables.col_table') }}</th>
              <th>{{ t('databases.tables.col_engine') }}</th>
              <th class="num">{{ t('databases.tables.col_rows') }}</th>
              <th class="num">{{ t('databases.tables.col_data') }}</th>
              <th class="num">{{ t('databases.tables.col_index') }}</th>
              <th class="num">{{ t('databases.tables.col_free') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="x in tables" :key="x.name">
              <td class="sel"><input v-model="selected" type="checkbox" :value="x.name" :aria-label="x.name" /></td>
              <td class="mono">{{ x.name }}</td>
              <td><span class="tag" :class="x.convertible ? 'tag-warn' : 'tag-info'">{{ x.engine || '?' }}</span></td>
              <td class="num">{{ formatNumber(x.rows, locale) }}</td>
              <td class="num nowrap">{{ size(x.data_size) }}</td>
              <td class="num nowrap">{{ size(x.index_size) }}</td>
              <td class="num nowrap" :class="{ muted: !x.free }">{{ size(x.free) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p class="muted small">{{ t('databases.tables.rows_note') }}</p>

      <div class="ops">
        <span class="small ops-scope">{{ scope }}</span>
        <button type="button" class="btn btn-sm" :disabled="busy" @click="run('check')"><Icon name="checkCircle" :size="14" />{{ t('databases.tables.check') }}</button>
        <button type="button" class="btn btn-sm" :disabled="busy" @click="run('repair')"><Icon name="gear" :size="14" />{{ t('databases.tables.repair') }}</button>
        <button type="button" class="btn btn-sm" :disabled="busy" @click="run('optimize', true)"><Icon name="zap" :size="14" />{{ t('databases.tables.optimize') }}</button>
        <button type="button" class="btn btn-sm" :disabled="busy" @click="run('analyze')"><Icon name="activity" :size="14" />{{ t('databases.tables.analyze') }}</button>
        <button v-if="hasMyISAM" type="button" class="btn btn-sm" :disabled="busy" @click="run('convert', true)"><Icon name="swap" :size="14" />{{ t('databases.tables.convert') }}</button>
      </div>

      <div v-if="confirmOp" class="alert alert-warn confirm" role="alert">
        <p>{{ confirmOp === 'convert' ? t('databases.tables.convert_warn', { n: target('convert').length }, target('convert').length) : t('databases.tables.optimize_warn') }}</p>
        <div class="row">
          <button type="button" class="btn btn-sm btn-primary" :disabled="busy" @click="run(confirmOp)">{{ confirmOp === 'convert' ? t('databases.tables.convert') : t('databases.tables.optimize') }}</button>
          <button type="button" class="btn btn-sm btn-ghost" @click="confirmOp = ''">{{ t('common.cancel') }}</button>
        </div>
      </div>
      <p class="muted small">{{ t('databases.tables.repair_note', { engine }) }}</p>
    </template>
    <div class="modal-actions">
      <button type="button" class="btn btn-ghost" @click="emit('close')">{{ t('common.close') }}</button>
    </div>
  </Modal>
</template>

<style scoped>
/* Its own framed box: no full-bleed margins of .table-wrap inside the dialog. */
.tables-list { max-height: 46vh; overflow: auto; border: 1px solid var(--border); border-radius: 10px; margin: 0; }
.tables-list .table th { position: sticky; top: 0; background: var(--surface); z-index: 1; }
.tables-list .table th, .tables-list .table td { padding: 7px 10px; }
.tables-list .sel { width: 1%; }
.num { text-align: right; }
.ops { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; margin: 12px 0 8px; }
.ops-scope { font-weight: 600; margin-right: 4px; }
.confirm p { margin: 0 0 8px; }
.confirm .row { gap: 6px; }
</style>
