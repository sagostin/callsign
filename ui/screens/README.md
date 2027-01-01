# Screens

Takes a picture of every tenant admin, system admin and user portal page, its tabs, its "New" form and its first "Edit" form, and measures common faults on each. Use it before and after a UI change, or to review a whole area at once.

It needs Node 22 or later and Chrome or Chromium, and nothing from npm. It opens forms and never saves one.

```bash
# from ui/, against a development server only: other hosts are refused
export SCREENS_URL=http://127.0.0.1:5173 SCREENS_USER=... SCREENS_PASS=...   # a system admin

node screens/seed.mjs up            # makes a sample tenant and prints its id
SCREENS_TENANT=<id> node screens/run.mjs
SCREENS_TENANT=<id> node screens/run.mjs 'Inbound Calls'  # one area, group or page

# the user portal, as an extension. Set SCREENS_PORTAL_PASS before "seed.mjs up"
SCREENS_PORTAL=201@<the tenant's domain> SCREENS_PORTAL_PASS=... node screens/run.mjs
node screens/seed.mjs down <id>     # deletes the sample tenant
```

Pictures, `index.html` (a gallery by menu group) and `report.json` go to `SCREENS_OUT`, by default `callsign-screens` in the system's temporary folder. Set `SCREENS_WIDTH=390` for a phone's width, and `CHROME` if the browser isn't found.

| File | |
|---|---|
| `pages.mjs` | the pages, by menu group. Add a page here when you add it to `src/components/layout/menus.js` |
| `audit.mjs` | what is measured: fields without a linked label, buttons without a name, text cut off, sideways scrolling, raw values, actions that run together, "gateway" for a trunk |
| `run.mjs` | signs in, opens each page in four tabs, takes the pictures |
| `seed.mjs` | the sample tenant |
