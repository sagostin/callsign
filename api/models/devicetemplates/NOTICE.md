# Device templates imported from FusionPBX

The files under `upstream/` are unmodified copies of provisioning templates
from FusionPBX (https://github.com/fusionpbx/fusionpbx), directory
`resources/templates/provision/`, at commit
`b63d7d1d4ff21268e1e5e68a0e87d128a6e686d9`.

The Original Code is FusionPBX. The Initial Developer of the Original
Code is Mark J Crane <markjcrane@fusionpbx.com>; Copyright (C) 2008-2023,
all rights reserved; see the FusionPBX repository for contributors. The
upstream files, and the templates in `converted/` derived from them, are
covered by the Mozilla Public License Version 1.1; a copy is in
`LICENSE-MPL-1.1.txt`. You may obtain the source of the original files
from the repository above. `fusionpbx_defaults.json` holds the enabled
default provisioning settings from FusionPBX's `app/*/app_config.php`
(credential-like settings excluded).

The rest of CallSign is not covered by the MPL; this notice applies only
to the files in this directory.

## How the templates are built

`tools/convert.py` reads `models.json` (the models to import), copies the
upstream files into `upstream/`, converts the Smarty templates into Go
`text/template` syntax in `converted/`, and writes `manifest.json` with the
upstream commit, the SHA-256 of each converted and raw text, and the
settings each template uses. To refresh:

```sh
git clone --depth 1 https://github.com/fusionpbx/fusionpbx /tmp/fusionpbx
python3 -I tools/convert.py /tmp/fusionpbx .
```

then bump `version` for changed models in `models.json` (and re-run) so
untouched seeded copies get updated on the next start.

Yealink phones read a common `y0000000000XX.cfg` and a per-device
`{$mac}.cfg`. CallSign serves one file per MAC, so the two are joined
(common first, so the per-device values win) with a
`# ---- FusionPBX file: ... ----` separator line.

## Imported models

| Manufacturer | Model | Key | Upstream file(s) |
| --- | --- | --- | --- |
| Yealink | T31G | fusionpbx/yealink/t31g | yealink/t31g/y000000000123.cfg, yealink/t31g/{$mac}.cfg |
| Yealink | T43U | fusionpbx/yealink/t43u | yealink/t43u/y000000000107.cfg, yealink/t43u/{$mac}.cfg |
| Yealink | T46U | fusionpbx/yealink/t46u | yealink/t46u/y000000000108.cfg, yealink/t46u/{$mac}.cfg |
| Yealink | T54W | fusionpbx/yealink/t54w | yealink/t54w/y000000000096.cfg, yealink/t54w/{$mac}.cfg |
| Yealink | T57W | fusionpbx/yealink/t57w | yealink/t57w/y000000000097.cfg, yealink/t57w/{$mac}.cfg |
| Poly | VVX450 | fusionpbx/polycom/vvx450 | polycom/vvx450/{$mac}.cfg |
| Poly | CCX500 | fusionpbx/polycom/ccx500 | polycom/ccx500/{$mac}.cfg |
| Grandstream | GXP21xx | fusionpbx/grandstream/gxp21xx | grandstream/gxp21xx/{$mac}.xml |
| Grandstream | GXP2100 | fusionpbx/grandstream/gxp2100 | grandstream/gxp2100/{$mac}.xml |
| Grandstream | HT802 | fusionpbx/grandstream/ht802 | grandstream/ht802/{$mac}.xml |
| Cisco | SPA504G | fusionpbx/cisco/spa504g | cisco/spa504g/{$mac}.xml |
| Cisco | 8841 (MPP) | fusionpbx/cisco/8841 | cisco/8841/{$mac}.xml |
| Snom | D785 | fusionpbx/snom/D785 | snom/D785/{$mac}.xml |
| Snom | 7xx | fusionpbx/snom/7xx | snom/7xx/{$mac}.xml |
| Fanvil | X4U | fusionpbx/fanvil/x4u | fanvil/x4u/{$mac}.cfg |
| Fanvil | X3U | fusionpbx/fanvil/x3u | fanvil/x3u/{$mac}.cfg |

Not imported: Grandstream GRP26xx (its template rewrites the `$keys`
arrays in place and uses PHP functions the converter does not support).

Fixes applied to upstream text before conversion (also listed per
template in `manifest.json` and in the diff view):

- Yealink T57W: the account 1 block uses `$row` outside any `foreach`
  (a copy/paste slip upstream, which renders empty in FusionPBX); replaced
  with line 1.
- Cisco SPA504G: `$account.2.$display_name` typo; replaced with
  `$account.2.display_name`.

## Variable mapping

Templates receive `models.ProvisioningVariables`. Converted templates
refer to it as `$` so the same expressions work inside `range` blocks.

| FusionPBX (Smarty) | CallSign (Go template) |
| --- | --- |
| `{$mac}`, `$address`, `$device_address` | `{{$.MAC}}` |
| `{$domain_name}` | `{{$.Domain}}` (tenant domain) |
| `$server1_address` | `{{$.Server}}` |
| `$microtime`, `$time` | `{{$.Timestamp.Unix}}` |
| `$device_label`, `$label` | `{{$.DeviceName}}` |
| `$firmware_version` | `{{$.FirmwareVersion}}` |
| `{foreach $lines as $row}` | `{{range $i, $row := $.LineList}}` (ordered by line number) |
| `$account.N.x`, `$user.N.x`, `$lines.N.x` | `(index $.Lines N).X` |
| `$display_name_N`, `$user_id_N`, ... (and line-1 short names) | `(index $.Lines N).X` |
| `$row.line_number` | `$row.LineNumber` |
| `$row.user_id` | `$row.UserID` (extension number, or the line's override) |
| `$row.auth_id` | `$row.AuthUser` |
| `$row.password`, `$row.user_password` | `$row.Password` |
| `$row.display_name` | `$row.DisplayName` (line label, else caller ID name, else extension) |
| `$row.label` | `$row.Label` (line label, else user id) |
| `$row.server_address`, `$row.server_address_primary`, `$row.server.1.address` | `$row.Server` / `(index $row.Servers 1)` (device SIP server, else tenant domain) |
| `$row.server_address_secondary`, `$row.server.2.address` | `$row.SecondaryServer` / `(index $row.Servers 2)` (empty) |
| `$row.outbound_proxy(_primary)` | `$row.OutboundProxy` (device SIP proxy) |
| `$row.outbound_proxy_secondary` | `$row.OutboundProxySecondary` (empty) |
| `$row.sip_port` | `$row.Port` (device SIP port, default 5060) |
| `$row.sip_transport` | `$row.Transport` (device transport, default udp) |
| `$row.register_expires` | `$row.RegisterExpires` (120 s; minutes for Grandstream, like FusionPBX) |
| `$row.shared_line` | `$row.SharedLine` ("shared" for shared lines) |
| `$row.line_keys` | `$row.LineKeys` (empty) |
| `{foreach $keys["line"] as $row}` | `{{range $i, $row := (index $.Keys "line")}}` |
| `$row.device_key_id/type/line/value/label/extension/icon` | `$row.ID/Type/Line/Value/Label/Extension/Icon` |
| `$keys.memory[$n]`, `$memory_key_type_N`, ... | `($.Key "memory" $n).Type` |
| `{foreach $contacts as $row}` | `{{range $i, $row := $.Contacts}}` |
| `{foreach $settings as $row}` | `{{range $i, $row := $.CustomSettings}}` |
| any other `$name` (vendor settings such as `$yealink_codec_pcmu_enable`, `$ntp_server_primary`, `$voicemail_number`) | `$.Settings.name` |

`$.Settings` starts from `fusionpbx_defaults.json`, then the device
profile's NTP server (`ntp_server_primary`), its other settings (below)
and its `config_overrides` JSON (any key, e.g. `{"yealink_time_format": "1"}`) are applied on top.

Keys come from device lines whose type is `blf` or `speed_dial`, then from
the device profile's shared keys, category "line", id = line number (on
Poly, the count of that kind). The type and value are already in the maker's
own form, such as `16` for a Yealink busy lamp (`models/device_keys.go`);
makers it doesn't know get "blf" and "speed dial". Such lines are no longer
emitted as SIP accounts.

Smarty constructs become helper functions (`models.ProvisioningFuncs`):

| Smarty | Go template |
| --- | --- |
| `isset($x)` | `isset X` (non-empty / non-zero) |
| `{if $x}`, `filter_var($x, FILTER_VALIDATE_BOOLEAN)` | `truthy X` ("", "0", "false" are false) |
| `==`, `!=`, `eq`, `neq` | `eqs A B`, `not (eqs A B)` (string compare) |
| `<`, `<=`, `>`, `>=` | `numlt`, `numle`, `numgt`, `numge` |
| `+ - * / %` | `add`, `sub`, `mul`, `div`, `mod` |
| `&&`, `||`, `!` | `and`, `or`, `not` |
| `count($x)` | `len X` |
| `substr($s, a, b)` | `substr S a b` |
| `$x\|upper`, `\|lower`, `\|replace:a:b` | `upper X`, `lower X`, `replace X a b` |
| `{for $i=a to b}` | `{{range $i := seq a b}}` |
| `$row@index`, `$smarty.foreach.n.iteration` | range index / `add $i 1` |
| `[k => v, ...]` | `dict k v ...` |
| `{assign var=x value=e}`, `{$x = e}` | `{{$x := e}}` / `{{$x = e}}` |
| `{break}`, `{literal}`, `{strip}`, `{* *}` | `{{break}}`, verbatim text, dropped, dropped |

Lines that held only Smarty control tags are removed from the output
(`-}}` trims the newline), so rendered configs have fewer blank lines
than FusionPBX output; no setting lines change.

## Device profile settings

A device profile's time zone, language, codecs and so on are turned into
these settings by `models/device_profile_settings.go`. Upstream fixes many
of them in the text, so the fixups marked "device profile" in `models.json`
make those places read a setting and keep upstream's value when it is unset.
Some of the names are CallSign's own (`polycom_dst_start_weekday`,
`grandstream_codec_1`, `spa_vad`, `snom_ringer_volume`, `fanvil_codecs`, ...).

## What does not map

- Phone book contacts (`$contacts`): CallSign does not feed contacts into
  provisioning yet; the loops render nothing.
- Per-device custom settings (`$settings`): empty; use the device
  profile's `config_overrides` instead.
- Secondary servers, secondary outbound proxy, `line_keys`: empty.
- Settings with no FusionPBX default render empty unless set in
  `config_overrides`. Notably: `admin_password`, `admin_name`,
  `http_auth_username/password`, `ldap_*`, `stun_server/port`,
  `dns_server_*`, `outbound_proxy_N_port`, `nway_conference`,
  `project_path`, plus many vendor settings. Credential-like defaults are
  deliberately not shipped.
- Provisioning server URLs: CallSign sets the vendor setting
  (`*_provision_url`, `grandstream_config_server_path`) to the device's own
  address, `/api/provision/{tenant}/{secret}/`. One in `config_overrides`
  wins.
- Firmware URLs come from the version chosen for the phone (System →
  Firmware Updates), and are empty when there is none; again
  `config_overrides` wins. The Poly, Cisco 8841, Fanvil and Snom 7xx
  templates have no place for a single firmware file.
