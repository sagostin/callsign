# Sites

**Status, 2027-01-02:** step 1 is built: the Sites page, a site on extensions and in their import, and its caller ID, hold music, language, time zone and emergency address. Steps 2 to 4 are not. The opening hours field comes with step 2.

One tenant for a company with several offices. Each has its own hours, main number, caller ID, time zone, hold music and language, and can have an admin who sees only that office. Everyone keeps one extension list, one directory and free calls between offices.

A tenant with one office never sees any of this: the fields appear once a site exists.

## A site isn't a location

Today's locations are emergency addresses. Building sites on them would break in two places:

- **One office can need several addresses.** Responders may have to be told the floor or wing, so an office of three floors has three locations.
- **A home worker belongs to an office but isn't there.** Ann works for Boston, with Boston's hours and caller ID. Her emergency address is her home.

So a site is a record of its own, and points at the location that is its main address. Locations stay as they are.

## What a site has

| | Used for | When empty |
|---|---|---|
| Name | lists, filters, reports | required |
| Main address (a location) | emergency calls from people with no location of their own | the tenant's default location |
| Main number | caller ID of its people | the tenant's fallback caller ID |
| Time zone | call rules, statuses, scheduled calls, times in voicemail emails | the tenant's |
| Opening hours (a time condition) | anything set to "the site's hours" | that choice doesn't match |
| Hold music | its people's calls, its numbers and queues | the tenant's |
| Language of prompts | its people, and callers to its numbers | the tenant's |

## What belongs to a site

Each of these gets an optional site: extensions, numbers, queues, ring groups, menus, time conditions, call flows, mailboxes that aren't an extension's, and devices that aren't assigned to anyone. A device with lines and an extension's mailbox follow the extension.

With no site, it belongs to the whole company and works as today.

Extension numbers stay unique across the tenant. Calls, transfers, pickup, parking, paging and the directory work across sites.

## The settings order

For hold music, language and caller ID, the most specific value wins:

> server → plan → tenant → **site** → extension profile → the extension's own

A profile comes after the site because someone chose to put that value on those people. A "Front desk" profile with its own hold music keeps it in every office, and one that sets nothing takes the office's.

Most of this goes through a few shared functions (`extensionLayers`, `outboundCallerID`, `TenantLocation`), so the site is added there and not in every caller. About 30 places ask for the tenant's time zone. Those about one person move to the site's. Reports, fax headers and sending windows for broadcasts stay on the tenant's.

**Emergency calls don't follow that order.** An address must say where the person is:

> the extension's own number → its own location → **its site's main address** → its profile's number or location → the tenant's default

A profile shared by two offices can't be right about both, so the site comes first. Routing of emergency numbers by location uses the same answer. Nothing changes for an extension without a site.

## "The site's hours"

Anywhere a time condition can be chosen, **The site's hours** can be too. It's looked up when the call comes in: on a number, the number's site, and in an extension's or profile's rules, the extension's site.

One profile with "outside the site's hours, go to voicemail" then works for every office. Today that takes a profile per office.

A site without hours never matches. The rule is skipped, and the page says so when it is saved.

## Calls, history and reports

A call record keeps two sites, as they were at the time of the call:

- **Where it started:** the caller's site for a call someone made, the number's for a call that came in.
- **Who answered:** the site of the extension that took it.

Call history and every report section get a site filter, and volume, extensions and queues can be grouped by site. A call from Boston to Denver shows under both. Calls from before the upgrade have no site.

Routing rules can match a site, next to tags: "outside calls from Denver use the Denver trunk".

## Admins of one site

A permission group gets a list of sites. Empty means all of them, as now.

An admin limited to Denver:

- sees and changes what belongs to Denver, as far as the group's areas allow
- sees calls, recordings and live calls that started or were answered there
- picks any colleague, queue or menu of the company as a place to send calls, by name and number
- sees shared things (no site) only as names to pick from
- makes new things in Denver only, and can't move them to another site
- can't edit the site itself, except its opening hours

These areas can be limited: live calls, history, recordings, extensions, voicemail, devices, numbers, hours, and menus, ring groups and queues. The others (outbound routing, trunks, settings, audio, texting, fax, conferences, broadcasts) are about the whole company, so a limited group can't include them. Fax and texting could follow once their boxes and numbers have a site.

**This is the risky part.** A missed check shows one office another's recordings. So it is closed unless opened:

- Each admin route says how it is limited: a list that is filtered, a record that is checked before the handler runs, or names only. A route that says nothing is refused for these admins.
- A test walks every route and fails on one that isn't covered, as `admin_areas.go` does for areas.
- A second test signs in as a Denver admin and tries every route on Boston's records.
- Live events over the websocket, exports, downloads and links in alerts go through the same check.
- What a new destination, member or agent points at is checked too, not only the record being saved.
- A site can't be deleted while a group is limited to it, because an empty list means everything.

## Steps

Each is useful alone and is its own pull request.

| | What | Done when |
|---|---|---|
| 1 (built) | **Sites and their people.** The page, a site on extensions (also in the import, and by picking people on the site's page), caller ID, hold music, language, time zone and emergency address | someone in Denver calls out with Denver's number, and an emergency test call from their phone gives Denver's address |
| 2 | **Calls coming in.** A site on numbers, queues, ring groups, menus and hours, "the site's hours", site filters in the lists, and sites in routing rules | one shared profile sends Boston's calls to voicemail at 5 pm in Boston and Denver's at 5 pm in Denver |
| 3 | **History and reports** by site | a report of Denver's answered calls matches the calls made in the test |
| 4 | **Admins of one site** | a Denver admin manages Denver, and every route refuses them Boston |

Backups, tenant copies and the public API carry sites from step 1.

## Left out

- **A voice per site for text read aloud.** The tenant's is used. A menu can already pick another.
- **Sites inside sites**, such as regions.
- **Limits or billing per site.** Account codes and reports by site cover most of it.
- **Carrying on when a site loses its internet.** That needs equipment on site.

## To decide

1. **Profile over site** for hold music, language and caller ID. Proposed: yes.
2. **Site over profile** for the emergency address. Proposed: yes.
3. **Can an admin of one site see shared queues and menus in full?** Proposed: no, names only. They would otherwise read or change what other offices rely on.
