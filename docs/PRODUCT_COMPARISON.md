# CallSign compared with Yeastar P-Series and Ringover

**Written 2027-01-01.** What two commercial phone systems offer, what CallSign has for each item, and what would be worth building. It adds to the [feature matrix](FEATURE_PARITY_PLAN.md), which stays the source of truth for CallSign's own status. When the two disagree, the matrix wins.

**Contents**
1. [What the three are](#1-what-the-three-are)
2. [Summary](#2-summary)
3. [Feature by feature](#3-feature-by-feature)
4. [Where CallSign goes further](#4-where-callsign-goes-further)
5. [What to build or improve](#5-what-to-build-or-improve)
6. [Sources and limits](#6-sources-and-limits)

**CallSign's status:** ✅ works end to end · 🟡 partly there · 🔲 a model or page only, not usable · ❌ missing · ⏸ set aside on purpose · — not something CallSign would provide

**The other two columns** show what the maker says it offers. An empty cell means the pages read don't mention it, which isn't proof that it's missing. For Yeastar: **S** every plan, **E** Enterprise and Ultimate, **U** Ultimate only, **+** a paid add-on. For Ringover: **T** from the Talk plan, **B** from Business, **N** from Unified, **X** Enterprise, **+** an add-on. For both, **•** means offered, but the text read doesn't say from which plan.

## 1. What the three are

| | CallSign | Yeastar P-Series | Ringover |
|---|---|---|---|
| Kind of product | Self-hosted phone system for many customers on one install | Phone system for one company each, as an appliance, software or hosted | Hosted service, calls and numbers included |
| Who runs it | The provider (an MSP or operator) | The customer, a partner, or the maker's cloud | The maker |
| Many customers | Tenants on one server, or spread over several | One instance per customer, managed from a central console | One account per customer |
| Price | No licence fee (GPL) | By plan and size, with add-ons. No prices on the pages read | $19, $49 or $69 per user a month with a 12-month commitment, 3 users at least. Enterprise is quoted |
| Carrier | Any SIP trunk, the provider's or the tenant's own | Any SIP trunk, and analog, ISDN or mobile ports on the appliances | Its own. Bringing a carrier is an Enterprise option |
| Stated size | Not measured yet | Software: 10,000 extensions and 1,000 calls at once. Appliances: 20 to 500 users | Not stated |

Yeastar is the closer comparison: a full PBX with desk phones, trunks and admin tools. Ringover is a sales and support tool built around calls, so most of its extra features are about dialing lists, coaching and AI.

## 2. Summary

Of 152 items the two products list, CallSign has 62 working, 36 partly and 1 as a page only. It lacks 51, and 2 aren't its job.

| Area | ✅ | 🟡 | 🔲 | ❌ |
|---|---|---|---|---|
| Calls | 19 | 4 |  | 5 |
| Routing and menus | 8 | 2 |  | 2 |
| Voicemail and fax | 6 | 2 |  |  |
| Call center | 6 | 3 |  | 6 |
| Outbound campaigns | 1 | 1 |  | 5 |
| Messaging | 4 | 1 | 1 | 6 |
| Apps, meetings and contacts | 5 | 5 |  | 7 |
| AI | 3 | 3 |  | 6 |
| Integrations | 1 | 4 |  | 5 |
| Reports | 1 | 1 |  | 4 |
| Security | 4 | 4 |  | 1 |
| Running the system | 4 | 6 |  | 4 |
| **All** | **62** | **36** | **1** | **51** |

- **The core phone system holds up well.** Most gaps in basic calling are small: returning a call to the person who made it, ringing back when a busy colleague is free, moving a call between your own devices.
- **The biggest gaps are around the calls:** ready-made CRM and Microsoft 365 links, chat between colleagues, WhatsApp and web chat, video, native mobile apps.
- **Call centers are close to Yeastar's.** Missing are skills, caller surveys, and alerts when waits get too long.
- **AI is ahead in some places and behind in others.** Transcripts, summaries and live captions work with a choice of providers. There is no AI that answers calls, and no way to ask questions across calls.
- **Much of CallSign hasn't met real phones or carriers yet.** The other two have years of use. The [trial checklist](TRIAL_CHECKLIST.md) matters more than any feature below.

## 3. Feature by feature

### Calls

| Feature | Yeastar | Ringover | CallSign | Notes |
|---|---|---|---|---|
| Transfer, blind and attended | S | • | ✅ | From phones, codes and the web softphone |
| Call waiting, hold | S | • | 🟡 | Desk phones, by device profile. The web softphone takes one call at a time, apart from attended transfers |
| Call parking | S | • | ✅ | Slots with lamps, and a return to whoever parked it |
| Call pickup | S | | ✅ | Group and directed |
| Forwarding: all, busy, no answer, offline | S | • | ✅ | Per extension, profile or tenant |
| Do not disturb | S | • | ✅ | Code, lamp key and portal |
| Snooze, with rules | | • | ✅ | Statuses with a note and an end time, used by call rules |
| Ring groups | S | • | ✅ | At once, in order, random, round robin, or with delays |
| Paging and intercom | S | | ✅ | One-way and two-way. No multicast |
| Speed dial | S | | ✅ | Company lists |
| Dial by name | S | | 🟡 | By a code. Not yet a menu option, and names are spoken, not recorded |
| Call flip: move a live call to another of your devices | S | • | ❌ | Parking and picking up does it today |
| Returning callers reach whoever called them (AutoCLIP) | S | | ❌ | |
| Ring back when a busy colleague is free (camp-on) | S | | ❌ | |
| Boss and secretary | S | | 🟡 | Call rules, lamp keys and pickup cover most of it. No single setup |
| Hot desking | S | | ✅ | `*50` and `*51` |
| Distinctive ringtone | S | | 🟡 | By group, number and caller. The sound itself is set in the phone's template |
| Lamp (BLF) and function keys | S | | ✅ | Extensions, parking, do not disturb, forward, call flows. Not yet tried on real phones |
| One extension on several phones and apps | S | • | ✅ | All ring together |
| Music on hold, playlists | S | • | ✅ | |
| Music on hold from a live stream | S | | ❌ | |
| Company's own prompts and greetings | S | • | ✅ | Upload, record or have a voice read them |
| Emergency calls and notifications | S | | ✅ | Locations, own trunks, email and text alerts |
| Conference rooms | S | • | ✅ | Audio |
| PIN list or account codes | • | | ✅ | Checked against a list or an outside system |
| Call recording, automatic or on demand | S | T | ✅ | No pause for card numbers |
| Listen, whisper, join | S | B | ✅ | Codes and the operator panel |
| Extra calls through the mobile network when data is poor | | • | ❌ | Needs a native app |

### Routing and menus

| Feature | Yeastar | Ringover | CallSign | Notes |
|---|---|---|---|---|
| Menus (IVR), several levels | S | T | ✅ | Visual editor |
| Drag-and-drop call flow designer | U | | ✅ | The same editor: conditions, web requests, texts, spoken text |
| Route from your own data (webhooks) | U | B | ✅ | The menu's web request step |
| Ask the caller for a code in a menu | | • | ✅ | |
| Business hours, holidays, time zones | S | T | ✅ | |
| Routing by caller or number called | S | • | ✅ | Caller rules per number |
| Route by phonebook match | E | | 🟡 | Call rules can ask whether the caller is a contact. Numbers can't yet |
| Return callers to the last agent they spoke to | | • | ❌ | |
| Number portability, buying numbers | | • | — | Done with the carrier |
| Show the number nearest to the person called | | X+ | 🟡 | Rules choose a number by tag or number list. Nothing matches area codes by itself |
| Outbound routes and caller ID | S | • | ✅ | Ordered rules for the provider and each tenant |
| Block list | • | • | ✅ | In, out or both, per tenant and for everyone |
| Allow list | • | • | ❌ | Callers who always get through |

### Voicemail and fax

| Feature | Yeastar | Ringover | CallSign | Notes |
|---|---|---|---|---|
| Voicemail, and by email | S | • | ✅ | |
| Group voicemail | S | | 🟡 | A mailbox can have an on-call list. No mailbox shared by a group in the portal |
| Urgent messages call or text someone | S | | ✅ | On-call list with turns and rounds |
| Voicemail announcement | E | | ✅ | Taken to mean a message played without recording one: a menu plays it and hangs up |
| Voicemail transcripts | E+ | • | ✅ | |
| Fax by email and web, cover page | E | • | ✅ | Fax boxes, previews, retries |
| T.38 | S | | ✅ | Learns what works per number. Not yet tried with a real carrier |
| Links to outside fax services | • | | 🟡 | Through the API and webhooks |

### Call center

| Feature | Yeastar | Ringover | CallSign | Notes |
|---|---|---|---|---|
| Queues, strategies, announcements | S | B | ✅ | Nine strategies, position and estimated wait |
| Queue callback | E | • | ✅ | |
| Skill-based routing | E | | 🟡 | Agent tiers only, no named skills |
| Priority callers jump the queue | | • | ❌ | |
| Queue panel for agents | E | | 🟡 | The operator panel and wallboard are for admins. Agents sign in and out from the portal or a code |
| Live wallboard | E | • | ✅ | Callers, agents, longest wait, callbacks |
| Public link for a wall screen | U | | ❌ | |
| Service level (SLA) and alerts | E | | 🟡 | "Answered within" is in the queue report. Not on the wallboard, and no alerts |
| Caller survey after the call | E | • | ❌ | |
| Time after a call, missed-call delays | | • | ✅ | |
| Queue and agent reports | E | B | ✅ | Calls an agent let ring aren't counted for each agent |
| Result of a call (disposition) and tags | • | • | ❌ | |
| Notes on a call | E | • | ❌ | |
| Call scripts | | • | ❌ | |
| Call history step by step | E | • | ✅ | Call journey |

### Outbound campaigns

| Feature | Yeastar | Ringover | CallSign | Notes |
|---|---|---|---|---|
| Play a message to a list (agentless) | + | • | ✅ | Call Broadcast: hours, retries, opt-out. No answering machine detection |
| Power and progressive dialer | + | B | ❌ | |
| Parallel dialer | | + | ❌ | Dropped calls are limited by law in many places |
| Do-not-call list | + | | 🟡 | Broadcast opt-outs and call blocks |
| Campaign wallboard, agent inbox, scheduled callback | + | + | ❌ | |
| Voicemail drop | | • | ❌ | |
| Task list | | • | ❌ | |

### Messaging

| Feature | Yeastar | Ringover | CallSign | Notes |
|---|---|---|---|---|
| Text messages and pictures | E | T | ✅ | |
| Shared inbox, assign and resolve | E | • | ✅ | |
| Personal numbers | | B | ✅ | |
| Team chat | S | • | 🔲 | An admin page with threads and rooms. Nothing in the user portal |
| WhatsApp, Facebook | E | N | ❌ | |
| Instagram, shared email, Google reviews | | N | ❌ | |
| Live chat on a website | E | | ❌ | A channel type exists in the code only |
| Bulk texts | • | • | ❌ | Needs sender registration in North America |
| Automatic text after a missed call | • | | ❌ | A menu can send a text today |
| Messages that go to a queue | • | | 🟡 | Inbox members claim them. No automatic assignment |
| Message flow designer | U | | ❌ | |
| Message API | S | • | ✅ | Pictures can't be sent through it yet |

### Apps, meetings and contacts

| Feature | Yeastar | Ringover | CallSign | Notes |
|---|---|---|---|---|
| Web softphone | S | T | ✅ | |
| Desktop app | S | • | ✅ | The portal, installed from the browser |
| iPhone and Android apps | S | • | 🟡 | The portal installs and rings by notification. No native app |
| Browser extension, click to call | S | T | 🟡 | From history and contacts. No extension and no `tel:` links |
| Call button for a website | | • | ❌ | |
| Presence, own status messages | S | | ✅ | |
| Operator panel | • | | ✅ | |
| Desk phone control from the computer | S | | 🟡 | Places calls on your own phone. Can't answer or hold on it |
| Windows dialing driver (TAPI) | S | | ❌ | |
| Personal contacts | S | • | ✅ | |
| Company contacts | S | • | 🟡 | Users see them, but there's no admin page or import. They are added through the API |
| Several phonebooks with their own access | E | | ❌ | |
| Phonebook on desk phones (LDAP or XML) | S | | ❌ | |
| Contacts from a database (SQL, LDAP) | E | | ❌ | |
| Video calls and meetings, screen sharing | U | N | ❌ | |
| Door phone video | • | | 🟡 | Door phones ring extensions. No picture |
| Developer kit for your own app | U | • | ❌ | |

### AI

| Feature | Yeastar | Ringover | CallSign | Notes |
|---|---|---|---|---|
| Recording transcripts and summaries | E+ | T | ✅ | Each side named, own templates |
| Live transcripts | E+ | • | ✅ | Captions in the softphone and operator panel |
| Text to speech for prompts | E | • | ✅ | Several providers, with a limit per tenant |
| Sentiment | E+ | | 🟡 | A summary template can ask for it. No report uses it |
| AI receptionist | E+ | • | ❌ | |
| Connector for AI assistants (MCP) | E | • | ❌ | |
| Live call audio to another system | U | | 🟡 | Built for captions. Not offered to outsiders |
| Ask questions across calls | | B | ❌ | |
| CRM filled in from the call | | B | ❌ | |
| Suggested replies to texts | | B | ❌ | |
| Live coaching, role play, scorecards | | • | ❌ | |
| Topics found in calls | | • | 🟡 | A summary template can list them. No trends |

### Integrations

| Feature | Yeastar | Ringover | CallSign | Notes |
|---|---|---|---|---|
| API and webhooks | S | • | ✅ | Scoped keys, signed events, polling or a stream. Call records can't be read through it yet |
| Ready-made CRM links | E | B | ❌ | |
| Helpdesk links | E | B | ❌ | |
| Template for any CRM with an API | E | | 🟡 | Connectors send signed requests. No contact lookup or call logging |
| Caller's record pops up | S | • | ❌ ⏸ | Deferred 2026-12-25 |
| Microsoft Teams, Outlook | E | | ❌ | |
| Single sign-on | E | T | 🟡 | OpenID Connect for admins (Microsoft, Google, Okta). Not for the portal, and no SAML |
| Users created from Microsoft, Google or Active Directory | E | | ❌ | |
| Hotel module | + | | 🟡 | Wake-up calls, renames and resets are general features. No room or housekeeping screens |
| Hotel PMS | + | | 🟡 | API and webhooks, no ready-made link |

### Reports

| Feature | Yeastar | Ringover | CallSign | Notes |
|---|---|---|---|---|
| Call records and basic reports | S | T | ✅ | With CSV |
| Call quality | S | | 🟡 | MOS, loss and delay from the caller's side. No jitter |
| Custom reports | E | + | ❌ | |
| Dashboards you arrange yourself | U | + | ❌ | |
| Reports by email on a schedule | | • | ❌ | |
| Call costs, rates and balances | E | | ❌ | Records carry what a billing system needs |

### Security

| Feature | Yeastar | Ringover | CallSign | Notes |
|---|---|---|---|---|
| Encrypted calls (TLS, SRTP) | S | | 🟡 | The browser phone is always encrypted. Desk phones can use it, but that hasn't been checked |
| Automatic blocking of attackers | S | | ✅ | |
| Shared list of known attackers | S | | ❌ | |
| Allow or block by country | S | | 🟡 | Calls out by class and rule. No blocking of sign-ins by country |
| Limit on how often an extension calls out | S | | 🟡 | Calls at once are limited. Nothing stops a burst of calls or its cost |
| Two-step sign-in | S | | ✅ | |
| Password rules | S | | 🟡 | At least 8 characters. Nothing to set |
| Roles and permissions | S | • | ✅ | 16 areas: none, view or manage |
| Audit log | S | | ✅ | |

### Running the system

| Feature | Yeastar | Ringover | CallSign | Notes |
|---|---|---|---|---|
| Automatic phone setup | S | | 🟡 | 16 templates from six makers, not tried on real phones. Yeastar says over 500 phones |
| Certified carriers | S | — | ❌ | Yeastar says over 210. CallSign needs its first |
| Phone setup through a proxy on site | S | | ❌ | |
| Import extensions from a file | • | • | 🟡 | The setup wizard makes up to 500 at once. No import |
| Backup and restore | S | — | ✅ | Encrypted, with off-site copies and a checked restore |
| Recordings archived elsewhere | E | | 🟡 | In the off-site backups. No separate archive to browse |
| Standby server | S | — | 🟡 | An admin makes it take over. Not tried on real machines |
| Takeover without an admin | + | — | ❌ | Next step in [multi-server](MULTI_SERVER_DESIGN.md) |
| Manage many customers in one place | S | | ✅ | Tenants |
| Share trunks between customers | S | — | ✅ | |
| Alerts about system events | S | | 🟡 | Server trouble, storage and emergency calls. Not trunks going down or attacks |
| Monitoring by SNMP or similar | S | — | ❌ | |
| Own domain with automatic certificate | • | | ✅ | For each tenant |
| Remote access without opening ports | S | — | — | For boxes in an office. CallSign runs on a public server |
| Analog, ISDN and mobile ports | S | | 🟡 | Through gateways. Not tried on a real one |

## 4. Where CallSign goes further

Compared with what the other two publish:

- **One install for many customers,** with plans, limits, locks and a full export of any one tenant.
- **No licence, and the source is open.** The call center, recording, AI and fax cost nothing extra. AI providers and carriers bill directly.
- **Any AI provider,** the system's or the tenant's own, including one on your own server. A tenant can be kept off outside providers altogether.
- **Routing you can see.** Ordered rules for the provider and the tenant, a "try a number" check, and a viewer that explains the path a call takes.
- **Fax:** delivery that learns per number, retries, signed webhooks and an API.
- **Emergency calls:** locations, trunks by place, who was told, and blocks that lift after a call.
- **Number lists and account codes** checked by an outside system.

## 5. What to build or improve

Ordered by what it gives a provider's customers for the work. **Size** is relative: S, M or L.

### First: small gaps people notice

| # | What | Size | Why |
|---|---|---|---|
| 1 | **Company contacts page,** with CSV import, and the same list on desk phones | M | Users already see these contacts, but no admin can add one. Both products have it |
| 2 | **Import extensions from a CSV** | S | Every move from another system needs it. Account codes and blocks already import |
| 3 | **Toll-fraud guard:** limits per hour or day on outside and international calls, with an alert and a stop | M | One stolen password can cost more than a year of service. Emergency calls stay exempt |
| 4 | **Service level on the wallboard, with alerts** | S | The report already works it out |
| 5 | **Alerts when a trunk goes down or an attack is blocked** | S | The email alerts exist for servers |
| 6 | **Return callers to the person who called them,** and to the last agent | M | Call records already hold the answer |
| 7 | **Notes, tags and a result on each call** | M | Needed before surveys, scripts or useful CRM links |

### Next: closes the gap for call centers and offices

| # | What | Size | Why |
|---|---|---|---|
| 8 | Priority callers, and named skills for agents | M | |
| 9 | Caller survey after a call | M | The menu engine can ask the questions |
| 10 | Automatic text after a missed call | S | Popular with small offices. Must respect opt-outs |
| 11 | Reports by email on a schedule | S | |
| 12 | Team chat in the portal | L | Either finish it or take the Chat page out of the admin menu until then |
| 13 | Call records in the public API | S | Already on the list. Billing and CRM links need it |
| 14 | Single sign-on for the portal, and users created from a directory | M | |
| 15 | Ring back when free, and moving a call between your own devices | M | |

### Later: each needs a decision first

| # | What | Size | To decide |
|---|---|---|---|
| 16 | **AI receptionist** | L | Both products lead with it. Live audio, speech and language model profiles are already here. Cost, limits and handing over to a person need a design |
| 17 | **Connector for AI assistants (MCP)** over the public API | S–M | What an assistant may read, and for which tenant |
| 18 | One CRM link, as a template others can follow | L | Which CRM first. Screen pops are deferred and belong with this |
| 19 | WhatsApp, then web chat | L | Whether customers ask. The shared inbox would take them |
| 20 | Native mobile apps | L | The strongest gap in daily use. Try the installed portal on real phones first |
| 21 | Microsoft Teams | L | Whether customers ask |
| 22 | Call costs and rates | M | Or leave it to billing systems, which get every call already |
| 23 | Power dialer | L | Rules on sales calls differ by country |
| 24 | Video meetings | L | Most offices already have one. Low value for the work |

**Not worth copying:** the Windows dialing driver, role play and sales coaching, review management, appliance hardware, and dialing several people at once.

**Before all of it:** a trial with a real carrier and real phones ([checklist](TRIAL_CHECKLIST.md)). Trust in automatic phone setup, carriers, encryption and standby is the widest gap, and more features don't close it.

## 6. Sources and limits

Read on 2027-01-01:

- Yeastar: [P-Series page](https://www.yeastar.com/p-series-pbx-system/) and [datasheet](https://www.yeastar.com/download/P_Series/Yeastar_P-Series_PBX_System_Datasheet_en.pdf) (dated 2026-12-24), which has the plan table.
- Ringover: [product](https://www.ringover.com/ringover-product), [features](https://www.ringover.com/features) and [pricing](https://www.ringover.com/pricing) pages.

What this can't tell you:

- **Neither product was tried.** Their columns are their own claims.
- **Ringover's plan table** shows its ticks as pictures, so only what its plan summaries say has a plan here. The rest is marked •, as are Yeastar features its page lists but its plan table doesn't.
- **Left out because the pages don't explain them:** Yeastar's Data Connector, Split DNS and Network Drive.
- CallSign's column comes from the feature matrix and a search of the code. Nothing was tested again for this page.
- Plans and prices change. Check them before quoting this page.

Product names belong to their owners. CallSign has no connection with either company.
