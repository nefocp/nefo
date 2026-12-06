<script setup>
import { ref, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from './Icon.vue'
import Modal from './Modal.vue'
import { api, ApiError } from '../api.js'
import { errorMessage } from '../errors.js'

// DbDeleteModal deletes a database (MariaDB/MySQL or PostgreSQL). Nefo
// first keeps a copy of it, listed under Deleted databases (DbTrash.vue),
// unless "without a copy" is ticked: the API then answers with the job that
// exports and drops it. When the copy can't be made (no room on the disk),
// the error says so and the option is offered.
const props = defineProps({
  db: { type: Object, required: true },
  url: { type: String, required: true }, // DELETE api/databases/{id} or api/postgres/databases/{id}
  body: { type: String, required: true },
  days: { type: Number, default: 7 }, // how long deleted databases are kept
})
const emit = defineEmits(['close', 'deleted'])
const { t } = useI18n()

const confirmText = ref('')
const skipCopy = ref(false)
const busy = ref(false)
const error = ref('')
const copyFailed = ref(false) // the copy can't be made: offer to skip it

const matches = computed(() => confirmText.value.trim() === props.db.name)

async function remove() {
  busy.value = true
  error.value = ''
  try {
    const res = await api('DELETE', props.url, { confirm: confirmText.value.trim(), skip_copy: skipCopy.value })
    emit('deleted', { job: res?.job ?? null, kept: !skipCopy.value })
  } catch (e) {
    error.value = errorMessage(e)
    copyFailed.value = e instanceof ApiError && ['db_trash_space', 'db_trash_not_running'].includes(e.code)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal danger :title="t('databases.delete_title', { name: db.name })" @close="emit('close')">
    <p v-if="error" class="alert alert-crit pre-wrap" role="alert">{{ error }}</p>
    <p>{{ body }}</p>
    <p v-if="!skipCopy" class="alert alert-info small">{{ t('databases.trash.keep_note', { n: days }, days) }}</p>
    <form class="stack" @submit.prevent="remove">
      <label class="field">
        <span>{{ t('websites.delete_confirm', { domain: db.name }) }}</span>
        <input v-model="confirmText" class="input mono" autocomplete="off" spellcheck="false" required />
      </label>
      <label class="check" :class="{ 'skip-offer': copyFailed }">
        <input v-model="skipCopy" type="checkbox" />
        <span>{{ t('databases.trash.skip') }}<small v-if="skipCopy" class="muted skip-sub">{{ t('databases.trash.skip_warn') }}</small></span>
      </label>
      <div class="modal-actions">
        <button type="button" class="btn btn-ghost" @click="emit('close')">{{ t('common.cancel') }}</button>
        <button class="btn btn-danger btn-solid" :disabled="busy || !matches"><Icon name="trash" />{{ t('websites.delete') }}</button>
      </div>
    </form>
  </Modal>
</template>

<style scoped>
.skip-sub { display: block; }
.skip-offer { outline: 2px solid var(--warn); outline-offset: 4px; border-radius: 6px; }
</style>
