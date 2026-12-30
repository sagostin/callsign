# Call handling and extension profiles

**Status, 2026-12-29:** all five steps are built.

One ordered list decides what happens to a call for an extension. A profile can hold the same list, and everything else a group of extensions shares.

## Before

An extension's calls were decided by six things over two tabs: ring strategy, always forward, forward on busy / no answer / not signed in, follow me, the no-answer action, and rules. They overlap ("find me" in a rule is follow me again), and the order they run in isn't shown anywhere:

> own rules → own forwarding, follow me, do not disturb → profile's rules → no-answer action → tenant's forwarding → voicemail

A profile holds permissions, a ring time and rules. It also stores a ring strategy and a device choice that nothing reads. Which numbers an extension may call, its tags, caller ID, location, language, recording and voicemail aren't in it.

## The list

An extension's **Call handling** tab reads top to bottom, like the call:

| When | Only if | Do |
|---|---|---|
| **A call comes in** | the caller is on "VIPs" | ring everything, then my mobile |
| | outside "Office hours" | go to voicemail, greeting 2 |
| | otherwise | ring phones and softphone, 25 s |
| **I'm on a call** | | go to the "Support" queue |
| **Nobody answers** | | ring my mobile, 20 s, press 1 to accept |
| | then | voicemail |
| **Nothing is signed in** | | forward to 1002 |

- **When:** a call comes in, on a call, no answer, nothing signed in, do not disturb.
- **Only if:** who is calling (number, prefix, name, number list, contact), a time condition or holiday list by name, which number was called, presence. Hours typed into a rule keep working.
- **Do:** one or more steps in order. Ring (which devices, how long, together or in turn), ring other numbers (delay, press 1), send to any destination the rest of the system offers (extension, queue, ring group, menu, voicemail with a greeting), or refuse.
- **First match decides.** If its last step isn't answered, the "nobody answers" rows run once.
- **A step that can't be done** (a number the extension may not call, voicemail switched off) is passed over. A row that could reach nobody leaves the call to the next row.

Quick switches stay on top for what people change every day: **do not disturb** and **forward everything to…**. They, `*72`, `*73`, `*78`, `*21` and the user portal write the same rows.

## Where a row comes from

Each "when" tries the extension's rows, then the next level's if none of them is for this call:

> extension → profile → tenant → built in (ring for the usual time, then voicemail)

Inherited rows are shown in grey with where they come from, and a button to change them for this extension. A profile can **lock** a "when", so its extensions follow it; the tab says so. A **Try a call** box (caller, time, state) shows which row runs and why.

Existing settings keep doing what they did.

## Profiles in sections

A profile is a set of sections. Each is off (the extension or tenant decides) or on, with a **lock**.

| Section | Holds |
|---|---|
| Call handling | the list above |
| Calling out | class of service, tags for routing rules, account code, whether forwarding may leave the system |
| Caller ID and location | caller ID name and number, emergency number, location |
| Ringing and audio | ring time, hold music, language, ring tone |
| Recording | on or off, on demand, transcripts |
| Voicemail | on or off, email, transcript, keep or delete |
| Features | feature codes, monitoring, portal, softphone, pickup groups |

Classes of service stay as the named list of what may be dialled, chosen in **Calling out**. They replace the "Outbound" and "International" boxes: classes are set by the provider's routes, so they aren't tied to one country's numbering.

Where a call goes stays in the tenant's [routing rules](ROUTING_RULES_DESIGN.md). A profile's tags pick which of those apply, so there is one place to look for routes. A profile can still have a route of its own: a rule limited to the profile's tag, made from the profile page.

## Steps

Each is one pull request and works alone.

