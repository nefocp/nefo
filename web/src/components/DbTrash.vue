<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from './Icon.vue'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'
import { formatBytesL } from '../format.js'
import { list } from '../data.js'
import { toast } from '../toast.js'

// DbTrash lists the deleted databases of one engine ("mysql" for MariaDB
// and MySQL, "postgresql") that Nefo keeps for a while, with Restore (a
// job, emitted as "job") and Delete now, and how many days they are kept
// (one setting for both engines). The parent calls load() after a
// deletion; "days" tells it the setting.
const props = defineProps({
  engine: { type: String, required: true },
  disabled: { type: Boolean, default: false }, // a job is running
})
const emit = defineEmits(['job', 'days'])
const { t, locale } = useI18n()

const items = ref([])
const days = ref(7)
const minDays = ref(1)
const maxDays = ref(90)
const daysInput = ref(7)
const editing = ref(false)
const error = ref('')
const busy = ref(false)
const loaded = ref(false)

const shown = computed(() => items.value.filter((x) => x.engine === props.engine))

function fill(res) {
  items.value = list(res.items)
  days.value = res.days
  minDays.value = res.min_days
  maxDays.value = res.max_days
  daysInput.value = res.days
  emit('days', res.days)
}

async function load() {
  try {
    fill(await api('GET', 'api/db/deleted'))
    error.value = ''
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    loaded.value = true
  }
}

async function restore(x) {
  if (!window.confirm(t('databases.trash.restore_confirm', { name: x.name }))) return
  error.value = ''
  busy.value = true
  try {
    const res = await api('POST', `api/db/deleted/${encodeURIComponent(x.id)}/restore`, {})
    emit('job', res.job)
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

async function removeNow(x) {
  if (!window.confirm(t('databases.trash.remove_confirm', { name: x.name }))) return
  error.value = ''
  busy.value = true
  try {
    await api('DELETE', `api/db/deleted/${encodeURIComponent(x.id)}`)
    items.value = items.value.filter((y) => y.id !== x.id)
    toast(t('databases.trash.removed', { name: x.name }))
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

async function saveDays() {
  error.value = ''
  busy.value = true
  try {
    fill(await api('PUT', 'api/db/deleted/settings', { days: Number(daysInput.value) }))
    editing.value = false
    toast(t('databases.trash.days_saved', { n: days.value }, days.value))
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

// Same style as the other pages ("Dec 6, 2026, 8:02 PM").
const when = (v) => {
  const d = new Date(v)
  return Number.isNaN(d.getTime()) ? String(v) : d.toLocaleString(locale.value, { dateStyle: 'medium', timeStyle: 'short' })
}
const daysLeft = (v) => Math.max(0, Math.ceil((new Date(v).getTime() - Date.now()) / 86400000))

defineExpose({ load })
onMounted(load)
</script>

<template>
  <section v-if="loaded" class="panel trash">
    <div class="panel-head">
      <h2 class="panel-title"><Icon name="trash" :size="16" />{{ t('databases.trash.title') }}<span v-if="shown.length" class="n">{{ shown.length }}</span></h2>
      <form v-if="editing" class="row trash-days" @submit.prevent="saveDays">
        <label class="small" for="trash-days">{{ t('databases.trash.days') }}</label>
        <input id="trash-days" v-model="daysInput" class="input input-sm input-auto" type="number" :min="minDays" :max="maxDays" required />
        <span class="small muted">{{ t('databases.trash.days_unit') }}</span>
        <button class="btn btn-sm btn-primary" :disabled="busy">{{ t('files.save') }}</button>
        <button type="button" class="btn btn-sm btn-ghost" @click="editing = false; daysInput = days">{{ t('common.cancel') }}</button>
      </form>
      <button v-else type="button" class="btn btn-sm btn-ghost" @click="editing = true">
        <Icon name="clock" :size="14" />{{ t('databases.trash.kept_for', { n: days }, days) }}
      </button>
    </div>
    <p v-if="error" class="alert alert-crit pre-wrap trash-alert" role="alert">{{ error }}</p>
    <p v-if="!shown.length" class="muted panel-body small" style="margin: 0">{{ t('databases.trash.empty', { n: days }, days) }}</p>
    <div v-else class="table-wrap">
      <table class="table">
        <thead>
          <tr>
            <th>{{ t('databases.col_name') }}</th>
            <th>{{ t('databases.trash.col_deleted') }}</th>
            <th>{{ t('databases.trash.col_size') }}</th>
            <th>{{ t('databases.trash.col_expires') }}</th>
            <th class="actions"><span class="sr-only">{{ t('databases.actions') }}</span></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="x in shown" :key="x.id">
            <td>
              <div class="name-ico">
                <span class="tile tile-muted"><Icon name="database" :size="16" /></span>
                <div class="name-ico-text">
                  <div class="mono">{{ x.name }}</div>
                  <div class="name-ico-sub">
                    {{ x.site_domain ? t('databases.trash.of_site', { domain: x.site_domain }) : x.server }}
                    <span v-if="x.remote_hosts" class="status-pill warn" :title="t('databases.trash.remote_note')">{{ t('databases.remote_tag', { n: x.remote_hosts }) }}</span>
                  </div>
                </div>
              </div>
            </td>
            <td class="nowrap muted">{{ when(x.deleted) }}</td>
            <td class="nowrap">{{ formatBytesL(x.size, locale) }}</td>
            <td class="nowrap muted">{{ t('databases.trash.days_left', { n: daysLeft(x.expires) }, daysLeft(x.expires)) }}</td>
            <td class="actions">
              <button type="button" class="btn btn-sm" :disabled="busy || disabled" @click="restore(x)"><Icon name="return" :size="14" />{{ t('databases.trash.restore') }}</button>
              <button type="button" class="btn btn-sm btn-ghost text-crit" :disabled="busy" @click="removeNow(x)"><Icon name="trash" :size="14" />{{ t('databases.trash.remove') }}</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<style scoped>
.trash { margin-top: 16px; }
.trash .n { margin-left: 4px; font-weight: 600; color: var(--muted); }
.trash-days { align-items: center; gap: 6px; flex-wrap: wrap; }
.trash-days .input { width: 5.5em; }
.trash-alert { margin: 12px 18px 0; }
.trash .actions .btn + .btn { margin-left: 6px; }
.tile-muted { opacity: 0.7; }
</style>
