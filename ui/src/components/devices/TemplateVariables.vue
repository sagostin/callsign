<template>
  <div class="help">
    <p>Templates use Go <code>text/template</code> syntax. The data is the device being provisioned:</p>
    <table class="vars">
      <tbody>
        <tr><td><code v-pre>{{$.MAC}}</code></td><td>Device MAC (lower case, no separators)</td></tr>
        <tr><td><code v-pre>{{$.Domain}}</code>, <code v-pre>{{$.Server}}</code></td><td>Tenant domain / SIP server</td></tr>
        <tr><td><code v-pre>{{range $i, $row := $.LineList}}…{{end}}</code></td><td>Each SIP line, in order</td></tr>
        <tr><td><code>$row.UserID</code>, <code>$row.AuthUser</code>, <code>$row.Password</code></td><td>Line credentials</td></tr>
        <tr><td><code>$row.DisplayName</code>, <code>$row.Label</code>, <code>$row.Server</code>, <code>$row.Port</code>, <code>$row.Transport</code></td><td>Line display and server</td></tr>
        <tr><td><code>(index $.Lines 1).Password</code></td><td>A specific line</td></tr>
        <tr><td><code v-pre>{{range $i, $k := index $.Keys "line"}}</code></td><td>BLF / speed-dial keys: <code>$k.ID</code>, <code>$k.Type</code>, <code>$k.Value</code>, <code>$k.Label</code></td></tr>
        <tr><td><code>$.Settings.yealink_time_format</code></td><td>Vendor settings: the built-in defaults, overridden by the device profile's config overrides</td></tr>
      </tbody>
    </table>
    <p>Helpers: <code>isset</code>, <code>truthy</code>, <code>eqs</code>, <code>numlt/numle/numgt/numge</code>,
      <code>add/sub/mul</code>, <code>upper/lower/replace</code>, <code>substr</code>, <code>seq</code>.</p>
  </div>
</template>

<!-- What a device template can use: models.ProvisioningVariables in the API. -->

<style scoped>
.help { font-size: 13px; color: var(--text-main); line-height: 1.6; }
.help p { margin: 0 0 12px; }
.vars { border-collapse: collapse; width: 100%; margin-bottom: 12px; }
.vars td { padding: 6px 8px; border-bottom: 1px solid var(--border-color); vertical-align: top; overflow-wrap: anywhere; }
.vars td:first-child { width: 45%; }
.help code { font-size: 12px; background: var(--bg-app); padding: 1px 4px; border-radius: 3px; }
</style>
