# CallSign compared with Yeastar, Ringover, UniFi Talk and RingCentral

**Written 2027-01-01.** What four commercial phone systems offer, what CallSign has for each item, and what would be worth building. It adds to the [feature matrix](FEATURE_PARITY_PLAN.md), which stays the source of truth for CallSign's own status. When the two disagree, the matrix wins.

**Contents**
1. [What they are](#1-what-they-are)
2. [Summary](#2-summary)
3. [Feature by feature](#3-feature-by-feature)
4. [Where CallSign goes further](#4-where-callsign-goes-further)
5. [What to build or improve](#5-what-to-build-or-improve)
6. [Sources and limits](#6-sources-and-limits)

**CallSign's status:** ✅ works end to end · 🟡 partly there · 🔲 a model or page only, not usable · ❌ missing · ⏸ set aside on purpose · — not something CallSign would provide

**The other columns** show what the makers say they offer. An empty cell means the pages read don't mention it, which isn't proof that it's missing. **•** means offered, without the plan being clear, and **+** is a paid add-on.

| | Plan letters |
|---|---|
| Yeastar P-Series | **S** every plan · **E** Enterprise and Ultimate · **U** Ultimate only |
| Ringover | **T** from Talk · **B** from Business · **N** from Unified · **X** Enterprise |
| UniFi Talk | **R** the Pro number plan only |
| RingCentral (RingEX) | **C** from Core · **A** from Advanced · **U** Ultra |

## 1. What they are

| | Kind of product | Price stated | Carrier |
|---|---|---|---|
| **CallSign** | Self-hosted phone system for many customers on one install, run by a provider | No licence fee (GPL) | Any SIP trunk, the provider's or the tenant's own |
| **Yeastar P-Series** | Phone system for one company each, as an appliance, software or hosted. A central console manages many | By plan and size, with add-ons. No prices on the pages read | Any SIP trunk, and analog, ISDN or mobile ports on appliances |
| **Ringover** | Hosted sales and support calling | $19, $49 or $69 per user a month on a 12-month commitment, 3 users at least | Its own. Your own carrier is an Enterprise option |
| **UniFi Talk** | Phone app on a UniFi console in the customer's office, with its own phones | Internal calls free. Per number: about $10 (Plus) or $25 (Pro) a month in the US | Its own in the US, Canada and UK, or any SIP trunk on unlocked phones |
| **RingCentral RingEX** | Hosted phone, chat and meetings | $20, $25 or $35 per user a month paid yearly | Its own |

What each one teaches:

- **Yeastar** is the closest match: a full PBX with desk phones, trunks and admin tools.
- **RingCentral** is a common choice in North America. Chat, meetings, mobile apps, Teams and AI notes come with the cheapest plan. Automatic recording, listening in, fax, CRM links and roles need the next one up. Queue callback and shared text inboxes cost extra, and CallSign has both.
- **UniFi Talk** has the fewest features and the easiest setup: plug a phone in and it works. Many small offices already run the network gear.
- **Ringover** is built for sales and support teams. Most of its extras are dialing lists, coaching and AI.

## 2. Summary

Of 168 items the four products list between them, CallSign has 76 working, 36 partly and 1 as a page only. It lacks 53, and 2 aren't its job.

| Area | ✅ | 🟡 | 🔲 | ❌ |
|---|---|---|---|---|
| Calls | 20 | 6 |  | 7 |
| Routing and menus | 8 | 3 |  | 2 |
| Voicemail and fax | 6 | 2 |  |  |
| Call center | 12 | 2 |  | 1 |
| Outbound campaigns | 1 | 1 |  | 5 |
| Messaging | 6 | 1 | 1 | 8 |
| Apps, meetings and contacts | 7 | 4 |  | 9 |
| AI | 3 | 3 |  | 7 |
| Integrations | 1 | 4 |  | 5 |
| Reports | 1 | 2 |  | 4 |
| Security | 5 | 3 |  | 1 |
| Running the system | 6 | 5 |  | 4 |
| **All** | **76** | **36** | **1** | **53** |

- **The core phone system holds up well.** Most gaps in basic calling are small: ringing back when a busy colleague is free, moving a call between your own devices.
- **The biggest gaps are around the calls:** ready-made CRM and Microsoft 365 links, chat between colleagues, WhatsApp and web chat, video, native mobile apps.
- **Call centers hold up well**, with skills, priorities and caller surveys.
- **AI is ahead in some places and behind in others.** Transcripts, summaries and live captions work with a choice of providers. There is no AI that answers calls, and no way to ask questions across calls. Three of the four now sell an AI receptionist.
- **Much of CallSign hasn't met real phones or carriers yet.** The others have years of use. The [trial checklist](TRIAL_CHECKLIST.md) matters more than any feature below.

## 3. Feature by feature

### Calls

| Feature | Yeastar | Ringover | UniFi Talk | RingCentral | CallSign | Notes |
|---|---|---|---|---|---|---|
| Transfer, blind and attended | S | • | • | | ✅ | From phones, codes and the web softphone |
| Call waiting, hold | S | • | • | | 🟡 | Desk phones, by device profile. The web softphone takes one call at a time, apart from attended transfers |
| Call parking | S | • | • | • | ✅ | Slots with lamps, and a return to whoever parked it |
| Call pickup | S | | | | ✅ | Group and directed |
| Forwarding: all, busy, no answer, offline | S | • | • | | ✅ | Per extension, profile or tenant |
| Do not disturb | S | • | • | | ✅ | Code, lamp key and portal |
| Snooze, with rules | | • | | | ✅ | Statuses with a note and an end time, used by call rules |
| Ring groups | S | • | • | | ✅ | At once, in order, random, round robin, or with delays |
| Paging and intercom | S | | • | | ✅ | One-way and two-way. No multicast |
| Speed dial | S | | | | ✅ | Company lists |
| Dial by name | S | | | | 🟡 | By a code. Not yet a menu option, and names are spoken, not recorded |
| Call flip: move a live call to another of your devices | S | • | | | ❌ | Parking and picking up does it today |
| Returning callers reach whoever called them (AutoCLIP) | S | | | | ✅ | Per number, with a time limit and, if wanted, hours. Also who last took their call |
| Ring back when a busy colleague is free (camp-on) | S | | | | ❌ | |
| Boss and secretary | S | | | | 🟡 | Call rules, lamp keys and pickup cover most of it. No single setup |
| Hot desking | S | | | A | ✅ | `*50` and `*51` |
| Distinctive ringtone | S | | | | 🟡 | By group, number and caller. The sound itself is set in the phone's template |
| Lamp (BLF) and function keys | S | | | | ✅ | Extensions, parking, do not disturb, forward, call flows. Not yet tried on real phones |
| One extension on several phones and apps | S | • | • | C | ✅ | All ring together |
| Music on hold, playlists | S | • | • | | ✅ | |
| Music on hold from a live stream | S | | | | ❌ | |
| Company's own prompts and greetings | S | • | • | | ✅ | Upload, record or have a voice read them |
| Emergency calls and notifications | S | | • | C | ✅ | Locations, own trunks, email and text alerts |
| Conference rooms | S | • | • | C | ✅ | Audio |
| PIN list or account codes | • | | | | ✅ | Checked against a list or an outside system |
| Call recording, automatic or on demand | S | T | • | C | ✅ | No pause for card numbers |
| Listen, whisper, join | S | B | | A | ✅ | Codes and the operator panel |
| Extra calls through the mobile network when data is poor | | • | | | ❌ | Needs a native app |
| Shared lines on several phones | | | | C | 🟡 | One extension rings several phones, with lamps. A call held on one can't be picked up on another with the same key; parking does that |
| Choose the number to show before calling | | • | • | | 🟡 | By a code for each number. The softphone has no choice |
| Name looked up from the number (CNAM) | | | R | | ❌ | The name the carrier sends is shown |
| Background noise removed | | | • | C | ❌ | Browsers usually apply their own in the softphone |
| Push to talk | | | | + | ❌ | |

### Routing and menus

| Feature | Yeastar | Ringover | UniFi Talk | RingCentral | CallSign | Notes |
|---|---|---|---|---|---|---|
| Menus (IVR), several levels | S | T | • | C | ✅ | Visual editor |
| Drag-and-drop call flow designer | U | | • | | ✅ | The same editor: conditions, web requests, texts, spoken text |
| Route from your own data (webhooks) | U | B | | | ✅ | The menu's web request step |
| Ask the caller for a code in a menu | | • | | | ✅ | |
| Business hours, holidays, time zones | S | T | | | ✅ | |
| Routing by caller or number called | S | • | | | ✅ | Caller rules per number |
| Route by phonebook match | E | | | | 🟡 | Call rules can ask whether the caller is a contact. Numbers can't yet |
| Return callers to the last agent they spoke to | | • | | | ✅ | Per queue. The caller keeps their place if that agent doesn't answer |
| Number portability, buying numbers | | • | • | C | — | Done with the carrier |
| Show the number nearest to the person called | | X+ | | | 🟡 | Rules choose a number by tag or number list. Nothing matches area codes by itself |
| Outbound routes and caller ID | S | • | • | C | ✅ | Ordered rules for the provider and each tenant |
| Block list | • | • | • | | ✅ | In, out or both, per tenant and for everyone |
| Allow list | • | • | | | ❌ | Callers who always get through |
| Sites with their own hours, numbers and admins | | X | | A | 🟡 | Locations hold emergency details, and tags steer routing. No site-level hours or admins |

### Voicemail and fax

| Feature | Yeastar | Ringover | UniFi Talk | RingCentral | CallSign | Notes |
|---|---|---|---|---|---|---|
| Voicemail, and by email | S | • | • | C | ✅ | |
| Group voicemail | S | | | | 🟡 | A mailbox can have an on-call list. No mailbox shared by a group in the portal |
| Urgent messages call or text someone | S | | | | ✅ | On-call list with turns and rounds |
| Voicemail announcement | E | | | | ✅ | Taken to mean a message played without recording one: a menu plays it and hangs up |
| Voicemail transcripts | E+ | • | | C | ✅ | |
| Fax by email and web, cover page | E | • | | A | ✅ | Fax boxes, previews, retries |
| T.38 | S | | | | ✅ | Learns what works per number. Not yet tried with a real carrier |
| Links to outside fax services | • | | | | 🟡 | Through the API and webhooks |

### Call center

| Feature | Yeastar | Ringover | UniFi Talk | RingCentral | CallSign | Notes |
|---|---|---|---|---|---|---|
| Queues, strategies, announcements | S | B | • | C | ✅ | Nine strategies, position and estimated wait |
| Queue callback | E | • | | + | ✅ | |
| Skill-based routing | E | | | | ✅ | Named skills, and a wait before other agents are rung |
| Priority callers jump the queue | | • | | | ✅ | By number, caller or menu key |
| Queue panel for agents | E | | • | | 🟡 | The operator panel and wallboard are for admins. Agents sign in and out from the portal or a code |
| Live wallboard | E | • | | + | ✅ | Callers, agents, longest wait, callbacks |
| Public link for a wall screen | U | | | | ❌ | |
| Service level (SLA) and alerts | E | | | | ✅ | Each queue has a time to answer in. Today's share is on the wallboard, with alerts for a low share and long waits |
| Caller survey after the call | E | • | | | ✅ | Up to three questions, answered with a key |
| Time after a call, missed-call delays | | • | | | ✅ | |
| Queue and agent reports | E | B | | + | ✅ | Calls an agent let ring aren't counted for each agent |
| Result of a call (disposition) and tags | • | • | | | 🟡 | One result per call from the company's own list, with a filter and a report. No free tags |
| Notes on a call | E | • | | | ✅ | During the call in the softphone, or later from history |
| Call scripts | | • | | | ❌ | |
| Call history step by step | E | • | | | ✅ | Call journey |

### Outbound campaigns

| Feature | Yeastar | Ringover | UniFi Talk | RingCentral | CallSign | Notes |
|---|---|---|---|---|---|---|
| Play a message to a list (agentless) | + | • | | | ✅ | Call Broadcast: hours, retries, opt-out. No answering machine detection |
| Power and progressive dialer | + | B | | | ❌ | |
| Parallel dialer | | + | | | ❌ | Dropped calls are limited by law in many places |
| Do-not-call list | + | | | | 🟡 | Broadcast opt-outs and call blocks |
| Campaign wallboard, agent inbox, scheduled callback | + | + | | | ❌ | |
| Voicemail drop | | • | | | ❌ | |
| Task list | | • | | | ❌ | |

### Messaging

| Feature | Yeastar | Ringover | UniFi Talk | RingCentral | CallSign | Notes |
|---|---|---|---|---|---|---|
| Text messages and pictures | E | T | • | C | ✅ | |
| Shared inbox, assign and resolve | E | • | • | + | ✅ | |
| Personal numbers | | B | • | C | ✅ | |
| Team chat | S | • | | C | 🔲 | An admin page with threads and rooms. Nothing in the user portal |
| WhatsApp, Facebook | E | N | | | ❌ | |
| Instagram, shared email, Google reviews | | N | | | ❌ | |
| Live chat on a website | E | | | | ❌ | A channel type exists in the code only |
| Bulk texts | • | • | | + | ❌ | Needs sender registration in North America |
| Automatic text after a missed call | • | | | | ✅ | Per number, once a day per caller, with other words when closed |
| Messages that go to a queue | • | | | | 🟡 | Inbox members claim them. No automatic assignment |
| Message flow designer | U | | | | ❌ | |
| Message API | S | • | | | ✅ | Pictures can't be sent through it yet |
| Ready-made replies | | | | + | ✅ | One list per tenant, with the person's first name filled in |
| Translated texts | | | | A | ❌ | |
| Sender registration (10DLC) in the product | | • | • | + | ❌ | Done with the carrier |
| Texts on desk phones | | | • | | ❌ | |

### Apps, meetings and contacts

| Feature | Yeastar | Ringover | UniFi Talk | RingCentral | CallSign | Notes |
|---|---|---|---|---|---|---|
| Web softphone | S | T | | | ✅ | |
| Desktop app | S | • | | C | ✅ | The portal, installed from the browser |
| iPhone and Android apps | S | • | R | C | 🟡 | The portal installs and rings by notification. No native app |
| Browser extension, click to call | S | T | | | 🟡 | From history and contacts. No extension and no `tel:` links |
| Call button for a website | | • | | | ❌ | |
| Presence, own status messages | S | | | | ✅ | |
| Operator panel | • | | | C | ✅ | |
| Desk phone control from the computer | S | | | | 🟡 | Places calls on your own phone. Can't answer or hold on it |
| Windows dialing driver (TAPI) | S | | | | ❌ | |
| Personal contacts | S | • | | | ✅ | |
| Company contacts | S | • | • | | ✅ | Admin page, CSV import with a preview, export. Names show on calls and in call history |
| Several phonebooks with their own access | E | | | | ❌ | |
| Phonebook on desk phones (LDAP or XML) | S | | | | ✅ | XML, for Yealink, Grandstream, Polycom and Snom. Not tried on a real phone yet |
| Contacts from a database (SQL, LDAP) | E | | | | ❌ | |
| Video calls and meetings, screen sharing | U | N | • | C | ❌ | |
| Door phone video | • | | • | | 🟡 | Door phones ring extensions. No picture |
| Developer kit for your own app | U | • | | | ❌ | |
| Webinars and events | | | | + | ❌ | |
| Doors and cameras from the phone | | | • | | ❌ | |
| Design of the phone's screen | | | • | | ❌ | Needs templates per maker |

### AI

| Feature | Yeastar | Ringover | UniFi Talk | RingCentral | CallSign | Notes |
|---|---|---|---|---|---|---|
| Recording transcripts and summaries | E+ | T | R | C | ✅ | Each side named, own templates |
| Live transcripts | E+ | • | | C | ✅ | Captions in the softphone and operator panel |
| Text to speech for prompts | E | • | | | ✅ | Several providers, with a limit per tenant |
| Sentiment | E+ | | | | 🟡 | A summary template can ask for it. No report uses it |
| AI receptionist | E+ | • | | + | ❌ | |
| Connector for AI assistants (MCP) | E | • | | C | ❌ | |
| Live call audio to another system | U | | | | 🟡 | Built for captions. Not offered to outsiders |
| Ask questions across calls | | B | | | ❌ | |
| CRM filled in from the call | | B | | | ❌ | |
| Suggested replies to texts | | B | | A | ❌ | |
| Live coaching, role play, scorecards | | • | | + | ❌ | |
| Topics found in calls | | • | | | 🟡 | A summary template can list them. No trends |
| Personal details removed from transcripts | | | • | | ❌ | |

### Integrations

| Feature | Yeastar | Ringover | UniFi Talk | RingCentral | CallSign | Notes |
|---|---|---|---|---|---|---|
| API and webhooks | S | • | • | C | ✅ | Scoped keys, signed events, polling or a stream. Call records can't be read through it yet |
| Ready-made CRM links | E | B | | A | ❌ | |
| Helpdesk links | E | B | | A | ❌ | |
| Template for any CRM with an API | E | | | | 🟡 | Connectors send signed requests. No contact lookup or call logging |
| Caller's record pops up | S | • | | | ❌ ⏸ | Deferred 2026-12-25 |
| Microsoft Teams, Outlook | E | | | C | ❌ | |
| Single sign-on | E | T | | C | 🟡 | OpenID Connect for admins (Microsoft, Google, Okta). Not for the portal, and no SAML |
| Users created from Microsoft, Google or Active Directory | E | | | | ❌ | |
| Hotel module | + | | | | 🟡 | Wake-up calls, renames and resets are general features. No room or housekeeping screens |
| Hotel PMS | + | | | | 🟡 | API and webhooks, no ready-made link |

### Reports

| Feature | Yeastar | Ringover | UniFi Talk | RingCentral | CallSign | Notes |
|---|---|---|---|---|---|---|
| Call records and basic reports | S | T | • | C | ✅ | With CSV |
| Call quality | S | | | C | 🟡 | MOS, loss and delay from the caller's side. No jitter |
| Custom reports | E | + | | | ❌ | |
| Dashboards you arrange yourself | U | + | | | ❌ | |
| Reports by email on a schedule | | • | | | ❌ | |
| Call costs, rates and balances | E | | | | ❌ | Records carry what a billing system needs |
| Cost centers | | | | A | 🟡 | Account codes per extension or call. No report by code |

### Security

| Feature | Yeastar | Ringover | UniFi Talk | RingCentral | CallSign | Notes |
|---|---|---|---|---|---|---|
| Encrypted calls (TLS, SRTP) | S | | • | C | 🟡 | The browser phone is always encrypted. Desk phones can use it, but that hasn't been checked |
| Automatic blocking of attackers | S | | | | ✅ | |
| Shared list of known attackers | S | | | | ❌ | |
| Allow or block by country | S | | | | 🟡 | Calls out by class, rule or a list of countries. No blocking of sign-ins by country |
| Limit on how often an extension calls out | S | | | | ✅ | Calls and minutes by the hour or day, by kind of call, from the system, a plan or the tenant. Warns, or refuses |
| Two-step sign-in | S | | | | ✅ | |
| Password rules | S | | | | 🟡 | At least 8 characters. Nothing to set |
| Roles and permissions | S | • | | A | ✅ | 16 areas: none, view or manage |
| Audit log | S | | • | | ✅ | |

### Running the system

| Feature | Yeastar | Ringover | UniFi Talk | RingCentral | CallSign | Notes |
|---|---|---|---|---|---|---|
| Automatic phone setup | S | | • | | 🟡 | 16 templates from six makers, not tried on real phones. Yeastar says over 500 phones |
| Certified carriers | S | — | • | — | ❌ | Yeastar says over 210. CallSign needs its first |
| Phone setup through a proxy on site | S | | | | ❌ | |
| Import extensions from a file | • | • | | | ✅ | People and their phones from a CSV file, with a preview |
| Backup and restore | S | — | • | — | ✅ | Encrypted, with off-site copies and a checked restore |
| Recordings archived elsewhere | E | | | A | 🟡 | In the off-site backups. No separate archive to browse |
| Standby server | S | — | | — | 🟡 | An admin makes it take over. Not tried on real machines |
| Takeover without an admin | + | — | | — | ❌ | Next step in [multi-server](MULTI_SERVER_DESIGN.md) |
| Manage many customers in one place | S | | | | ✅ | Tenants |
| Share trunks between customers | S | — | | — | ✅ | |
| Alerts about system events | S | | | | ✅ | Servers, storage, trunks, attacks, call limits and emergency calls |
| Monitoring by SNMP or similar | S | — | | — | ❌ | |
| Own domain with automatic certificate | • | | | | ✅ | For each tenant |
| Remote access without opening ports | S | — | — | — | — | For boxes in an office. CallSign runs on a public server |
| Analog, ISDN and mobile ports | S | | • | | 🟡 | Through gateways. Not tried on a real one |
| Phone health reports and alerts | | | | U | 🟡 | Status is shown for each phone. No alerts or history |

## 4. Where CallSign goes further

Compared with what the other four publish:

- **One install for many customers,** with plans, limits, locks and a full export of any one tenant.
- **No licence, and the source is open.** Nothing is held back for a dearer plan. The call center, recording, AI and fax cost nothing extra. AI providers and carriers bill directly.
- **Any AI provider,** the system's or the tenant's own, including one on your own server. A tenant can be kept off outside providers altogether.
- **Routing you can see.** Ordered rules for the provider and the tenant, a "try a number" check, and a viewer that explains the path a call takes.
- **Fax:** delivery that learns per number, retries, signed webhooks and an API.
- **Emergency calls:** locations, trunks by place, who was told, and blocks that lift after a call.
- **Number lists and account codes** checked by an outside system.

## 5. What to build or improve

Ordered by what it gives a provider's customers for the work. **Size** is relative: S, M or L. Nothing here is scheduled.

**Before all of it:** a trial with a real carrier and real phones ([checklist](TRIAL_CHECKLIST.md)). Trust in automatic phone setup, carriers, encryption and standby is the widest gap, and more features don't close it.

### 5.1 The list

| # | What | Size | Offered by |
|---|---|---|---|
| | **First: small gaps people notice** | | |
| 1 | [Company contacts](#company-contacts), with import, and on desk phones. **Done** | M | Yeastar, Ringover, UniFi Talk |
| 2 | [Import extensions](#import-extensions) from a file. **Done** | S | Yeastar, Ringover |
| 3 | [Toll-fraud guard](#toll-fraud-guard). **Done** | M | Yeastar |
| 4 | [Alerts](#alerts-for-queues-trunks-and-attacks) for queues, trunks and attacks. **Done** | S | Yeastar, RingCentral |
| 5 | [Notes, tags and results](#notes-tags-and-results-on-calls) on calls. **Done** | M | Yeastar, Ringover |
| 6 | [Returning callers reach the right person](#returning-callers-reach-the-right-person). **Done** | M | Yeastar, Ringover |
| 7 | [Missed-call texts and ready-made replies](#missed-call-texts-and-ready-made-replies). **Done** | S | Yeastar, RingCentral |
| | **Next: offices and call centers** | | |
| 8 | [Queues: priority, skills, surveys](#queues-priority-skills-and-surveys). **Done** | M | Yeastar, Ringover |
| 9 | [Sites](#sites) | M | RingCentral, Ringover |
| 10 | [Portal sign-in with a work account](#portal-sign-in-with-a-work-account), and users from a directory | M | Yeastar, Ringover, RingCentral |
| 11 | [Try UniFi phones](#try-unifi-phones) | S | |
| 12 | [Team chat](#team-chat) | L | Yeastar, Ringover, RingCentral |
| 13 | Reports by email on a schedule, and a report by account code | S | Ringover, RingCentral |
| 14 | Call records in the public API | S | Yeastar, Ringover, RingCentral |
| 15 | Ring back when free. Move a call between your own devices. Choose your number in the softphone | M | Yeastar, Ringover, UniFi Talk |
| | **Later: each needs a decision first** | | |
| 16 | [AI receptionist](#ai-receptionist) | L | Yeastar, Ringover, RingCentral |
| 17 | [Connector for AI assistants](#connector-for-ai-assistants) (MCP) | S–M | Yeastar, Ringover, RingCentral |
| 18 | [Native mobile apps](#native-mobile-apps) | L | All four |
| 19 | One CRM link, as a template others can follow. Screen pops are deferred and belong with it | L | Yeastar, Ringover, RingCentral |
| 20 | Microsoft Teams | L | Yeastar, RingCentral |
| 21 | WhatsApp, then web chat | L | Yeastar, Ringover |
| 22 | Call costs and rates, or leave them to billing systems, which get every call already | M | Yeastar |
| 23 | Power dialer. Rules on sales calls differ by country | L | Yeastar, Ringover |
| 24 | Video meetings. Most offices already have one | L | All four |

**Not worth copying:** the Windows dialing driver, role play and sales coaching, review management, webinars, appliance hardware, and dialing several people at once.

### 5.2 Briefs: first

#### Company contacts

**Built 2027-01-01** (Communications → Contacts). Groups that only some extensions see are still to do.

- **People get:** one shared phonebook. Callers show by name in the softphone, call history and on desk phones.
- **Already here:** the contact record with several numbers, groups and tags; the API to add, change and look up by number; users already see shared contacts in the portal.
- **To build:** an admin page; CSV import with a preview that matches on phone number; export; a phonebook file each maker's phones can fetch, guarded by the tenant's provisioning secret. Later, groups that only some extensions see.
- **Watch for:** the portal stops at 1,000 shared contacts today, so it needs search instead. Phones differ in how many entries they hold.
- **Done when:** a tenant admin imports 2,000 contacts, a call from one shows the name on a desk phone, and a second tenant can't fetch the file.

#### Import extensions

**Built 2027-01-01** (Extensions → Import).

- **People get:** a move from another system in minutes.
- **Already here:** the setup wizard makes up to 500 numbered extensions; account codes, call blocks and number lists already import.
- **To build:** a file with number, name, email, mailbox, profile, and the phone's MAC address and model. A preview lists each row's problem before anything is saved.
- **Watch for:** plan limits, number conflicts, and a rerun of the same file changing nothing. Passwords are generated, never read from the file.
- **Done when:** 50 people and their phones come in from one file, and a file with mistakes saves nothing.

#### Toll-fraud guard

**Built 2027-01-02** (Outbound Calls → Call Limits, and System → Call Limits). Calls already going on when a limit is reached are not cut off.

- **People get:** a stolen password costs a few calls, not thousands.
- **Already here:** call classes on every route (domestic, international, premium), classes of service, a limit on calls at once, and call records with class and length.
- **To build:** limits per extension and per tenant on outside calls and minutes, by hour and day and by class, from the system, plan or tenant. Past a limit: warn, or refuse and email the admins. A short allowed list of countries for a tenant.
- **Watch for:** every way out must ask the same question: phones, forwards, callbacks, broadcasts, on-call rounds and the API. Emergency calls are never counted or refused. Several servers share one count. Start with warnings only, so nobody's calls stop by surprise.
- **Done when:** a scripted burst of international calls is stopped and reported within a minute, and 911 still goes out.

#### Alerts for queues, trunks and attacks

**Built 2027-01-02.** Bans are told of once, until a day goes by without any: a server on the internet gets too many for an email each.

- **People get:** word of a problem before customers ring about it.
- **Already here:** emails for server trouble and storage, the bell, a live wallboard, and "answered within" in the queue report.
- **To build:** on the wallboard, today's share answered within the target. Alerts when it drops, when someone waits too long, when a trunk stops working, and when an address is banned for attacking. Each to the bell and by email, with a "back to normal" message.
- **Watch for:** flapping. Send once per problem, as the server alerts do. Trunks that sign in by address have no sign-in state, so judge them by failed calls or a regular ping.
- **Done when:** unplugging a test trunk sends one email, and plugging it back sends one more.

#### Notes, tags and results on calls

**Built 2027-01-02,** with one result per call and no separate tags.

- **People get:** "what was this call about?" answered without playing the recording.
- **Already here:** call records, the call journey, AI summaries and summary templates with typed fields.
- **To build:** a note and a result on each call, from the softphone while it's live or from history afterwards. The tenant keeps its own list of results, such as "Sold" or "Call back". Filters in call history and a count in reports. Both go out in `cdr.created` and a later `call.updated` event.
- **Watch for:** a call has several legs, so the note belongs to the whole call. Who may see and change notes follows who may see the call.
- **Done when:** an agent tags a call, a manager filters by the tag, and the webhook carries it.

#### Returning callers reach the right person

- **People get:** someone who missed your call rings back and gets you, not the main menu. A customer who rang yesterday gets the same agent.
- **Already here:** call records say who called and who answered, and numbers have caller rules.
- **To build:** a switch on a number: try whoever last called this person, or last spoke to them, within so many hours. If they don't answer, the call carries on as usual. For queues, offer the last agent first.
- **Watch for:** call blocks come first. Callers who hide their number are skipped. Someone on do not disturb or signed out is skipped without a wait.
- **Done when:** extension 1001 calls a mobile, the mobile rings the main number, and 1001 rings first.
- **Built:** number settings and queue settings each have "Returning callers". A rule for the caller on the number wins. Only the most recent person is tried, and only when their phone would ring for the call: not when they are busy, away, signed out or forwarding. A queue tries only agents who are ready for a call. Call records and the wallboard count the ring time as waiting.

#### Missed-call texts and ready-made replies

- **People get:** a text such as "Sorry we missed you. Reply here or we'll ring you back." The answer lands in the shared inbox.
- **Already here:** shared inboxes, opt-outs, sending limits, and a text step in menus.
- **To build:** a switch and wording per number, with open and closed versions. A tenant's list of ready-made replies with the person's name filled in.
- **Watch for:** only to numbers that can receive texts, once per caller in a while, never to someone who opted out. In North America the sending number must be registered, or carriers block it.
- **Done when:** a missed call sends one text, a second call an hour later sends none, and STOP ends it.
- **Built:** each number has "Missed calls" settings: on or off, which number it comes from, the wording, and hours with other wording outside them. A caller gets it once a day at most. Voicemail and menus count as missed, unless someone was reached in the end. In North America a landline can't be told from a mobile, so texts to landlines go out and fail. Not sent to hidden, toll-free or foreign numbers, or to callers who asked a queue to ring them back. Ready-made replies have a page of their own and a button in the inbox, which now shows contacts' names.

### 5.3 Briefs: next

#### Queues: priority, skills and surveys

- **Already here:** agent tiers, a caller's starting score (used for callbacks), caller rules, and a menu engine that can ask questions.
- **To build:** a priority on a caller rule or menu option. Skills on agents and the skill a call needs, widening after a wait. A short survey after the agent hangs up, with the answers on the call and in reports.
- **Watch for:** skills may be simpler as several queues with one name on screen. Decide after asking a real call center. Nobody is surveyed twice in a short while.
- **Done when:** an urgent caller is answered before one who waited longer, a caller who needs Spanish reaches someone who speaks it, and their answers after the call show in the report.
- **Built:** a number, a caller rule, a menu key and a menu step can each set a priority (high or urgent) and a skill. Skills have a page of their own and count in every queue the person is an agent of. A caller who needs one rings its agents first and, after the queue's wait, everyone else without losing their place. No real call center has tried it yet. A queue's survey has up to three questions, read by a voice or recorded, answered from 1 to 5. Nobody is asked again within the days you set, in any queue, and callers put through to someone else aren't asked. Answers show on the call, in call history exports, in the queue report and in `cdr.created`.

#### Sites

- **People get:** one tenant for a company with five offices, each with its own hours, main number and local admin.
- **Already here:** locations with emergency details, extension tags, tenant time conditions and permission groups.
- **To build:** let a location carry default hours, caller ID, hold music and language, between tenant and extension in the settings order. Permission groups limited to a site. Filters by site in reports.
- **Watch for:** this touches every settings lookup, so design it before anything else here builds on locations.
- **Design:** [SITES_DESIGN.md](SITES_DESIGN.md). A site is a record of its own, not a location, because one office can have several emergency addresses.

#### Portal sign-in with a work account

- **Already here:** OpenID Connect sign-in for admins, with roles and emergency accounts.
- **To build:** the same for portal users, matched by email. Then users created and turned off from the directory (SCIM). SAML only if a customer needs it.
- **Watch for:** someone who leaves must lose the portal and their phones, not only the website.

#### Try UniFi phones

- **Why:** its newest phones have a third-party PBX mode, and Ubiquiti's help pages name FreeSWITCH among the systems they work with. Customers who already run UniFi networks could keep or buy these phones with CallSign behind them.
- **To do:** sign one in by hand, then check calls, transfer, lamps, voicemail light and paging. If it goes well, write a setup page. Automatic setup goes through Ubiquiti's own service, so see whether that suits a provider before building anything.

#### Team chat

- **Already here:** rooms, members and messages in the database, and an admin page. The portal has nothing.
- **To decide:** build it properly (direct messages, groups, files, unread counts, notifications) or remove the page. Most offices have Teams or Slack. Chat matters most to those who don't.
- **Until then:** hide the admin page. Only admins can open it, so nobody else would see a message there.

### 5.4 Briefs: later

#### AI receptionist

- **People get:** calls answered day and night. It says who you are, answers common questions, takes a message or puts the call through.
- **Already here:** live call audio reaches CallSign for captions, and the same audio module can play sound back into the call. Speech and language model profiles, monthly limits, and destinations it could transfer to.
- **To build:** a menu step "Talk to the assistant" with a greeting, a page of facts about the business, and a short list of things it may do: transfer to a listed destination, take a message, text a link. Everything else goes to a person.
- **Watch for:** pauses over about a second feel broken, and callers interrupt. It must say it's an AI, always offer a person, and hand over when unsure or when a provider fails. It never handles emergencies or card numbers. Cost is per minute, so it needs its own limit.
- **First step:** a design page and a trial on one test number, measuring the delay before any admin screens.

#### Connector for AI assistants

- **People get:** "Which calls did we miss this morning, and what were they about?" asked in the assistant they already use.
- **Already here:** API keys with scopes, and API calls for voicemail, recordings, transcripts, texts and extensions. Call records come first (item 14).
- **To build:** read-only tools over the public API, limited by the key's scopes, each use in the audit log.
- **Watch for:** transcripts contain what strangers said, so an assistant may be fed instructions by a caller. Start with reading only. Honor the switch that keeps a tenant off outside AI providers.

#### Native mobile apps

- **Why:** all four have them, and it's the biggest gap in daily use. Phones only show a full-screen ring and keep calls alive reliably for native apps.
- **First step:** try the installed portal on real iPhones and Android phones. If ringing isn't dependable, build a thin native shell for calls around the same portal.
- **Watch for:** two app stores, push certificates, and updates for years. This is a standing cost, more than a project.

### 5.5 Suggested order

1. **Import extensions and company contacts.** Done. They make a trial customer's move possible.
2. **Toll-fraud guard and alerts (done).** They should be in place before real customers' calls run through it.
3. **Notes and results (done), returning callers (done), missed-call texts (done).** These are what people will notice day to day.
4. **A design for the AI receptionist,** started alongside, since it takes the longest to get right.

## 6. Sources and limits

Read on 2027-01-01:

- Yeastar: [P-Series page](https://www.yeastar.com/p-series-pbx-system/) and [datasheet](https://www.yeastar.com/download/P_Series/Yeastar_P-Series_PBX_System_Datasheet_en.pdf) (dated 2026-12-24), which has the plan table.
- RingCentral: [plans and full plan table](https://www.ringcentral.com/pricing/business-phone).
- UniFi Talk: [product page](https://ui.com/integrations/managed-voip), [version 5.2](https://blog.ui.com/article/just-leveled-up-unifi-talk), release notes for [5.2.7](https://community.ui.com/releases/UniFi-Talk-Application-5-2-7/0ff10285-350c-4f03-b19f-af054458ff20) and [5.3.2](https://community.ui.com/releases/UniFi-Talk-Application-5-3-2/b71f6ef3-46e3-48e8-bbd8-f3fe1303b864), [getting started](https://help.ui.com/hc/en-us/articles/27057211577751-Getting-Started-with-UniFi-Talk), and a [feed of later releases](https://releasebot.io/updates/ubiquiti/ubiquiti-talk). Its prices, and the FreeSWITCH note in 5.3, come from search extracts of Ubiquiti's pages, checked against [one review](https://www.davidmello.com/networking/ubiquiti/unifi-talk-utp-touch-review) for the Pro price.
- Ringover: [product](https://www.ringover.com/ringover-product), [features](https://www.ringover.com/features) and [pricing](https://www.ringover.com/pricing) pages.

What this can't tell you:

- **None of the four was tried.** Their columns are their own claims.
- **Ringover's plan table** shows its ticks as pictures, so only what its plan summaries say has a plan here. The rest is marked •, as are Yeastar features its page lists but its plan table doesn't.
- **UniFi Talk has no single feature list.** Its column is pieced together from announcements and release notes, so its empty cells mean the least.
- **RingCentral's** covers RingEX only. Its contact center is a separate product, from $65 a user.
- **Left out because the pages don't explain them:** Yeastar's Data Connector, Split DNS and Network Drive.
- CallSign's column comes from the feature matrix and a search of the code. Nothing was tested again for this page.
- Plans and prices change. Check them before quoting this page.

Product names belong to their owners. CallSign has no connection with any of these companies.