1. **One list behind the scenes.** ✔ See below.
2. **The Call handling tab** and the portal's page, with "Try a call", and the new conditions (time condition, number list, number called). The Forwarding tab goes. ✔ See below.
3. **Profiles in sections**, with inheritance and locks. Unused profile fields go. ✔ See below.
4. **Calling out:** class of service and tags in profiles; the two boxes go. ✔ See below.
5. **The rest of the sections**, and rules from the profile page. ✔ See below.

## Step 1, as built

- `models/call_list.go` puts an extension's rows in order. Call control runs that list and nothing else, and the call map draws it.
- **Rules are the stored rows.** A rule can have steps (`action_type: "steps"`), and can be for "nothing signed in" or "do not disturb" alone. Rules saved before run as steps too.
- **Forwarding, follow me and the no-answer action aren't copied.** They are rows made from their own fields on each call. A copy would have to be kept in step with the star codes, the portal, the API and the phone lamps, which all change those fields. It also means there is nothing to migrate, and going back a version loses only rules with steps.
- `GET /api/extensions/:ext/call-handling` returns the whole list with where each row comes from.
- **Same as before:** a test runs the old engine beside the new one on random mixes of settings, profiles, permissions, rules and ring results, and compares every command to the switch and every line of the journey. 2,000 mixes run with the tests; `CALL_MIXES=12000` tries 48,000.

## Step 2, as built

- **One tab.** Extension → Call Handling shows each point of a call with the rows tried there, top to bottom. An extension's rules can be added, changed, moved, switched off and deleted in place. Rows from the profile, the tenant or built in are grey and say where they come from. Rows that only matter when the ones above can't take the call are folded away. The Forwarding tab is gone.
- **Settings are rows too.** "Change" on a row that isn't a rule sets the extension's ring time, follow me, or what happens when it's busy, not answered or not signed in. These are the same fields the star codes change.
- **Rules have steps.** The editor makes rules with steps only. Rules of the older kinds open as steps and are saved that way. Profiles use the same editor.
- **The portal has the same list** under Settings → Call Handling, with "Try a call". It replaces the ring strategy, device order, no-answer action and follow me cards; the first two did nothing. The server takes the extension from the sign-in, never from the request, and a save there can only change call handling. Destinations leave out people hidden from the directory. Conditions show the names of the tenant's time conditions, number lists and holiday lists. Outside numbers still need the permissions they always did.
- **New conditions:** a time condition, a number list or a holiday list by name, and the number that was called. A saved item that a rule uses can't be deleted; the message says which rule. Importing a tenant gives these conditions their new ids. Number lists hold outside numbers, so an extension's own number is never on one.
- **Try a call** (`POST /api/extensions/:ext/call-handling/try`) says what a call would do and why each row was passed over. It uses the same list, conditions and permissions as calls; a test compares it with the engine on random mixes.
- **Dropped:** the Ring Strategy and Device Ring Order cards. Nothing read them when a call rang. Which devices ring is now a choice in a rule's "ring" step.
- **Fixed on the way:** switching a rule on or off erased the rest of it, and a rule created switched off was saved as on.
- **Later:** voicemail with a chosen greeting, and conditions on contacts and presence. ✔ See “More choices, as built”.

## Step 3, as built

- **A page per profile**, one card per section: call handling, ringing, recording, calling out, features. Each says whether it is set here, locked, or left to the extension. The page saves with one button and sends only what changed; `PUT /api/extension-profiles/:id` keeps what isn't sent. Rules save in their own dialogs.
- **Locks are per point of a call**, off by default, and there is one for the ring time (`models/call_locks.go`). Where a point is locked, the extension's own rules, forwarding, follow me and no-answer action are left out, and the profile's rules, the tenant's default and what is built in decide. What the extension had is kept and comes back when the lock goes. Calls, "Try a call", the call map, ring groups, lamps and the phone directory all follow it. A test checks that a locked extension's calls go exactly as if it had nothing of its own there.
- **"Users may change their own call handling"** is on by default. Off, the portal shows the list without its controls, and the server refuses changes from the portal and star codes (`*72`, `*73`, `*21`). An admin can still set the extension up. Do not disturb is always the user's; a lock can decide what it does.
- **Refused, not ignored:** setting something a lock would pass over is refused, for admins too, and the message names the profile. Clearing it is allowed.
- **Recording** already worked this way: "always" or "never" in a profile decides, and "up to each extension" leaves it.
- **Dropped:** a profile's ring strategy, device choice, routing override and "voicemail" permission, which nothing read.
- **Duplicate** copies the call handling rules too; it used to leave them out.
- **Deleting a profile** keeps the calls, portal, monitoring and recording it set on its extensions, as before. Its rules, ring time, locks and limits on forwarding and star codes go, so an extension's own settings under a lock apply again.
- **Later:** caller ID, hold music, language, voicemail and the rest (step 5).

