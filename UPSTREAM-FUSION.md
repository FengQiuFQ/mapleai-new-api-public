# Upstream console adaptation provenance

MapleAI adapts selected console workflows, interface behavior, and interaction
patterns from [kiss-kedaya/sub2api](https://github.com/kiss-kedaya/sub2api).
The audited reference is commit
`77003c18e57a67d0236a7d418f176df52feb1c98` (tree
`38c3e8d80d76578a9aab044fd5df66c2545aae08`). The MapleAI starting point for
this adaptation is commit `854249afbb1a536fd24c749cddb58656b1c7f522`.

The reference frontend uses Vue/Nuxt. MapleAI uses React, TanStack Router/Query,
and its existing Go gateway. Each adaptation preserves the target's actual
authentication, grouping, pricing, and relay contracts. A reference PR's merged
status alone does not establish that its behavior remains at the pinned
reference or that MapleAI has an equivalent implementation.

## License and authorship

- MapleAI retains the project license in `LICENSE`, the original New API
  attribution and additional terms in `NOTICE`, and its existing visible
  attribution location.
- The reference identifies its license as LGPL-3.0-or-later in `README.md` and
  `README_CN.md`. Its license text is retained in `SUB2API-LICENSE.txt`.
- The previous Wei-Shaw/sub2api provider-selection attribution in `NOTICE`
  remains in place. This adaptation adds the kiss-kedaya/sub2api reference
  without replacing earlier authorship.
- Existing source-file attribution remains attached to copied or adapted code.
  In particular, inherited headers identifying `ranxi2001/sub2api` and its
  source commit are preserved when those files are reused.
- The reference's `CLA.md` describes grants to that project's owner. This
  adaptation follows the published source license and existing notices.

## Recorded adaptation map

The following mappings describe behavior adaptations into the target framework.
They are not a record of copying the complete Vue components.

| Reference source | MapleAI source | Adapted behavior |
| --- | --- | --- |
| `frontend/src/composables/useBalanceSyncIndicator.ts` | `web/src/hooks/use-balance-sync-indicator.ts` | Balance indicator lifecycle, delayed idle transition, and change feedback |
| `frontend/src/components/layout/AppSidebar.vue` and `AppHeader.vue` | `web/src/components/layout/components/sidebar-balance-card.tsx`, `app-header.tsx`, and `web/src/styles/motion.css` | Shared balance indicator behavior and breathing/pulse presentation |
| `frontend/src/style.css` | `web/src/lib/motion.ts` and `web/src/styles/motion.css` | Shared easing, press feedback, and page-transition timing |
| `frontend/src/components/dashboard/dashboardUi.ts` | `web/src/lib/theme-color.ts` | Theme-aware color mixing and canvas fallback without copying framework code |
| `frontend/src/App.vue` and theme transition styles | `web/src/lib/theme-transition.ts` and `web/src/context/theme-provider.tsx` | Whole-frame theme transition coordinated with reduced-motion preferences |
| `frontend/index.html` | `web/index.html` | CSS-only initial progress indicator delayed until loading remains visible |

Balance refreshes continue to use MapleAI's `useLiveBalance` query and actual
account data. This map records source provenance; the corresponding change
history and tests record implementation and verification separately.

Additional copied assets, utilities, or component adaptations must be recorded
here with their actual source and target paths, and retain any original file
notices. Provider credentials, server addresses, and deployment configuration do
not belong in this public provenance record.
