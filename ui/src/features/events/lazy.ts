import { lazy } from 'react'

export const LazyCallsPage = /* @__PURE__ */ lazy(() => import('./calls').then(m => ({ default: m.CallsPage })))
export const LazyEventsPage = /* @__PURE__ */ lazy(() => import('./events').then(m => ({ default: m.EventsPage })))
