# Routing rules

One ordered table decides how a call leaves: match a number, change it, send it somewhere, and say who may use it. There is a global table (the provider's) and one per tenant. It replaces having carrier routes, tenant routes and outbound dial plans side by side.

**Status, 2026-12-29:** step 1 is built. Steps 2 to 5 are the plan.

## A rule

| Part | Options | Built |
|---|---|---|
| **Match on** | the number in international format (after the tenant's country translates it), or exactly the digits dialled | ✔ |
| **Match** | prefix and length, or a pattern | ✔ |
| | who is calling (extension tag), schedule | step 3 |
| **Change** | remove digits, add digits | ✔ |
| | caller ID to show | step 3 |
| **Send to** | a trunk, then a spare trunk | ✔ (global rules) |
| | a named global rule, a destination inside the tenant, "refuse" | step 2 |
| | the tenant's own trunk | step 5 |
| **Who may use it** | call class (premium, …) | ✔ |
| | tags, a code | steps 3 and 4 |

Rules are tried in order and **the first match decides**. A call the matching rule refuses is refused: it doesn't fall to a later, more general rule. A rule whose trunk is off is passed over.

A tenant's rules are tried before the global ones. What none of them match goes to the global table, as every call does today.

## Not tied to one country's numbers

Translation to international format makes one rule work for tenants in every country, and stays the default. Rules that match **as dialled** see the digits as typed: `9` for an outside line, `7xxx` for a branch office, a carrier's own short codes.

- Feature codes, menus, queues and the tenant's own extensions come before these rules. `1002` rings 1002 even if a rule sends `1xxx` elsewhere.
- Call permissions and blocks are checked against the number left after removing digits. `9 011 44…` is an international call.
- `911` is never read as `9` and then `11`. `9911` is a call to 911, with everything that brings (caller ID, location, alerts, no line limit).

## One engine

`models.PickRule` decides for every kind of call. Faxes, callbacks, broadcasts, on-call alerts and forwards call it directly. For a call dialled on a phone, the switch asks for the dialplan with the number and the channel's variables; the tenant's dialplan is cached, and the one rule this call takes is put into it (`handlers/freeswitch/dialplan_route.go`).

Always outside the rules, so no rule can turn them off: emergency calls, call blocks, call permissions, line limits.

## Tags and codes (steps 3 and 4)

**Tags** say who a rule is for. A rule can require one or more; an extension has tags already, and a class of service can grant them. A caller without the tag is refused, or asked for a code if the rule takes one.

**Codes** unlock a rule for one call. The caller hears a prompt, enters the code, and the call goes out or is refused.

| Where a code is checked | How |
|---|---|
| The tenant's own list | code, name, account code, the tags it unlocks, expiry, on/off. Stored hashed |
| An outside system | a signed request with the code, the caller and the number. It answers yes or no, and can name the account code. No answer in time means no, unless the tenant keeps a list to fall back on |

- The account code goes on the call record, so calls can be billed to a client or matter. The code itself is never logged or shown.
- Wrong codes are limited per extension and reported.
- **A global rule can be restricted.** The provider marks it "needs a code"; each tenant supplies the codes or the outside system. A tenant with neither can't use the rule, and can't lift the restriction.
- Nobody can enter a code for a fax, broadcast, callback or forward. They may use a restricted rule only through a tag on the extension responsible.
- Emergency calls are never asked for a code.

## Who controls what

| Provider | Tenant admin |
|---|---|
| Global rules, their order and restrictions | Their own rules and order |
| Which trunks and named rules each tenant may pick | Picks among those |
| Whether a tenant may add its own trunks (off by default) | Adds them, once allowed |
| | Codes, tags, the outside system that checks codes |

## Steps

1. ✔ One engine for every call; match as dialled; "first match decides" everywhere.
2. Tenant rules: a page with an orderable table, and which trunks and named global rules each tenant may use. A "try a number" box that shows the rule it takes and why. A trunk that belongs to a tenant is usable only by that tenant.
3. Tags on rules, caller and schedule conditions, caller ID per rule.
4. Codes: the prompt, the tenant's list, account codes on call records, then the outside check.
5. Tenants' own trunks. Every trunk's address is trusted by the attack protection for the whole server today; a tenant's must not be. Then calls in on those trunks, for numbers the provider has approved.
