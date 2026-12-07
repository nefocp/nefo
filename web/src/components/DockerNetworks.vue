<script setup>
import { ref, computed, watch, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api.js'
import { errorMessage } from '../errors.js'
import Modal from './Modal.vue'
import RowActions from './RowActions.vue'
import Icon from './Icon.vue'

// DockerNetworks lists the Docker networks with the containers on them,
// creates bridge networks, deletes the administrator's own, and connects
// and disconnects containers. "changed" tells the page to reload the
// containers, whose rows show their networks.
const props = defineProps({
  version: { type: Number, default: 0 },
  containers: { type: Array, default: () => [] },
})
const emit = defineEmits(['changed'])
const { t } = useI18n()

const networks = ref(null)
const error = ref('')
const notice = ref('')
const creating = ref(null) // { name, subnet, gateway, internal }
const connecting = ref(null) // { network, container, alias }
const formError = ref('')
const saving = ref(false)

async function load() {
  try {
    networks.value = (await api('GET', 'api/docker/networks')).networks
    error.value = ''
  } catch (e) {
    error.value = errorMessage(e)
  }
}

function create() {
  formError.value = ''
  creating.value = { name: '', subnet: '', gateway: '', internal: false }
}

async function saveNew() {
  formError.value = ''
  saving.value = true
  const f = creating.value
  try {
    await api('POST', 'api/docker/networks', { name: f.name.trim(), subnet: f.subnet.trim(), gateway: f.gateway.trim(), internal: f.internal })
    notice.value = t('docker.net_created', { name: f.name.trim() })
    creating.value = null
    await load()
  } catch (e) {
    formError.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

async function remove(n) {
  error.value = ''
  notice.value = ''
  if (!window.confirm(t('docker.net_delete_confirm', { name: n.name }))) return
  try {
    await api('DELETE', `api/docker/networks/${encodeURIComponent(n.name)}`)
    notice.value = t('docker.net_deleted', { name: n.name })
    await load()
  } catch (e) {
    error.value = errorMessage(e)
  }
}

// The containers that are not on the network yet.
const candidates = computed(() => {
  const n = networks.value?.find((x) => x.name === connecting.value?.network)
  const on = new Set((n?.containers || []).map((c) => c.name))
  return props.containers.filter((c) => !on.has(c.name))
})

function openConnect(n) {
  formError.value = ''
  connecting.value = { network: n.name, container: '', alias: '' }
}

async function connect() {
  formError.value = ''
  saving.value = true
  const f = connecting.value
  try {
    await api('POST', `api/docker/networks/${encodeURIComponent(f.network)}/connect`, { container: f.container, alias: f.alias.trim() })
    notice.value = t('docker.net_connected', { container: f.container, network: f.network })
    connecting.value = null
    await load()
    emit('changed')
  } catch (e) {
    formError.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

async function disconnect(n, c) {
  error.value = ''
  notice.value = ''
  if (!window.confirm(t('docker.net_disconnect_confirm', { container: c.name, network: n.name }))) return
  try {
    await api('POST', `api/docker/networks/${encodeURIComponent(n.name)}/disconnect`, { container: c.name })
    notice.value = t('docker.net_disconnected', { container: c.name, network: n.name })
    await load()
    emit('changed')
  } catch (e) {
    error.value = errorMessage(e)
  }
}

function ownerText(o) {
  return o ? t(`docker.owner_${o.kind}`, { name: o.name || '' }) : ''
}

// Only bridge networks take containers here; host and none are Docker's.
const connectable = (n) => n.driver !== 'host' && n.driver !== 'null'
const removable = (n) => !n.system && !n.owner

watch(() => props.version, load)
onMounted(load)
defineExpose({ create })
</script>

<template>
  <div>
    <p v-if="error" class="alert alert-crit pre-wrap" role="alert">{{ error }}</p>
    <p v-if="notice" class="alert alert-ok" role="status">{{ notice }}</p>
    <section class="card">
      <div class="card-head">
        <h2>{{ t('docker.net_title') }}</h2>
      </div>
      <p class="muted small">{{ t('docker.net_intro') }}</p>
      <span v-if="!networks && !error" class="skel" style="height: 160px; border-radius: 12px"></span>
      <div v-else-if="networks" class="table-wrap">
        <table class="table">
          <thead>
            <tr>
              <th>{{ t('docker.net_col_network') }}</th>
              <th>{{ t('docker.net_col_addresses') }}</th>
              <th>{{ t('docker.net_col_containers') }}</th>
              <th class="actions"><span class="sr-only">{{ t('databases.actions') }}</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="n in networks" :key="n.id">
              <td>
                <strong class="mono">{{ n.name }}</strong>
                <div class="net-tags">
                  <span class="tag">{{ n.driver }}</span>
                  <span v-if="n.system" class="tag">{{ t('docker.net_system') }}</span>
                  <span v-if="n.internal" class="tag tag-warn">{{ t('docker.net_internal') }}</span>
                  <span v-if="n.owner" class="tag tag-info">{{ ownerText(n.owner) }}</span>
                </div>
              </td>
              <td class="mono small">
                <template v-if="n.subnets.length">
                  <div v-for="s in n.subnets" :key="s">{{ s }}</div>
                  <div v-for="g in n.gateways" :key="g" class="muted">{{ t('docker.net_gateway', { ip: g }) }}</div>
                </template>
                <span v-else class="muted">—</span>
              </td>
              <td class="small">
                <div v-if="n.containers.length" class="net-members">
                  <span v-for="c in n.containers" :key="c.name" class="chip net-chip" :class="{ 'net-stopped': c.state !== 'running' }">
                    <span class="dot" :class="c.state === 'running' ? 'dot-ok' : 'dot-warn'" aria-hidden="true"></span>
                    <span class="mono">{{ c.name }}</span>
                    <span v-if="c.ip" class="muted mono">{{ c.ip }}</span>
                    <span v-if="c.aliases?.length" class="muted">({{ c.aliases.join(', ') }})</span>
                    <button
                      v-if="connectable(n)"
                      type="button"
                      class="net-x"
                      :aria-label="t('docker.net_disconnect', { name: c.name })"
                      :title="t('docker.net_disconnect', { name: c.name })"
                      @click="disconnect(n, c)"
                    ><Icon name="x" :size="12" /></button>
                  </span>
                </div>
                <span v-else class="muted">{{ t('docker.net_empty') }}</span>
              </td>
              <td class="actions">
                <RowActions :actions="[
                  { label: t('docker.net_connect'), icon: 'link', inline: true, hidden: !connectable(n), onClick: () => openConnect(n) },
                  { label: t('websites.delete'), icon: 'trash', danger: true, hidden: !removable(n), onClick: () => remove(n) },
                ]" />
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <Modal v-if="creating" :title="t('docker.net_new')" @close="creating = null">
      <form class="stack" @submit.prevent="saveNew">
        <label class="field">
          <span>{{ t('docker.net_name') }}</span>
          <input v-model="creating.name" class="input mono" placeholder="backend" required maxlength="64" autocomplete="off" spellcheck="false" />
          <small class="muted">{{ t('docker.net_name_hint') }}</small>
        </label>
        <div class="row">
          <label class="field grow">
            <span>{{ t('docker.net_subnet') }}</span>
            <input v-model="creating.subnet" class="input mono" placeholder="172.30.0.0/24" autocomplete="off" spellcheck="false" />
          </label>
          <label class="field grow">
            <span>{{ t('docker.net_gateway_label') }}</span>
            <input v-model="creating.gateway" class="input mono" placeholder="172.30.0.1" autocomplete="off" spellcheck="false" :disabled="!creating.subnet.trim()" />
          </label>
        </div>
        <small class="muted">{{ t('docker.net_subnet_hint') }}</small>
        <label class="check"><input v-model="creating.internal" type="checkbox" />{{ t('docker.net_internal_label') }}</label>
        <p class="muted small" style="margin: 0">{{ t('docker.net_bridge_only') }}</p>
        <p v-if="formError" class="alert alert-crit pre-wrap" role="alert">{{ formError }}</p>
        <div class="modal-actions">
          <button type="button" class="btn btn-ghost" @click="creating = null">{{ t('common.cancel') }}</button>
          <button class="btn btn-primary" :disabled="saving"><Icon name="plus" />{{ t('docker.net_create') }}</button>
        </div>
      </form>
    </Modal>

    <Modal v-if="connecting" :title="t('docker.net_connect_title', { name: connecting.network })" @close="connecting = null">
      <form class="stack" @submit.prevent="connect">
        <label class="field">
          <span>{{ t('docker.net_container') }}</span>
          <select v-model="connecting.container" class="input" required>
            <option value="" disabled>—</option>
            <option v-for="c in candidates" :key="c.id" :value="c.name">{{ c.name }}</option>
          </select>
        </label>
        <label class="field">
          <span>{{ t('docker.net_alias') }}</span>
          <input v-model="connecting.alias" class="input mono" maxlength="64" autocomplete="off" spellcheck="false" />
          <small class="muted">{{ t('docker.net_alias_hint') }}</small>
        </label>
        <p v-if="formError" class="alert alert-crit pre-wrap" role="alert">{{ formError }}</p>
        <div class="modal-actions">
          <button type="button" class="btn btn-ghost" @click="connecting = null">{{ t('common.cancel') }}</button>
          <button class="btn btn-primary" :disabled="saving || !connecting.container"><Icon name="link" />{{ t('docker.net_connect_btn') }}</button>
        </div>
      </form>
    </Modal>
  </div>
</template>

<style scoped>
.net-tags { display: flex; flex-wrap: wrap; gap: 4px; margin-top: 4px; }
.net-members { display: flex; flex-wrap: wrap; gap: 6px; max-width: 520px; }
.net-chip { padding: 0 4px 0 9px; gap: 5px; white-space: normal; }
.net-stopped { opacity: 0.75; }
.net-x {
  display: inline-grid; place-items: center; width: 20px; height: 20px; border: 0; border-radius: 50%;
  background: none; color: var(--muted); cursor: pointer;
}
.net-x:hover { background: var(--crit-soft); color: var(--crit); }
</style>
