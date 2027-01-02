# CallSign PBX — Frontend Documentation

## Overview

The CallSign frontend is a **Vue 3 Single-Page Application** built with Vite. It uses vanilla CSS (no Tailwind or component library), Axios for HTTP, and SIP.js for browser calls. It has three portals, and a person's role decides which they can open.

---

## Project Structure

```
ui/
├── index.html            # HTML shell
├── vite.config.js        # Vite configuration (proxies /api to localhost:8080)
├── public/               # Web app manifest, service worker, icons
├── screens/              # Takes the screenshots for the docs
└── src/
    ├── main.js            # Vue app bootstrap
    ├── App.vue            # Root component
    ├── router.js          # Every page, and the guards
    ├── styles/            # Variables, components, layout, forms, sign-in
    ├── services/          # State and logic without a page: api, auth, access, phone, …
    ├── composables/       # use… functions that pages share
    ├── utils/             # Small helpers
    ├── layouts/
    │   └── UserLayout.vue # User portal layout
    ├── components/
    │   ├── layout/        # LayoutShell, Sidebar, TopBar, and menus.js (both admin menus)
    │   ├── common/        # DataTable, DestinationPicker, AskDialog, …
    │   ├── forms/         # FormPage, FormSection, FormField, SaveBar, …
    │   ├── flow/          # The IVR editor and the call map
    │   └── …              # One folder per feature
    └── views/
        ├── auth/          # Signing in
        ├── admin/         # Tenant admin pages
        ├── system/        # System admin pages
        └── user/          # User portal pages
```

---

## Portal Architecture

### User Portal (`/`)

![User portal softphone](screenshots/portal-softphone.png)

Layout: `UserLayout.vue` — A softphone-centric layout with a sidebar navigation and integrated WebRTC dialer. It runs the phone (`services/phone.js`), so calls ring on every page; `CallBar.vue` shows the call outside the dialer.

| Route | View | Description |
|---|---|---|
| `/dialer` (default) | `Softphone.vue` | WebRTC softphone with call controls |
| `/messages` | `admin/Messaging.vue` (shared with the admin page) | Texting inbox for the person's shared and personal numbers; shown only to those with one |
| `/voicemail` | `Voicemail.vue` | Voicemail inbox and playback |
| `/conferences` | `UserConferences.vue` | Personal conference rooms |
| `/fax` | `UserFax.vue` | Fax inbox/outbox with send |
| `/contacts` | `Contacts.vue` | Personal contact directory |
| `/recordings` | `UserRecordings.vue` | Call recordings |
| `/greetings` | `UserGreetings.vue` | Greetings the person made |
| `/history` | `History.vue` | Call history / CDR |
| `/settings` | `UserSettings.vue` | Extension and user settings |

### Tenant Admin Portal (`/t/<tenant id>/admin`)

![Tenant admin dashboard](screenshots/tenant-overview.png)

Layout: `LayoutShell.vue` — sidebar, top bar with the tenant's name, page search and the bell.

The address says which tenant a page is about, so links can be shared and two tabs can show two tenants. Links in the code are written as `/admin/…`, and the router adds the tenant (`services/tenantContext.js`). An `/admin/…` address without one opens the tenant used last.

The menu is `TENANT_MENU` in `components/layout/menus.js`:

| Group | Pages |
|---|---|
| Overview | Dashboard, Operator Panel, Call History, Call Results, Reports |
| Extensions | Extensions, Extension Profiles, Classes of Service, Voicemail, Feature Codes, Speed Dials, Paging |
| Devices | Devices, Signed In, Device Profiles, Device Templates, Provisioning |
| Numbers | Numbers, Number Lists, Call Block |
| Inbound Calls | Call Flows, Time Conditions (with holiday lists), IVR Menus, Ring Groups, Queues, Wallboard, Bridges |
| Outbound Calls | Routing Rules, Account Codes, Own Trunks, Dial Plans, Dial Plan Viewer |
| Communications | Messaging, Messaging Numbers, Chat, Conferences, Fax Server, Call Broadcast, Scheduled Calls |
| Media & Recordings | Call Recordings, Audio |
| Settings | Tenant Settings, Locations, Admin Users, Permission Groups, Audit Log |

A page whose module is turned off for the tenant isn't shown. Tenant Settings is on `SettingsLayout.vue`, a section per `?section=`.

The Call Flows page (`/admin/call-flows`) draws `GET /api/call-map`: every number at once, or one number or item with `?from=number:3`. The graph is built by `models/call_map.go`, which has to follow the same rules as the dialplan, call control and the IVR engine; change it when they change. The browser only lays it out (`utils/flowLayout.js`). `?view=switches` shows the call flows themselves, with the state each is in and a button to switch it (`components/flow/CallFlowSwitches.vue`).

### System Admin Portal (`/system`)

![System admin dashboard](screenshots/system-dashboard.png)

Layout: `LayoutShell.vue` — Same shell as admin but with system-level navigation.

