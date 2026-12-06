<script setup>
import { ref, onMounted, onBeforeUnmount, watch, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'

// CopyField shows a value on one line with its Copy button. A value longer
// than the box scrolls sideways (one tap selects all of it), and a fade at
// the right edge says there is more until it is scrolled to the end.
const props = defineProps({
  label: { type: String, required: true },
  value: { type: String, required: true },
})

const { t } = useI18n()
const copied = ref(false)
const box = ref(null)
const more = ref(false)

function measure() {
  const el = box.value
  more.value = !!el && el.scrollLeft + el.clientWidth < el.scrollWidth - 1
}

let ro = null
onMounted(() => {
  measure()
  if (typeof ResizeObserver !== 'undefined' && box.value) {
    ro = new ResizeObserver(measure)
    ro.observe(box.value)
  }
})
onBeforeUnmount(() => ro?.disconnect())
watch(() => props.value, () => nextTick(measure))

async function copy(value) {
  try {
    await navigator.clipboard.writeText(value)
    copied.value = true
    setTimeout(() => (copied.value = false), 1500)
  } catch {
    // clipboard blocked: the value is still visible to copy by hand
  }
}
</script>

<template>
  <div class="copy-field">
    <span class="muted small">{{ label }}</span>
    <div class="row">
      <span class="secret"><code ref="box" class="secret-text" :class="{ more }" @scroll.passive="measure">{{ value }}</code></span>
      <button type="button" class="btn btn-sm" @click="copy(value)">{{ copied ? t('common.copied') : t('common.copy') }}</button>
    </div>
  </div>
</template>
