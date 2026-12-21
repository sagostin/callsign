---
target: "CallSign admin UI: system admin, tenant admin, scope switcher, top bar"
total_score: 25
max_score: 40
na_heuristics: 
p0_count: 2
p1_count: 2
target_identity: "file:/Users/shaunagostinho/Antigravity/callsign/ui/src/components/layout"
timestamp: 2026-12-21T19-36-57Z
slug: ui-src-components-layout
---
# Critique: CallSign admin UI (system admin, tenant admin, scope switcher, top bar, sidebar)

Method: dual-agent (A: design review · B: detector + browser overlay)

## Heuristics (before fixes): 25/40, Acceptable
1 Visibility 2 · 2 Real world 3 · 3 Control 2 · 4 Consistency 1 · 5 Error prevention 2 · 6 Recognition 3 · 7 Efficiency 1 · 8 Minimalism 3 · 9 Error recovery 2 · 10 Help 1

## Priority issues
- [P0] Lists and settings loaded empty: views read res.data.data after the axios interceptor had already unwrapped {data}. 54 reads in 23 files. FIXED.
- [P0] New Extension / New IVR menu opened as "edit" and failed ("Extension not found"). FIXED.
- [P1] Tenant scope was hidden global state (localStorage), shared across tabs, sent on /system pages; selector and banner disagreed with the sidebar. FIXED (per-tab scope, no tenant header on /system, selector shows real scope, banner merged into an Exit control).
- [P1] Dead top-bar controls: search, Help links, Quick Add routes, My Account for system admins, user menu not keyboard-operable. FIXED.
- [P2] Content clipped at 1024px; inner button icons rendered as 36px grey boxes; missing --spacing-1-5/2-5 tokens; contrast failures on muted text, status pills, primary buttons. FIXED.
- [P2] Sidebar overload (43 links, 12-item group, duplicate Feature Codes) and wrong active states. PARTLY FIXED (regrouped, duplicate removed, active state fixed; no collapsible groups).
- [P2] Inconsistent page headers, primary buttons and row actions across ~80 views. OPEN.
- [P2] Dashboards are KPI tiles of zeros rather than live operational signal. OPEN.

## Detector (B)
layout: gradient-text (fixed, now 0). system: 3 side-tab (status-semantic). admin: 13 side-tab, 1 gray-on-color (false positive). Browser: contrast failures on nav headers, pills, placeholders, subtitles (fixed via tokens); 10px UI text (fixed in chrome and SIP profiles).
