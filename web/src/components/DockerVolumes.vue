<script setup>
import { ref, computed, watch, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'
import { formatBytesL, formatDateTime } from '../format.js'
import Modal from './Modal.vue'
import RowActions from './RowActions.vue'
import Icon from './Icon.vue'

// DockerVolumes lists the volumes with the containers using them. Sizes
// are measured only on "Measure sizes" (the server walks every volume at
// the lowest priority). Deleting asks for the volume's name; "Remove
// unused" lists what it would delete first and runs as a job, handed to
// the page with the "job" event.
const props = defineProps({
  version: { type: Number, default: 0 },
  busy: { type: Boolean, default: false },
})
const emit = defineEmits(['job'])
const { t, locale } = useI18n()

const volumes = ref(null)
const error = ref('')
const notice = ref('')
const sizes = ref(null) // { sizes: {name: {bytes, truncated, error}}, measured_at, seconds }
const measuring = ref(false)
const creating = ref(null) // { name }
const deleting = ref(null) // { volume, confirm }
const pruning = ref(null) // { names: Set }
const formError = ref('')
const saving = ref(false)

async function load() {
  try {
    volumes.value = (await api('GET', 'api/docker/volumes')).volumes
    error.value = ''
  } catch (e) {
    error.value = errorMessage(e)
  }
}

async function measure() {
  error.value = ''
  measuring.value = true
  try {
    sizes.value = await api('GET', 'api/docker/volumes/sizes')
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    measuring.value = false
  }
}

function sizeText(v) {
  const s = sizes.value?.sizes?.[v.name]
  if (!s || s.error) return '—'
  const text = formatBytesL(s.bytes, locale.value)
  return s.truncated ? t('docker.vol_size_more', { size: text }) : text
}

function create() {
  formError.value = ''
  creating.value = { name: '' }
}

async function saveNew() {
  formError.value = ''
  saving.value = true
  const name = creating.value.name.trim()
  try {
    await api('POST', 'api/docker/volumes', { name })
    notice.value = t('docker.vol_created', { name })
    creating.value = null
    await load()
  } catch (e) {
    formError.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

function openDelete(v) {
  formError.value = ''
  notice.value = ''
  deleting.value = { volume: v, confirm: '' }
}

async function remove() {
  formError.value = ''
  saving.value = true
  const { volume, confirm } = deleting.value
  try {
    await api('DELETE', `api/docker/volumes/${encodeURIComponent(volume.name)}`, { confirm: confirm.trim() })
    notice.value = t('docker.vol_deleted', { name: volume.name })
    deleting.value = null
    await load()
  } catch (e) {
    formError.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

const prunable = computed(() => (volumes.value || []).filter((v) => v.prunable))
const kept = computed(() => (volumes.value || []).filter((v) => !v.in_use && !v.prunable))

async function prune() {
  error.value = ''
  notice.value = ''
  formError.value = ''
  await load()
  // Nothing is ticked: the administrator picks what goes.
  pruning.value = { names: new Set() }
}

function toggle(name) {
  const s = pruning.value.names
  s.has(name) ? s.delete(name) : s.add(name)
  pruning.value = { names: new Set(s) }
}

function tickAll(on) {
  pruning.value = { names: new Set(on ? prunable.value.map((v) => v.name) : []) }
}

async function runPrune() {
  formError.value = ''
  try {
    const res = await api('POST', 'api/docker/volumes/prune', { names: [...pruning.value.names] })
    emit('job', res.job)
    pruning.value = null
  } catch (e) {
    formError.value = errorMessage(e)
  }
}

function ownerText(o) {
  return o ? t(`docker.owner_${o.kind}`, { name: o.name || '' }) : ''
}
const short = (name) => (name.length > 24 ? name.slice(0, 12) + '…' : name)

watch(() => props.version, load)
onMounted(load)
defineExpose({ create, prune })
</script>

<template>
  <div>
    <p v-if="error" class="alert alert-crit pre-wrap" role="alert">{{ error }}</p>
    <p v-if="notice" class="alert alert-ok" role="status">{{ notice }}</p>
    <section class="card">
      <div class="card-head">
        <h2>{{ t('docker.vol_title') }}</h2>
        <button class="btn btn-sm" :disabled="measuring || !volumes?.length" @click="measure">
          <Icon name="disk" :size="14" />{{ measuring ? t('docker.vol_measuring') : t('docker.vol_sizes') }}
        </button>
      </div>
      <p class="muted small">{{ t('docker.vol_intro') }}</p>
      <p v-if="sizes" class="muted small">{{ t('docker.vol_sizes_done', { time: formatDateTime(sizes.measured_at, locale), seconds: Number(sizes.seconds).toFixed(1) }) }}</p>
      <span v-if="!volumes && !error" class="skel" style="height: 160px; border-radius: 12px"></span>
      <div v-else-if="volumes && !volumes.length" class="empty">
        <p class="empty-lead">{{ t('docker.vol_none') }}</p>
        <button class="btn btn-primary" @click="create"><Icon name="plus" />{{ t('docker.vol_new') }}</button>
      </div>
      <div v-else-if="volumes" class="table-wrap">
        <table class="table">
          <thead>
            <tr>
              <th>{{ t('docker.vol_col_volume') }}</th>
              <th>{{ t('docker.col_used_by') }}</th>
              <th>{{ t('docker.col_size') }}</th>
              <th>{{ t('docker.col_created') }}</th>
              <th class="actions"><span class="sr-only">{{ t('databases.actions') }}</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="v in volumes" :key="v.name">
              <td>
                <strong class="mono" :title="v.name">{{ v.anonymous ? short(v.name) : v.name }}</strong>
                <div class="vol-tags">
                  <span v-if="v.driver !== 'local'" class="tag">{{ v.driver }}</span>
                  <span v-if="v.anonymous" class="tag">{{ t('docker.vol_anonymous') }}</span>
                  <span v-if="v.owner" class="tag tag-info">{{ ownerText(v.owner) }}</span>
                </div>
              </td>
              <td class="small">
                <span v-if="v.in_use" class="mono">{{ v.used_by.join(', ') }}</span>
                <span v-else class="muted">{{ t('docker.image_unused') }}</span>
              </td>
              <td class="nowrap small">{{ sizeText(v) }}</td>
              <td class="nowrap small">{{ v.created ? formatDateTime(v.created, locale) : '—' }}</td>
              <td class="actions">
                <RowActions :actions="[{ label: t('websites.delete'), icon: 'trash', danger: true, inline: true, disabled: v.in_use, onClick: () => openDelete(v) }]" />
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <Modal v-if="creating" :title="t('docker.vol_new')" @close="creating = null">
      <form class="stack" @submit.prevent="saveNew">
        <label class="field">
          <span>{{ t('docker.vol_name') }}</span>
          <input v-model="creating.name" class="input mono" placeholder="app-data" required maxlength="64" autocomplete="off" spellcheck="false" />
          <small class="muted">{{ t('docker.vol_name_hint') }}</small>
        </label>
        <p v-if="formError" class="alert alert-crit pre-wrap" role="alert">{{ formError }}</p>
        <div class="modal-actions">
          <button type="button" class="btn btn-ghost" @click="creating = null">{{ t('common.cancel') }}</button>
          <button class="btn btn-primary" :disabled="saving"><Icon name="plus" />{{ t('docker.net_create') }}</button>
        </div>
      </form>
    </Modal>

    <Modal v-if="deleting" danger :title="t('docker.vol_delete_title', { name: short(deleting.volume.name) })" @close="deleting = null">
      <form class="stack" @submit.prevent="remove">
        <p>{{ t('docker.vol_delete_text') }}</p>
        <p v-if="deleting.volume.owner" class="alert alert-warn small">{{ t('docker.vol_delete_owner', { owner: ownerText(deleting.volume.owner) }) }}</p>
        <label class="field">
          <span>{{ t('docker.vol_delete_confirm', { name: deleting.volume.name }) }}</span>
          <input v-model="deleting.confirm" class="input mono" autocomplete="off" spellcheck="false" required />
        </label>
        <p v-if="formError" class="alert alert-crit pre-wrap" role="alert">{{ formError }}</p>
        <div class="modal-actions">
          <button type="button" class="btn btn-ghost" @click="deleting = null">{{ t('common.cancel') }}</button>
          <button class="btn btn-danger btn-solid" :disabled="saving || deleting.confirm.trim() !== deleting.volume.name"><Icon name="trash" />{{ t('websites.delete') }}</button>
        </div>
      </form>
    </Modal>

    <Modal v-if="pruning" danger wide :title="t('docker.vol_prune_title')" @close="pruning = null">
      <div class="stack">
        <template v-if="prunable.length">
          <p>{{ t('docker.vol_prune_text') }}</p>
          <div class="vol-pick">
            <button type="button" class="btn btn-ghost btn-sm" :disabled="pruning.names.size === prunable.length" @click="tickAll(true)">{{ t('docker.vol_prune_all') }}</button>
            <button type="button" class="btn btn-ghost btn-sm" :disabled="!pruning.names.size" @click="tickAll(false)">{{ t('docker.vol_prune_clear') }}</button>
          </div>
          <div class="vol-list">
            <label v-for="v in prunable" :key="v.name" class="check">
              <input type="checkbox" :checked="pruning.names.has(v.name)" @change="toggle(v.name)" />
              <span class="mono vol-name">{{ v.name }}</span>
              <span v-if="v.owner" class="tag tag-info">{{ ownerText(v.owner) }}</span>
              <span v-if="sizes?.sizes?.[v.name]" class="muted small">{{ sizeText(v) }}</span>
            </label>
          </div>
        </template>
        <p v-else class="muted">{{ t('docker.vol_prune_none') }}</p>
        <p v-if="kept.length" class="muted small">{{ t('docker.vol_prune_kept', { list: kept.map((v) => v.name).join(', ') }) }}</p>
        <p v-if="formError" class="alert alert-crit pre-wrap" role="alert">{{ formError }}</p>
        <div class="modal-actions">
          <button type="button" class="btn btn-ghost" @click="pruning = null">{{ t('common.cancel') }}</button>
          <button v-if="prunable.length" class="btn btn-danger btn-solid" :disabled="busy || !pruning.names.size" @click="runPrune">
            <Icon name="trash" />{{ pruning.names.size ? t('docker.vol_prune_btn', { n: pruning.names.size }, pruning.names.size) : t('docker.vol_prune_btn_none') }}
          </button>
        </div>
      </div>
    </Modal>
  </div>
</template>

<style scoped>
.vol-tags { display: flex; flex-wrap: wrap; gap: 4px; margin-top: 4px; }
.vol-tags:empty { display: none; }
.vol-pick { display: flex; flex-wrap: wrap; gap: 6px; }
.vol-list { display: flex; flex-direction: column; gap: 4px; max-height: 320px; overflow: auto; padding: 4px 0; }
.vol-name { overflow-wrap: anywhere; }
</style>