| Route | View | Description |
|---|---|---|
| `/system` | `Admin.vue` | System dashboard (status, stats) |
| `/system/tenants[/new\|/:id]` | `Tenants.vue`, `TenantSetupWizard.vue`, `TenantForm.vue` | Tenant management. A tenant's page is on `SettingsLayout.vue`, a section per `?section=` |
| `/system/tenants/import` | `TenantImport.vue` | Create a tenant from an export file |
| `/system/profiles` | `TenantProfiles.vue` | Plans: limits, features and settings |
| `/system/trunks` | `SystemGateways.vue` | SIP trunk management |
| `/system/trunks/new`, `/system/trunks/:id` | `TrunkForm.vue` | Add or edit a trunk |
| `/system/infrastructure` | `Infrastructure.vue` | Servers and the state of each service |
| `/system/sip-profiles[/:id]` | `SipProfiles.vue`, `SipProfileForm.vue` | SIP profiles: settings, start, stop, restart |
| `/system/acls` | `ACLProfiles.vue` | Access control lists |
| `/system/numbers[/new\|/:id]` | `SystemNumbers.vue`, `SystemNumberForm.vue` | Every number on the server, and which tenant has it |
| `/system/routing` | `SystemRoutes.vue` | Carrier, emergency and global inbound routes, and number lists |
| `/system/call-limits` | `admin/CallLimits.vue` | Limits on tenants' outside calls |
| `/system/call-blocks` | `admin/CallBlock.vue` | Numbers blocked for every tenant |
| `/system/global-dial-plans` | `admin/GlobalDialPlans.vue` | Dial plans for every tenant |
| `/system/audio` | `admin/Audio.vue` | Recordings, music on hold and prompts for every tenant. The tenant's Audio page is the same component |
| `/system/firmware` | `FirmwareUpdates.vue` | Firmware management |
| `/system/provisioning-templates` | `ProvisioningTemplates.vue` | Device provisioning templates |
| `/system/messaging` | `MessagingProviders.vue` | Texting connectors and numbers |
| `/system/ai` | `AIProviders.vue` | Speech providers and language models |
| `/system/logs` | `SystemLogs.vue` | Live logs of FreeSWITCH and the API, and FreeSWITCH commands |
| `/system/audit-log` | `admin/AuditLog.vue` | Who changed what |
| `/system/security` | `SystemSecurity.vue` | Blocked addresses |
| `/system/backups` | `Backups.vue` | Backups and off-site copies |
| `/system/settings` | `SystemSettings.vue` | Email server and templates, defaults for every tenant, countries, single sign-on |
| `/system/settings/countries/new`, `/system/settings/countries/:code` | `CountryForm.vue` | Add a country, or emergency numbers to a built-in one |
| `/system/config-inspector` | `ConfigInspector.vue` | FreeSWITCH config file browser |
| `/system/account` | `admin/MyAccount.vue` | The admin's own password, two-step sign-in and sessions. Tenant admins have it too |

---

## Authentication Flow

### Router Guard (`router.js`)

The Vue Router has a `beforeEach` guard that enforces authentication:

1. **Sign-in pages**: someone signed in already goes to their portal.
2. **Other pages**: someone who isn't signed in goes to the sign-in page for that portal. An admin who has to set up two-step sign-in goes to `/setup-two-step` first.
3. **Roles**:
   - A system admin can't open the user portal, and goes to `/system`
   - A tenant admin can open only their own tenant
   - Others can't open admin or system pages
4. **Permission groups**: a page that isn't open to this admin goes to the first one that is.

Before a tenant page opens, the tenant's modules are loaded (`services/modules.js`).

### Limited admins (`services/access.js`)

A tenant admin in a permission group has some areas only. `can('hours')` says whether they may see an area and `can('hours', 'manage')` whether they may change it; `hasFullAccess()` is for what no group opens. In `menus.js` each tenant page names its `area`; the sidebar, page search and router guard follow it, and a page of an area they only view gets a note and loses its add, save and delete buttons (`.can-only-look` in `layout.css`; `for-managers` hides another button, `for-viewers` keeps one). Give a new page an `area`, and don't request what the area doesn't cover.

### Auth State

In `localStorage`:
- `token` — the access token, good for 15 minutes
- `user` — who is signed in (`{ role, username, ... }`)
- `tenantId`, `tenantName` — the tenant used last. `sessionStorage` has each tab's own

There is no separate refresh token: `services/auth.js` renews the access token shortly before it ends, for as long as the session lives.

---

## API Client (`services/api.js`)

The API client is an Axios instance with the following features:

### Request Interceptor
- Adds `Authorization: Bearer <token>` header from localStorage
- Adds `X-Tenant-ID` with the tenant in the address, except on system pages

### Response Interceptor
- **Auto-unwrap**: Backend responses wrap data in `{ data: [...] }`. The interceptor extracts `response.data = body.data` so views receive the payload directly.
- **Null guard**: Go nil slices serialize as JSON `null`. The interceptor converts `null`/`undefined` to `[]`.
- **Meta preservation**: Sibling fields (e.g., `message`, `box`, `interval`) are stored in `response._meta`.
- **Token refresh**: A 401 renews the token and sends the request again; if that fails, the sign-in page opens.

