<!-- Installing the portal as an app, and call notifications, on this device. -->
<script setup>
import { app, install, allowNotifications, notify } from '@/services/appInstall'

const test = () => notify('Notifications are on', { tag: 'test', body: 'Incoming calls will show like this.', data: { path: '/dialer' } })
const allow = async () => {
  await allowNotifications()
  if (app.notifications === 'granted') test()
}
</script>

<template>
  <div>
    <p class="intro">These are for this device and browser only.</p>
    <section class="row">
      <div>
        <h4>Install the app</h4>
        <p v-if="app.installed">Installed. You're using the app now.</p>
        <p v-else-if="!app.secure">Installing needs a secure address (https). Ask your administrator.</p>
        <p v-else-if="app.canInstall">Opens in its own window, with its own icon.</p>
        <p v-else-if="app.byHand === 'ios'">Tap Share, then Add to Home Screen.</p>
        <p v-else-if="app.byHand === 'mac'">In the menu bar, choose File, then Add to Dock.</p>
        <p v-else>Already installed, or this browser can't install it. If your browser's menu has Install, use that.</p>
      </div>
      <button v-if="app.canInstall && !app.installed" type="button" class="btn-primary" @click="install">Install</button>
    </section>
    <section class="row">
      <div>
        <h4>Call notifications</h4>
        <p v-if="app.notifications === 'granted'">On. You'll see incoming and missed calls while you're in another window.</p>
        <p v-else-if="app.notifications === 'denied'">Blocked. Allow notifications for this site in your browser's settings, then reload this page.</p>
        <p v-else-if="!app.secure">Notifications need a secure address (https). Ask your administrator.</p>
        <p v-else-if="app.notifications === 'unsupported'">{{ app.byHand === 'ios' ? 'Add the app to your Home Screen first, then turn these on there.' : "This browser can't show them." }}</p>
        <p v-else>See incoming and missed calls while you're in another window.</p>
      </div>
      <button v-if="app.notifications === 'granted'" type="button" class="btn-secondary" @click="test">Send a test</button>
      <button v-else-if="app.notifications === 'default'" type="button" class="btn-primary" @click="allow">Turn on</button>
    </section>
    <p class="intro">Keep the app open for calls to ring here; it can be behind other windows or minimised. A phone stops it soon after the screen locks, so set your call handling to ring another number too.</p>
  </div>
</template>

<style scoped>
.intro { margin: 0 0 16px; font-size: 13px; color: var(--text-muted); }
.row {
  display: flex; align-items: center; justify-content: space-between; gap: 16px; flex-wrap: wrap;
  padding: 16px 0; border-top: 1px solid var(--border-color);
}
.row > div { flex: 1; min-width: 200px; }
.row:last-of-type { border-bottom: 1px solid var(--border-color); margin-bottom: 16px; }
h4 { margin: 0 0 4px; font-size: 14px; }
.row p { margin: 0; font-size: 13px; color: var(--text-muted); }
</style>
