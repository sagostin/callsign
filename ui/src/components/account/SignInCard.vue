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

<style scoped>
.login-container {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  background: linear-gradient(135deg, #0f172a 0%, #1e1e2e 100%);
}
.login-card {
  background: #1e293b;
  padding: 40px;
  border-radius: 12px;
  box-shadow: 0 25px 50px -12px rgba(0, 0, 0, 0.5);
  width: 100%;
  max-width: 380px;
  border: 1px solid rgba(255, 255, 255, 0.1);
}
.brand-header {
  text-align: center;
  margin-bottom: 24px;
}
.brand-title {
  color: #f8fafc;
  font-size: 1.5rem;
  font-weight: 700;
  margin-bottom: 4px;
}
.footer-links {
  margin-top: 24px;
  text-align: center;
  font-size: 13px;
}

.footer-links a { color: #94a3b8; text-decoration: none; }
.footer-links a:hover { color: #cbd5e1; }

:slotted(p) { color: #cbd5e1; font-size: 14px; line-height: 1.5; margin: 0 0 16px; }
:slotted(.error-banner) { color: #fca5a5; background: rgba(239, 68, 68, 0.15); border: 1px solid #ef4444; border-radius: 8px; padding: 12px; }
:slotted(label) { display: block; font-size: 11px; font-weight: 600; text-transform: uppercase; letter-spacing: 0.5px; color: #94a3b8; margin-bottom: 8px; }
:slotted(input) { width: 100%; box-sizing: border-box; padding: 14px 16px; margin-bottom: 16px; border: 1px solid #334155; border-radius: 8px; font-size: 16px; background: #0f172a; color: #f8fafc; outline: none; }
:slotted(input:focus) { border-color: #64748b; box-shadow: 0 0 0 3px rgba(100, 116, 139, 0.2); }
:slotted(.go) { display: block; width: 100%; box-sizing: border-box; padding: 14px; border: none; border-radius: 8px; background: linear-gradient(135deg, #475569, #64748b); color: white; font-weight: 600; font-size: 15px; text-align: center; text-decoration: none; cursor: pointer; }
:slotted(.go:disabled) { opacity: 0.6; cursor: not-allowed; }
</style>
