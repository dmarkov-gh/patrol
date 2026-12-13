import { lazy } from 'react'

// The kit loads when its page opens; its summary, which counts the catalog, with the first hover.
export const LazyKit = /* @__PURE__ */ lazy(() => import('./kit').then(m => ({ default: m.Kit })))
export const kitSummary = () => import('./catalog').then(c => `${c.GROUPS.length} groups · ${c.KIT_ITEMS} items`)
