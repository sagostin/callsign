# Call handling and extension profiles

**Status, 2026-12-29: proposed, not built.**

One ordered list decides what happens to a call for an extension. A profile can hold the same list, and everything else a group of extensions shares.

## Today

An extension's calls are decided by six things over two tabs: ring strategy, always forward, forward on busy / no answer / not signed in, follow me, the no-answer action, and rules. They overlap ("find me" in a rule is follow me again), and the order they run in isn't shown anywhere:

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

Quick switches stay on top for what people change every day: **do not disturb** and **forward everything to…**. They, `*72`, `*73`, `*78`, `*21` and the user portal write the same rows.

## Where a row comes from

Each "when" uses the first level that has rows for it:

> extension → profile → tenant → built in (ring 25 s, then voicemail)

Inherited rows are shown in grey with where they come from, and a button to change them for this extension. A profile can **lock** a "when", so its extensions follow it; the tab says so. A **Try a call** box (caller, time, state) shows which row runs and why.

This is one change in order: today a profile's rules run after the extension's forwarding even when the extension has rules of its own. Moving existing settings over keeps what each extension does now.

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

1. **One list behind the scenes.** Store and run rows with steps; copy existing settings into them; keep the old fields readable by the API. Test old against new, for every mix of settings.
2. **The Call handling tab** and the portal's page, with "Try a call". The Forwarding tab goes.
3. **Profiles in sections**, with inheritance and locks. Unused profile fields go.
4. **Calling out:** class of service and tags in profiles; the two boxes go.
5. **The rest of the sections**, and rules from the profile page.

## To decide

1. Should a profile be able to lock call handling, or only suggest it? Suggested: lock, off by default.
2. Should users be able to edit the whole list in the portal, or only the switches and "nobody answers"? Suggested: the whole list, with a switch in the profile.
3. One profile per extension, or several stacked (such as "Sales" and "Can call abroad")? Suggested: one, as tags and classes of service already cover the mixing.
