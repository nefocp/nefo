<script setup>
// The line at the top of every page of the demo. It is its own small app
// (ui.js), so it reads the panel's i18n directly.
import { computed } from 'vue'
import { i18n } from '../i18n.js'
import { siteURL } from './site.js'

const t = (k) => i18n.global.t(k)
const installURL = computed(() => siteURL(i18n.global.locale.value, 'docs/install'))
</script>

<template>
  <div class="demo-bar" role="note">
    <span class="demo-badge">{{ t('demo.badge') }}</span>
    <span class="demo-text demo-long">{{ t('demo.bar') }}</span>
    <span class="demo-text demo-short">{{ t('demo.bar_short') }}</span>
    <a class="demo-install" :href="installURL" target="_blank" rel="noopener">
      {{ t('demo.install') }}
      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5 12h14M13 6l6 6-6 6" /></svg>
    </a>
  </div>
</template>
