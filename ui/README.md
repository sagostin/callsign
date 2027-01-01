# CallSign UI

The web pages of CallSign: the user portal with its softphone (`/`), the
tenant admin pages (`/t/<tenant>/admin`) and the system admin pages
(`/system`). Vue 3 and Vite; it needs the [API](../api) beside it.

How it is put together, with its routes, services and components, is in
[FRONTEND.md](../docs/FRONTEND.md). Setting up a server is in
[SETUP_AND_USAGE.md](../docs/SETUP_AND_USAGE.md).

```bash
npm install
npm run dev       # http://localhost:5173, passing /api on to the API
npm test          # the tests in tests/
npm run build     # into dist/
```

`npm test` covers the logic behind the pages (who sees what, settings in
words, form checks, the menu editor) and that every menu entry and link leads
to a page. How the pages look is checked with [the picture tool](screens/README.md),
which opens each one in a real browser and reports faults.

The licence is in [LICENSE.md](../LICENSE.md).
