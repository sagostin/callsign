<template>
  <div class="not-found">
    <h2>There's no page here</h2>
    <p>The address may have a typo, or the page has moved.</p>
    <router-link :to="home" class="btn btn-primary">{{ homeLabel }}</router-link>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { isTenantAdminPath, isSystemPath } from '@/services/tenantContext'

const route = useRoute()
const home = computed(() => (isSystemPath(route.path) ? '/system' : isTenantAdminPath(route.path) ? '/admin' : '/'))
const homeLabel = computed(() => (home.value === '/' ? 'Go to your phone' : 'Go to the dashboard'))
</script>

<style scoped>
.not-found { padding: 64px 20px; text-align: center; }
.not-found h2 { margin: 0 0 8px; }
.not-found p { margin: 0 0 20px; color: var(--text-muted); }
</style>