## Step 4, as built

- **A profile names a class of service**, or leaves it to the extension. An extension's own class comes first, then its profile's, then the setting it had before classes (`toll_allow`, which the API still takes). The extension page says which one counts: "From its profile: National calls".
- **There is no lock here.** Only admins choose a class on an extension, and the API's reset action needs to switch one phone (a room that is checked in) without touching its profile.
- **A profile has tags.** Its extensions count as having them in routing rules. API keys limited to a tag, and the extension list's filter, still go by an extension's own tags, so a tag on a profile never widens what a key can reach.
- **The "Outbound" and "International" boxes are gone** from profiles and extensions. Each profile was given the class that allows the same calls: one of the tenant's own if it matches exactly, otherwise a standard one (`models/profile_calls.go`). A test compares before and after on random mixes. Until a profile is converted its old switches still count, so a failed upgrade can't open calls. Importing a tenant from an older version converts its profiles too.
- **Every tenant starts with three classes:** every call, national calls, internal and emergency only. They can be changed or deleted. Tenants that already had classes keep theirs.
- **A class in use can't be deleted**, by a profile either. A class that's gone anyway allows only internal and emergency calls.
- **Deleting a profile** leaves its class and tags on its extensions as their own, so no restriction is lifted.
- **API:** `class_of_service_id` and `tags` on `/api/extension-profiles`. `permissions.outbound` and `permissions.international` are refused with a message, rather than ignored. A new profile that names no class leaves calls to the extension.
- **Going back a version:** the older version finds no switches and allows only internal and emergency calls for extensions with a profile, until the boxes are ticked again.

## Step 5, first half, as built

- **A profile can set** the outbound caller ID (name and number), the location, the emergency callback number and the account code. An extension's own value comes first, then its profile's, then the tenant's. One function decides (`models.WithProfile`), and calls, emergency routes, alerts and call records all go through it.
- **Location and emergency number go together.** An extension with a location of its own is somewhere else than its profile says, so it takes neither from the profile. Otherwise responders could be given the profile's address for a phone that isn't there. The page says to set them only if every phone with the profile is in one place.
- **Emergency callback number, in order:** the extension's own; without a location of its own, its profile's; its location's (its own, or else its profile's); the default location's; the outbound number.
- **Deleting a profile** leaves all of these on its extensions as their own. Deleting a location clears it from profiles too, and their extensions go back to the default one.
- **Routing rules on the profile page:** the page lists the rules that apply by the profile's tags, or its class of service's, with their place in the table. "Add a rule" opens the same form as Routing Rules, filled in with a tag that no other profile has. The profile is given that tag when the rule is saved. The rule goes last in the table, and the form says so.
- **API:** `outbound_caller_id_name`, `outbound_caller_id_number`, `emergency_caller_id_number`, `location_id` and `account_code` on `/api/extension-profiles`.

## Step 5, second half, as built

