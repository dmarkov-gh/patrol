import { lazy } from 'react'

export const LazyEventsPage = /* @__PURE__ */ lazy(() => import('./events').then(m => ({ default: m.EventsPage })))
