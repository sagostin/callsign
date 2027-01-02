<!-- The sign-in card around the pages for a forgotten password. -->
<template>
  <div class="login-container">
    <main class="login-card">
      <div class="brand-header">
        <h1 class="brand-title">{{ title }}</h1>
      </div>
      <slot />
      <div class="footer-links">
        <router-link to="/admin/login">Back to sign in</router-link>
      </div>
    </main>
  </div>
</template>

<script setup>
defineProps({ title: { type: String, required: true } })
</script>