- **Audio, transcripts and voicemail email** are the same settings the tenant, plan and system have: hold music, language, which recordings and live calls are transcribed, whether voicemail is emailed, with the recording, deleted afterwards, and when it is transcribed. A profile's value sits between the tenant's and the extension's own (`models/profile_settings.go`). A value the plan or system locks still wins. The extension page says "from the extension profile …".
- **A mailbox can now set** whether it's emailed, whether messages are deleted afterwards, and when they are transcribed. Before, only the tenant could. Without that, deleting a profile would have changed those for its extensions.
- **Voicemail on or off** is "up to each extension", always or never, as recording is. Always and never decide over the extension's own switch, because every extension has that switch either on or off, so there is no "not set" to fill in. Always makes the missing mailboxes, within the plan's limit. Never keeps the mailbox and its messages, and other places can still send calls to it. The portal can't change it while a profile decides.
- **Ring tone** is a name sent to the phones, as numbers and ring groups have. It is new on extensions too. It counts for calls to the extension itself, and a tone from the number or ring group comes first. It isn't passed on when the call is forwarded.
- **Pickup groups:** the groups an extension is in and those it picks up from are each its own, or else its profile's.
- **Recording on demand** is the star code pressed during a call (`*3`), so the Recording section has the same switch as that code under Features, not a second one.
- **Deleting a profile**, or taking an extension off it on the extension's page, leaves all of these with the extension as its own. A test compares before and after on random mixes. Star codes turned off are the exception, as before: extensions have nowhere to keep them.
- **API:** `ring_tone`, `call_group`, `pickup_group`, `permissions.voicemail` and `settings` on `/api/extension-profiles`; `GET /api/extension-profiles/:id/settings`.
- **Not in profiles:** the softphone switch, and AI summaries.

## More choices, as built

- **A greeting per voicemail step** (`models/call_greeting.go`): the mailbox's usual one, the standard one, a recording from Audio → Recordings (the provider's shared ones too) or one the extension's user made in the portal. A profile's rules can't use a user's own. The step names the row, not the file, so a recording that's made again keeps playing. A greeting in use can't be deleted. If its file has gone anyway, callers hear the mailbox's usual greeting.
- **Contacts** (`models/call_people.go`): whether the caller is in the tenant's shared contacts, the extension's own from the portal, or either. Numbers are compared in international format for the tenant's country, however they were typed. A withheld number is nobody's contact. Archived contacts don't count.
- **Availability** of the extension itself or a colleague: free, not free, on a call, not signed in, on do not disturb, or marked as away or busy. Free means signed in, not on a call, and with the status available. The switch is asked when the rule is reached, once per point of the call (`services/esl/line_state.go`). If it doesn't answer, no availability condition matches, except where their status decides it.
- **A person's status** (`models/user_status.go`) is available, busy, away or do not disturb, picked at the top of the portal, with a note of their own and a time it ends.
  - Do not disturb is the extension's real setting, the same as the checkbox and the star code. When a picked one ends, a do not disturb turned on another way stays. Busy and away only tell people: phones still ring unless a rule says otherwise.
  - People can save up to 12 statuses with their notes to pick again. Nobody else sees that list.
  - Colleagues see the status and note in the softphone, the transfer window and the directory. Administrators see them under Extensions and on the operator panel. Someone left out of the directory isn't shown to colleagues.
  - Rules go by the status, not the note.
- **In the portal** a user can't pick someone who is left out of the directory.
- **"Try a call"** takes the extension's own state from "Your phones" and asks the switch about colleagues.
- **Tenant import** moves greetings to the new ids. A shared recording belongs to the old server, so that step goes back to the mailbox's usual greeting.

## Decided

The suggestions below were taken on 2026-12-29.

1. Should a profile be able to lock call handling, or only suggest it? Suggested: lock, off by default.
2. Should users be able to edit the whole list in the portal, or only the switches and "nobody answers"? Suggested: the whole list, with a switch in the profile.
3. One profile per extension, or several stacked (such as "Sales" and "Can call abroad")? Suggested: one, as tags and classes of service already cover the mixing.
