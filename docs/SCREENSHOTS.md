# CallSign PBX — Screenshot Tour

A walk through the three portals. Every screen below was captured from a
development build with a fictional demo tenant ("Harbour Dental Group"), so
names, numbers and call records are sample data.

- [Sign in](#sign-in)
- [User portal](#user-portal)
- [Tenant admin](#tenant-admin)
  - [Dashboard and operator panel](#dashboard-and-operator-panel)
  - [Extensions and devices](#extensions-and-devices)
  - [Call routing](#call-routing)
  - [Call features](#call-features)
  - [Hospitality](#hospitality)
  - [Fax](#fax)
  - [Voicemail, call history and reports](#voicemail-call-history-and-reports)
  - [Tenant settings and audit](#tenant-settings-and-audit)
- [System admin](#system-admin)

---

## Sign in

Users sign in with their extension (or email) and PIN; admins use a separate
portal.

| User portal | Admin portal |
|---|---|
| ![User portal sign-in](screenshots/login-portal.png) | ![Admin portal sign-in](screenshots/login-admin.png) |

---

## User portal

The portal each staff member uses day to day. It opens on the browser
softphone.

### Softphone

Dial pad, recent calls with one-click redial, presence status, queue login,
and a picker for which device (browser, desk phone or app) places the call.

![Softphone](screenshots/portal-softphone.png)

### Voicemail

Messages with caller, number and transcription, split into new and saved.

![Voicemail](screenshots/portal-voicemail.png)

### Call history and contacts

| Call history | Contacts and company directory |
|---|---|
| ![Call history](screenshots/portal-history.png) | ![Contacts](screenshots/portal-contacts.png) |

### Conferences, greetings and settings

| My conferences | Voicemail greetings (text-to-speech or recorded) |
|---|---|
| ![My conferences](screenshots/portal-conferences.png) | ![Voicemail greetings](screenshots/portal-greetings.png) |

![User settings](screenshots/portal-settings.png)

---

## Tenant admin

Everything one customer's administrator manages. A system admin can enter
any tenant from the tenant switcher at the top of the page.

### Dashboard and operator panel

The dashboard shows live calls, registrations and alerts, plus a setup
checklist that flags what still needs doing (unrouted numbers, missing caller
ID, no E911 address, and so on).

![Tenant dashboard](screenshots/tenant-overview.png)

The operator panel shows every extension's live state for receptionists.

![Operator panel](screenshots/tenant-operator-panel.png)

### Extensions and devices

| Extensions | Extension detail |
|---|---|
| ![Extensions](screenshots/tenant-extensions.png) | ![Extension detail](screenshots/tenant-extension-detail.png) |

| Device templates | Provisioning |
|---|---|
| ![Device templates](screenshots/tenant-device-templates.png) | ![Provisioning](screenshots/tenant-provisioning.png) |

### Call routing

| Phone numbers (DIDs) | Number detail, with fax detection |
|---|---|
| ![Call routing](screenshots/tenant-routing.png) | ![Number detail](screenshots/tenant-number-detail.png) |

The Call Flows page draws where calls go from what is configured, for every
number at once or for one number or item.

| Call flows, all numbers | Call flow of one number |
|---|---|
| ![Call flows for all numbers](screenshots/tenant-call-flows.png) | ![Call flow of one number](screenshots/tenant-call-flows-number.png) |

| Routing debugger | Call block |
|---|---|
| ![Routing debugger](screenshots/tenant-routing-debug.png) | ![Call block](screenshots/tenant-call-block.png) |

| Time conditions | Schedules |
|---|---|
| ![Time conditions](screenshots/tenant-time-conditions.png) | ![Schedules](screenshots/tenant-schedules.png) |

### Call features

IVR menus are built in a visual editor.

| IVR menus | IVR editor |
|---|---|
| ![IVR menus](screenshots/tenant-ivr.png) | ![IVR editor](screenshots/tenant-ivr-form.png) |

| Queues | Queue settings |
|---|---|
| ![Queues](screenshots/tenant-queues.png) | ![Queue settings](screenshots/tenant-queue-form.png) |

| Ring groups | Ring group settings |
|---|---|
| ![Ring groups](screenshots/tenant-ring-groups.png) | ![Ring group settings](screenshots/tenant-ring-group-form.png) |

| Conferences | Paging groups |
|---|---|
| ![Conferences](screenshots/tenant-conferences.png) | ![Paging groups](screenshots/tenant-paging.png) |

| Feature codes | Music on hold |
|---|---|
| ![Feature codes](screenshots/tenant-feature-codes.png) | ![Music on hold](screenshots/tenant-music-on-hold.png) |

### Hospitality

Room status for housekeeping, and wake-up calls that ring once, daily or on weekdays.

| Room status | Wake-up calls |
|---|---|
| ![Hospitality room status](screenshots/tenant-hospitality.png) | ![Wake-up calls](screenshots/tenant-wake-up-calls.png) |

![Schedule a wake-up call](screenshots/tenant-wake-up-call-form.png)

### Fax

Fax boxes with inbox, sent items, delivery and email-to-fax settings.

| Fax server | Fax box settings |
|---|---|
| ![Fax server](screenshots/tenant-fax.png) | ![Fax box settings](screenshots/tenant-fax-box.png) |

### Voicemail, call history and reports

| Voicemail manager | Call detail records |
|---|---|
| ![Voicemail manager](screenshots/tenant-voicemail.png) | ![Call detail records](screenshots/tenant-cdr.png) |

![Reports and analytics](screenshots/tenant-reports.png)

### Tenant settings and audit

| Tenant settings | Audit log |
|---|---|
| ![Tenant settings](screenshots/tenant-settings.png) | ![Audit log](screenshots/tenant-audit-log.png) |

---

## System admin

The operator's view across every tenant and the FreeSWITCH infrastructure.

![System dashboard](screenshots/system-dashboard.png)

### Tenants

| Tenants | New tenant wizard |
|---|---|
| ![Tenants](screenshots/system-tenants.png) | ![New tenant wizard](screenshots/system-tenant-wizard.png) |

![Tenant profiles](screenshots/system-profiles.png)

### Infrastructure

| Infrastructure | SIP profiles |
|---|---|
| ![Infrastructure](screenshots/system-infrastructure.png) | ![SIP profiles](screenshots/system-sip-profiles.png) |

| Trunks | System routing and number pool |
|---|---|
| ![Trunks](screenshots/system-trunks.png) | ![System routing](screenshots/system-routing.png) |

| Live FreeSWITCH console and logs | Config inspector |
|---|---|
| ![System logs](screenshots/system-logs.png) | ![Config inspector](screenshots/system-config-inspector.png) |

### Devices, media, security and settings

| Provisioning templates | System sounds |
|---|---|
| ![Provisioning templates](screenshots/system-provisioning-templates.png) | ![System sounds](screenshots/system-sounds.png) |

| Security (fail2ban and banned IPs) | Global settings |
|---|---|
| ![Security](screenshots/system-security.png) | ![Global settings](screenshots/system-settings.png) |