### API Modules

The file exports an object per area, such as `extensionsAPI`, `queuesAPI`, `liveAPI` or `systemAPI`, with methods like `list()`, `get(id)`, `create(data)`, `update(id, data)` and `delete(id)`. Pages use these rather than calling Axios themselves. The routes behind them are in [API_REFERENCE.md](API_REFERENCE.md).

---

## Real-Time Services

### The bell (`components/NotificationCenter.vue`, `services/bell.js`)

Lists what went wrong lately, from `/api/bell` on a tenant's pages and `/api/system/bell` on the system's. It asks every 20 seconds, so a reload or another server shows the same. What comes in while the page is open also pops up. Opening it marks the alerts as seen.

The Operator Panel and Messaging get their events over connections of their own to `/api/ws/notifications`. After connecting, send the token as the first message: `{"type": "auth", "token": …}`.

### SIP Service (`services/sipService.js`)

The browser phone, built on SIP.js. `services/phone.js` has the portal's one instance of it. It does:
- Registration, over a WebSocket through the website (`/sip`)
- Making and receiving calls
- DTMF tone generation
- Call hold, transfer, mute
- Audio device management
- Call event callbacks for UI state updates

---

## Key Component Patterns

### View Pattern
Most admin/system views follow a consistent pattern:
1. `onMounted()` → Fetch data via API module
2. Table/list display with search/filter
3. A page of its own for create and edit, or a dialog for something small
4. A question before deleting (see [Questions and messages](#questions-and-messages))
5. A toast for success or failure

### Layout Shell
`LayoutShell.vue` provides:
- The sidebar, with the menu of the tenant or system pages (`Sidebar.vue`)
- The top bar, with page search, the bell and the account menu (`TopBar.vue`)
- The page itself, and a responsive layout

### Form Components
Dedicated form views (e.g., `IVRMenuForm.vue`, `QueueForm.vue`, `ExtensionDetail.vue`) handle:
- Both create and edit modes (detected by route params)
- Validation
- What belongs to the item (e.g., queue agents)
- Asking before leaving with unsaved changes

## Styling

Shared looks live in `src/styles/components.css`. A page's own `<style scoped>` only places things; before writing a button, card, table or badge there, use the shared one.

| For | Use |
|---|---|
| Page title and its buttons | `.view-header` with `.header-actions`. One `.btn-primary` a page, the rest `.btn-secondary` |
| Search and filters above a list | `.filter-bar` |
| Figures across the top | `.stats-row` |
| Tabs | `.tabs` with `.tab` |
| Lists | `DataTable`, or a plain table in `.table-wrap`. Row actions are `.btn-link`, in words. On a plain table `v-stack` turns each row into a card on phones |
| States | `StatusBadge`, or `.badge-*`. The word is always there; colour only repeats it |
| Nothing to show | `.empty-state` (with `.card-empty` outside a card), only once loading is done, with the button that adds the first one |
| Create and edit pages | `FormPage`, `FormSection` and `FormField`, with the save bar at the bottom |
| Sign-in pages | `styles/auth.css` |

Colours, spacing and text sizes are the variables in `styles/variables.css`. Use sentence case for text, and `var(--font-mono)` only for what is typed or copied exactly, such as codes and addresses.

Leave out gradients, coloured stripes on edges, icons in tinted squares, a border inside a border, arrows after link text, and subtitles that repeat the title.

Look at a changed page 1440 and 390 pixels wide, with data and without. `ui/screens` takes every page, tab and form at both sizes and lists faults such as a field without a label or a page that scrolls sideways.

## Saving

A form saves with its button, never as fields change. Only a control that does one thing by itself (a row's on/off switch, Do not disturb, Delete) acts at once.

- **A settings section:** `SectionForm` with `useSectionForm`.
- **A page that stays open after saving:** `components/forms/SaveBar.vue` at its foot, with `useUnsavedChanges`. Extension Profile is an example: it sends only what changed.
- **Inherited settings:** `DefaultsForm` for a whole section. Inside a larger form, `useInheritedSettings` keeps the changes: `changes()` gives them for the form's own request, `submit()` saves them one by one, `undo()` drops them.

## Lists

Give `DataTable` `loading`, `empty` (a sentence on what the list is for), `add` with `@add` (the button that makes the first one, left out for people who can't) and `filtered` when a search may be why nothing shows. It spaces the row's action links itself. A page's title is its name in the menu.

## Questions and messages

Don't use the browser's `confirm()`, `alert()` or `prompt()`.

- **Before something that can't be undone:** `if (!(await askFirst('Delete "Sales"? Its number stops working.', 'Delete'))) return`, from `composables/useAsk.js`. The first question is the heading, the rest goes below it, and the button says what happens. It is red with Cancel in focus; pass `{ danger: false }` for something harmless. The page keeps running meanwhile, so read what you need from it before asking.
- **For one line of text:** `askText(title, label, button)`.
- **Leaving a form with changes:** `useUnsavedChanges` asks by itself. A page with its own check uses `askLeave()`.
- **Results and failures:** `inject('toast', null)`, or an error in the form itself.
