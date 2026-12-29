import { lazy } from 'react'

export const LazyPatrolDesk = /* @__PURE__ */ lazy(() => import('./desk').then(m => ({ default: m.PatrolDesk })))
