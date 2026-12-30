# Routing rules

One ordered table decides how a call leaves: match a number, change it, send it somewhere, and say who may use it. There is a global table (the provider's) and one per tenant. It replaces having carrier routes, tenant routes and outbound dial plans side by side.

**Status, 2026-12-29:** all five steps are built.

## A rule

| Part | Options | Built |
|---|---|---|
| **Match on** | the number in international format (after the tenant's country translates it), or exactly the digits dialled | ✔ |
| **Match** | prefix and length, or a pattern | ✔ |
| | a number list: only numbers on it, or only those not on it | ✔ |
| | who is calling (extension tag), time condition | ✔ (tenant rules) |
| **Change** | remove digits, add digits | ✔ |
| | caller ID to show | ✔ (tenant rules) |
| **Send to** | a trunk, then a spare trunk | ✔ |
| | the trunks a number list names for the number | ✔ |
| | a named global rule, "refuse" | ✔ (tenant rules) |
| | a destination inside the tenant | ✔ (tenant rules) |
| | the tenant's own trunk | ✔ |
| **Who may use it** | call class (premium, …) | ✔ |
| | tags | ✔ (tenant rules) |
| | an account code | ✔ |

Rules are tried in order and **the first match decides**. A call the matching rule refuses is refused: it doesn't fall to a later, more general rule. A rule whose trunk is off is passed over.

A tenant's rules are tried before the global ones. What none of them match goes to the global table.

## Not tied to one country's numbers

Translation to international format makes one rule work for tenants in every country, and stays the default. Rules that match **as dialled** see the digits as typed: `9` for an outside line, `7xxx` for a branch office, a carrier's own short codes.

- Feature codes, menus, queues and the tenant's own extensions come before these rules. `1002` rings 1002 even if a rule sends `1xxx` elsewhere.
- Call permissions and blocks are checked against the number left after removing digits. `9 011 44…` is an international call.
- `911` is never read as `9` and then `11`. `9911` is a call to 911, with everything that brings (caller ID, location, alerts, no line limit).

- The countries themselves are a list system admins can add to (Global Settings → Countries, `models/custom_country.go`): calling code, international prefix, what is dialled before national numbers, how long those are, and emergency numbers. `KnownCountries()` is the built-in list with the added ones.

## Emergency routes

Calls to emergency numbers have their own routes (System Routing → Emergency, `models/emergency_routes.go`), so 911 doesn't depend on how the ordinary rules are set up.

- A route is a list of trunks, tried in order, for everyone, a country, a tenant, or one of its locations. **The closest one to the caller is used.** The wider ones are its spares, then any carrier route that sends the number the same way. With none set, emergency calls take the carrier routes, as before.
- Where a caller is comes from their extension (its location, else the tenant's default one), on the channel as `callsign_location`. It follows in-call transfers.
- The number is sent as dialled. `EmergencyNumbers` are emergency numbers for every tenant. Those a system admin adds to a country (15, 17 and 18 in France, say) count only for its tenants, and can't be added while one of them uses the number (`Country.IsEmergency`). A number on the shared list that isn't one in the tenant's country rings the tenant's own extension if there is one: 110 is the police in Germany and may be a desk in the US.
- Only the provider can set them. Tenants see, for each location, whether the numbers people dial in their country go anywhere; so does the setup checklist. The check is of routes and trunks that are on. It doesn't ask the carrier.
- A trunk that an emergency route uses can't be deleted. A location's route goes with the location.
- For an hour after an emergency call, call blocks and the line limit don't stop incoming calls: emergency services may be calling back.
- A trunk that refuses the call or is unreachable is passed at once. One that never answers holds the call up until the switch gives up on it.

## Dial Plan Viewer

Outbound Calls → Dial Plan Viewer (`handlers/freeswitch/plan_view.go`) shows every step of a tenant's generated dial plan in order, what each does and where to edit it. With a number it marks the way a call goes, from an extension or from outside, now or at another time.

- **It reads the generated XML back**, the same parts the switch is sent (`dialplanParts`), so it can't drift from what calls get. `services/planwalk` follows the switch's rules: a step that only partly matches still runs what it had collected, and what a step sets isn't seen by later conditions unless it's inline.
- A phone's call starts with the variables the directory gives that extension. Routing rules are picked by the same code as a real call.
- Where a transfer starts the plan again, each pass is shown on its own.
- It stops where CallSign takes over: "Rings the extension" doesn't say whether that extension forwards its calls, and a feature code's own work isn't followed.
- It says so when it can't tell: a hand-written plan may ask the switch something only a real call can answer.
- Tenants don't see the names of the provider's trunks, here or in the raw XML. They do see the provider's rules and global dial plans, marked as the provider's.

## One engine

`models.PickRule` decides for every kind of call. Faxes, callbacks, broadcasts, on-call alerts and forwards call it directly. For a call dialled on a phone, the switch asks for the dialplan with the number and the channel's variables; the tenant's dialplan is cached, and the one rule this call takes is put into it (`handlers/freeswitch/dialplan_route.go`).

Always outside the rules, so no rule can turn them off: emergency calls, call blocks, call permissions, line limits.

The provider's block list (System → Block List, `models/provider_block.go`) is checked before a tenant's own. It has its own table, and is looked up for each call instead of being written into every tenant's dialplan, so a long list costs no more than a short one and a change applies to the next call.

## Tenant rules

- **What a tenant may use is off until the provider allows it**, trunk by trunk and route by route (Tenants → the tenant → Call Routing). Taking one away stops the rules that use it at once: calls pass them over, and the tenant's page says why.
- **A trunk** the tenant is allowed takes any number its rules send. The provider's own restrictions don't apply there.
- **A named global rule** keeps its own match, digit changes, trunks and call class. If it doesn't take the number, the tenant's rule doesn't match either and the next one is tried. A global rule can be kept for this only ("only calls a tenant's own rule sends here").
- **Refuse** stops the call. It can't stop an emergency call, `9911` included.
- **Emergency numbers never match a tenant's rule.** They take the provider's. No tenant rule stops `9911` either, where a provider's rule takes the 9 off.
- **Tags** limit a rule to extensions with any one of them: their own tags, their extension profile's, or their class of service's. An extension profile's page can add a rule for just its extensions, by a tag of its own. A call from anyone else tries the next rule, or is refused if the rule says so. A call nobody's extension is responsible for (a broadcast, a callback, a caller an IVR or a phone's own transfer key sends back out) has no tags.
- **Hours** are a time condition's: during it, or outside it with its holidays. One that a rule uses can't be deleted.
- **Caller ID** is one of the tenant's numbers. The number someone picks with a feature code for one call wins over it, `*67` still hides the name, and a person calling in who is sent back out keeps their own. Faxes, broadcasts, callbacks and on-call alerts have their own setting. If the tenant loses the number, calls show the caller's usual one.
- **A destination inside the tenant** is for calls someone dials. Faxes, broadcasts, callbacks, forwards and a ring group's outside members skip such a rule, so a group can't ring itself through its own number. After three times round, a call goes out instead.
- Permissions and blocks are checked on the number a rule makes, not only the one dialled. A short code that becomes a number abroad is an international call.
- **A trunk that belongs to a tenant** carries only that tenant's calls, and a global rule can't use it. On upgrade, trunks that global rules already used become the provider's, so nothing changes for calls.
- Exports carry a tenant's rules, with trunks and global rules matched by name on the other server. What the tenant may use isn't carried: the provider there allows it again.

"Try a number" (`models.TryRoute`) runs the same decision as a call, and lists the rules it looked at. It covers the rules, call blocks, permissions, feature codes and the tenant's own numbers, not line limits or hand-written dial plans.

## Number lists

A list of numbers kept outside the rules, for routing decided somewhere else: which numbers are local to an office, which carrier takes which exchange. A tenant has its own (Routing Rules → Number Lists), and so does the provider (System Routing → Number Lists), who allows them to tenants one by one, like trunks. A tenant sees the name of a provider's list, not its numbers.

- **A rule matches numbers on the list, or those not on it**, on top of its own prefix and tags. "Local calls go straight out, the rest need a file number" is two rules: one for the list, then one for any number that asks for a code.
- **The longest entry wins**, then one with an exact length over one without.
- **A line can name trunks**, tried in order, and how to send the number. A rule uses them only when it says so, and uses its own trunk when the line names none it may use. Names are matched without regard to case; a tenant's rule reaches only its own trunks and those it is allowed. The page shows names that aren't known.
- **An empty list, or one that is gone or no longer allowed, passes the rule over**, "not on the list" included. If the database can't be read, the call fails instead of taking a later rule.
- **Emergency numbers are on no list**, and an emergency route can't have one.
- Entries are looked up for each call, so a list of 50,000 costs what a short one does and a change applies to the next call.

**From an address.** CallSign fetches it every 15 minutes to every week, with one header if the address needs a key (stored encrypted, never shown, and not sent on to another site by a redirect). Private addresses are blocked unless the server allows them. A list is replaced whole or not at all: if the fetch fails, a line can't be read, the list is empty, or it has lost more than half of its numbers, the numbers from before stay in use and the page says why. A failed fetch is tried again after 15 minutes. A list that really did shrink is taken with "Use the shorter list".

**Forms it reads**, up to 5 MB, 50,000 numbers, and 20 lists each:

```
number,trunks,send
236338XXXX,carrier-a;carrier-b,XXXXXXXXXX
604200XXXX
+44
```

```json
{"numbers": [{"number": "236338XXXX", "trunks": ["carrier-a"], "send": "1XXXXXXXXXX"}, "604200XXXX"]}
```

and dial plan files with lines such as `Pattern_1,236338XXXX,itsp.carrier-a:XXXXXXXXXX`. An `X` is any digit; the X's in `send` stand for the last digits of the number.

Exports carry a tenant's lists with their numbers. A provider's list is matched by name on the other server.

Deferred (2026-12-30), not needed now: working out local calling areas in CallSign, and a different list for each caller's location (use tags and a rule for each).

## Codes (step 4)

A caller without a rule's tag tries the next rule, is refused, or is asked for an account code. The caller hears a prompt, enters the code and `#`, and the call goes out or is refused.

| Where a code is checked | How |
|---|---|
| The tenant's own list, first | name, code (4 to 16 digits), account code, tags, expiry, on/off |
| The tenant's own system, for codes that aren't on the list | a signed request through one of the tenant's connectors |

Who is asked, and which codes work:

| Rule | Asked | Codes that work |
|---|---|---|
| A tenant's, with tags | extensions without one of the tags | those with one of the tags |
| A tenant's, without tags | everyone | any of the tenant's |
| The provider's | everyone; a tenant can't lift it with a tag | the tenant's, limited to the tags the provider sets, if any |

A rule can instead take **any code, for the call record** (1 to 20 digits, or limits the rule sets): a file number the caller knows, say. Nothing checks it, so it records calls rather than restricting them. If the digits happen to be a code on the tenant's list, its account is recorded and not the digits. The same extensions are asked. A tenant's rule can't make a provider's rule that needs a right code take any.

When a tenant's rule sends a call to a provider's rule and both need a code, one code must open both. With no code that works, the call is refused without asking.

- The account code (the code's name, if it has none) goes on the call record. The code itself is never logged, shown or returned by the API. It is encrypted rather than hashed: a hash of a few digits is quickly guessed, and exports have to carry it.
- Three tries per call. Ten wrong codes from an extension in 15 minutes lock it out of codes for the rest of that time. Wrong codes show in the call's journey.
- The module `accountcode` asks. A right code sends the call back through the dialplan with a signed pass for that call, number and code, so every other rule is checked again. If CallSign isn't there to ask, the call is refused.
- The caller's side is answered to ask. The record's answer time, billing and recording still start when the far end answers. Until then the caller hears a plain ringing tone, not the carrier's own ringing or announcements.
- Only a person who dialled can enter a code. Faxes, broadcasts, callbacks, forwards and on-call alerts may use such a rule only through a tag on the extension responsible.
- Emergency calls are never asked for a code.

### Asking the tenant's own system

Set up on the Account Codes page: a connector (Settings → Integrations) and a path. CallSign posts its usual signed envelope ([INTEGRATIONS_DESIGN.md](INTEGRATIONS_DESIGN.md) section 3), of type `account_code.check`:

```json
{"code": "48213", "number": "+14155550100", "dialed": "4155550100",
 "caller": {"extension": "1001", "name": "Ann", "caller_id": "1001"},
 "needs_tags": [["legal"]], "call_id": "7734c249-…"}
```

`caller.extension` is the one the phone signed in as. `needs_tags` holds lists of tags; the code needs one from each. A check made from the page has `"test": true` and no call.

The answer is a 2xx with at least `valid`, in the first 1 KB:

```json
{"valid": true, "account_code": "M-1042", "name": "Smith v. Jones", "tags": ["legal"]}
```

- `account_code` (text or a number) goes on the call record, else `name`. With neither, the extension's own account code stays.
- For a rule that asks for a tag, the answer has to list it. A plain "valid" doesn't open a restricted route by accident.
- `"valid": false` is a wrong code, and counts towards the lockout.
- Anything else (no answer within the connector's timeout, at most 8 seconds; an error status; no `valid`) refuses the call and isn't counted as a wrong code. Codes on the tenant's list go on working.
- A code on the list that is off, expired or for something else isn't sent.
- The delivery log keeps each check without the code. A check can't be sent again from there.

## Tenants' own trunks

A tenant can connect a carrier itself (Own Trunks) once the provider sets how many it may have (Tenants → Call Routing). Its rules can then send calls there. The provider's trunks that it gave to one tenant are something else: the provider still looks after those, and they work as before.

A tenant's trunk is an address the tenant chose, so it gets no more than that tenant should have:

- **Calls out** go there only by that tenant's rules. Emergency routes and carrier routes can't use it: the tenant could change it at any time.
- **Calls in** reach only that tenant's numbers, which the provider hands out as before. The trunk's address, and others the tenant lists (up to /24), are added to the `providers` access list, and every call from them is checked against the numbers of the tenants whose trunks are there. The trunk a call says it's for can narrow this further but never widen it, since the caller writes it. An address on the provider's own `providers` list, or of a provider's trunk that takes calls in, keeps reaching every number, whoever else names it, and one the provider denies there stays out.
- **The attack protection** treats it like anyone else: wrong passwords from it lead to a ban, and the page shows when that happened. Only calls to numbers that aren't here don't count, as they can't reach anything.
- **Its settings** are limited: the profile, context and extension are fixed, the address can't be private or reserved, no field may use the switch's variables, and a saved password isn't sent to a new address.

Names are shared by the whole server, since the switch knows trunks by name alone, so a name in use is refused, and an imported tenant's trunk gets a number after its name when needed.

Every minute, and on each change, the server looks the addresses up again and makes the switch match (`services/trunks`). Taking the allowance away, or turning the tenant off, unloads its trunks and rules pass them over; giving it back loads them again. Lowering the number only stops new ones. The allowance isn't part of a tenant's export, so on a new server its trunks are off until allowed.

## Who controls what

| Provider | Tenant admin |
|---|---|
| Global rules, their order and restrictions | Their own rules and order |
| Its number lists, and which trunks, named rules and lists each tenant may pick | Picks among those |
| How many trunks of its own a tenant may add (none by default) | Adds them, once allowed |
| | Its own number lists, codes, tags, the outside system that checks codes |

## Steps

1. ✔ One engine for every call; match as dialled; "first match decides" everywhere.
2. ✔ Tenant rules: a page with an orderable table, and which trunks and named global rules each tenant may use. A "try a number" box that shows the rule it takes and why. A trunk that belongs to a tenant is usable only by that tenant.
3. ✔ Tags on rules, caller and schedule conditions, caller ID per rule, and sending a call to a destination inside the tenant.
4. ✔ Codes: the prompt, the tenant's list, account codes on call records, and the outside check.
5. ✔ Tenants' own trunks, for calls out by the tenant's rules and in to its own numbers.
