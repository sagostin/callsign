# Admin UI review

**2026-12-29.** Every tenant admin and system admin page, tab, "New" form and first "Edit" form: 70 pages, 190 screens. `ui/screens` takes the pictures again (see its README).

## Fixed with this review

| Where | What was wrong |
|---|---|
| Schedules → Edit | Opened empty, and saving replaced the real hours with Monday to Friday 9 to 5. It edited the same records as Time Conditions, so the page is gone and its addresses lead there |
| System → Device Templates → Edit, Clone, New | The template came up empty and what was typed wasn't saved; saving an edit blanked the template |
| Numbers | A ten-digit number typed with + (Norway's, say) was saved as a US number. Numbers are now read by the tenant's country |
| Extensions, extension page | Every extension said "Offline", always. See [Extension status](#extension-status) |
| Fax → New Fax Box; Sounds → Import Pack | Did nothing. The first opens the form; the second had nothing behind it and is gone |
| Tenant Settings → SSL & Security | A made-up certificate with an expiry date, a "Renew" that did nothing, and switches nothing reads. Gone |
| System Routing → Global Settings | Saving always failed: the server has no such settings. Gone |
| Holiday lists | Dates showed a day early west of Greenwich |
| Servers | The switch's status ran off the page |
| Buttons on My Account, Classes of Service, AI summaries and others | No padding or corners |
| Numbers | Tenants and the provider kept separate lists that didn't match. ✔ One list now: the provider sees every number, a tenant its own, and each page says who adds what (see [Setup](SETUP_AND_USAGE.md#3-numbers)) |
| Extension → Call Handling, system numbers | Paragraphs in capitals, cards touching |
| Extension → Voicemail, greetings | Play, Upload and Reset always failed: the server had nothing behind them, and no "busy" greeting exists. One greeting now, which can be uploaded, played and put back to the standard one |
| Extension → General | No field had a linked label, and it ran off a phone's screen. "Reset" on the portal password filled in one nobody could read; "Generate" shows it. Mistakes are shown by the field |
| User portal, top bar | A search box that did nothing pushed "Queues" off a phone's screen. Gone |
| Connectivity → SIP Profiles, New Profile | The address and port typed in were dropped, and the new profile got the standard port. The page is gone |
| System → Trunks, Edit | Every save left out whether the trunk is on. The form has that setting now |
| Global Settings | "Save All Changes" always failed, so the email server on it was never set up, and its test used a tenant's server. The FreeSWITCH, Database and Cluster tabs showed made-up values. The email server works now; the other tabs are gone |
| Email server settings from `configure.sh` | Never used: the server read other names, and Docker Compose didn't pass them on. Both work now |
| Tenant Settings → General | Four time zones to choose from, a domain a tenant admin could type over but not save, and blanks to save if loading failed |
| Tenant Settings → Portal domain, Operator extension, White Label | Saved, but nothing reads them. Gone from the page |
| Tenants → a tenant, Admin Email | Never saved. Gone |
| Tenants → a tenant, Portal domain, Internal URLs, Operator extension, Fallback caller ID, Branding | Saved under names nothing reads, or made up. Gone; the working fallback caller ID is in Tenant Settings |
| Tenants → a tenant, Time zone | Five US zones, and any save could put Los Angeles in place of the tenant's own. Now only in Tenant Settings, with every zone |
| Tenants → a tenant, Service Profile | A plan couldn't be taken away again |
| Tenants → a tenant, "Suspended" | Said the tenant can't make calls. Its phones still could. Now only emergency calls go out, and emergency services can call back for an hour |
| "Gateway" | Now "trunk" wherever it means one. API and database names are unchanged. "SMS gateway" stays |

## Look and phone review, 2027-01-01

The same pages and the user portal, each at desktop and phone width: about 440 pictures, taken again after the changes.

| Where | What changed |
|---|---|
| Every page | One set of buttons, fields, tabs, tables, badges, dialogs and empty states. Pages had their own copies that didn't match |
| Every page | Gradients, coloured stripes, icons in tinted squares, doubled borders and subtitles that only repeated the title are gone |
| Lists on a phone | Rows are cards with a label by each value, in place of a table to scroll sideways |
| Long forms | The save bar sits at the very bottom. The form showed through below it |
| Forms | 19 fields had no linked label. None now |
| Numbers → a number, Scheduled calls | Laid out like the other forms |
| Sign in, forgotten password, two-step | One plain card for all of them |
| Softphone | "Call from" and its state in one line, larger text, call buttons of one size, and colleagues by name in recent calls |
| Audio → System prompts | Recording a prompt in the browser failed |
| Operator panel, dashboard | A call from a softphone or a desk phone showed the phone's login name. It shows the person |
| Audit log | Opening the dial plan viewer was logged as a change |
| Queues → a queue | Agents were all called "Extension". They have their names |

The visual editors (IVR menus, call flows) still need a wide screen; on a phone they scroll and say so.

## What is left, by priority

### 1. Two pages for the same thing

| Pages | Suggest |
|---|---|
| Toggles, and Call Flows | ✔ One page, **Call Flows**. Its Switches view shows the state each flow is in, switches it, and leads to the form |
| Ring Groups, and the Ring Groups tab in Queues | ✔ The page stays, the tab is gone |
| Trunks and SIP Profiles, under both Connectivity and System | ✔ Only System's are left. A trunk for one tenant's calls is now added there, under Tenant Access |
| Extension Profiles and Classes of Service | ✔ One idea in two places: profiles now name a class, see the [design](CALL_HANDLING_DESIGN.md) |

### 2. The menu

✔ Done for tenants. The menu has nine groups: Overview, Extensions, Devices, Numbers, Inbound Calls, Outbound Calls, Communications, Media & Recordings, and Settings. All but Overview fold; only Extensions starts open, the group of the page you are on opens by itself, and the browser remembers the rest. "Go to page" also finds pages by older or other names, such as "toggles", "DID" or "star codes".

### 3. Forms

The newer forms share `FormPage`, `FormSection` and `FormField`: linked labels, errors by the field, one width, one place for Save. The older ones don't, and that is where most of the poor formatting is: 361 fields on 67 screens have no linked label, so a screen reader can't name them and clicking the label does nothing. Move them over in this order:

1. ✔ Extension, Extension Profiles: labels, errors by the field and phone width are done, in their own layout
2. ✔ Trunk, Device, Device Profile, Fax Box
3. ✔ SIP Profile, Feature Code, Speed Dial, Paging (its phones are picked from a list, or given as ranges)
4. ✔ Tenant Settings, Global Settings. Each section has its own address, and General and Email server each have their own Save
5. ✔ A tenant's form under System → Tenants, on the same layout

Also:

- **Dialog or page.** A form with more than about six fields should be a page. ✔ Trunks, Device Profiles, Add Device, SIP Profiles, Feature Codes, Speed Dials and Paging were dialogs, some taller than the window; they are pages now.
- **Save.** ✔ A form saves with its button. Settings, modules, a tenant's call routing, an extension profile, an extension's call handling and voicemail, hold music and fax notices saved each change as it was made; now they wait, say "Unsaved changes", and ask before you leave. What still acts at once is one switch or button for one thing: a row's on/off, Do not disturb, moving a rule (see [Frontend](FRONTEND.md#saving)).
- **Browser pop-ups.** ✔ None are left. Questions use one dialog whose button says what it does; failures are messages in the page (see [Frontend](FRONTEND.md#questions-and-messages)).
- **Icon buttons.** ✔ All have names now, saying what they act on where there are several. Counting those in dialogs and rows, 98 had none.

### 4. Not tied to North America

> **Done 2026-12-30.** What a country decides is in one list, `Countries` in `api/models/country.go`: how it dials, an example number, the ring, time zones and date and time formats. A tenant's forms read its own from `GET /api/locale` (`ui/src/services/locale.js`). `DEFAULT_COUNTRY` in `.env` is the provider's country: new tenants and the provider's own numbers start with it, and a new install gets its usual carrier routes. *System Routing → Outbound → Add usual routes* adds any country's. Tenants that never picked a country are written down as US on upgrade, so nothing changes for them. Dates on the pages follow the reader's browser. The list has 19 countries; each new one needs its number pattern and emergency numbers checked.

| Where | Now | Suggest |
|---|---|---|
| ✔ New tenant | Time zone and country start as US | Ask for the country first, and start the time zone from it |
| ✔ Carrier routes on a new install | 911, 7 to 11 digits, +1, 011 | Offer a set for the country chosen at setup |
| ✔ Numbers, emergency | "E911 eligible". ✔ "DIDs & Routing" is now "Numbers" | "Emergency calls" |
| ✔ Device profiles | MM/DD/YYYY and 12 hour | From the tenant's country |
| ✔ Examples in fields | (555) 555-1234, +1415… | From the tenant's country |
| ✔ Ringback | "Default (US ring)" | The country's ring |

### 5. Smaller things

- ✔ Device → Edit showed an empty model when the saved one wasn't in the list.
- ✔ System → Device Templates listed variables in an older form than templates use. Both admins' pages now show one list.
- ✔ A class of service made through the API without `toll_allow` allowed every call, whatever its name said. The API now asks for it.
- ✔ An empty list said "No data available". It now says what the page is for, with its button, and "Nothing matches" after a search.
- ✔ Names differed between menu and title: "Voicemail" and "Voicemail Manager", "Call History" and "Call Detail Records". Titles are now the menu's names.
- ✔ Edit and Delete ran together in many tables.
- ✔ Audio Library, Music on Hold and AI Greetings, and the system admin's Sounds, are one **Audio** page with the same three tabs for both admins. The system admin's items are for everyone, a tenant's for itself, and a tenant sees the shared ones marked.
- ✔ User portal → Dialer ran off a phone's screen, and its number box and call-back buttons had no name. Faxes, Recordings, Conferences and Voicemail were too wide as well.
- ✔ On a phone, some admin pages and forms ran off the screen: Device Templates, tenant profiles, access control, global dial plans, voicemail boxes, Call History, and Feature Codes and Time Conditions' number cards. Chat now shows the list or the open thread, not both.

## Extension status

- **Nothing signed in:** no status.
- **A softphone or app signed in:** presence (available, on a call, ringing, on hold, do not disturb).
- **Desk phones:** each phone with a line for the extension is listed, signed in or not, and presence is shown once any of them is.
- **The switch can't be asked:** "Not known right now", which isn't the same as signed out.

`GET /api/extensions/status` returns it for all of a tenant's extensions; the list reads it every ten seconds.
