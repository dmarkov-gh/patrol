import { lazy } from 'react'

// The desk loads when Bridge draws the Tasks page.
export const LazyDesk = /* @__PURE__ */ lazy(() => import('./desk').then(m => ({ default: m.TaskDesk })))
