import { lazy } from 'react'

// The review pages load when their route opens.
export const LazyReviewPage = /* @__PURE__ */ lazy(() => import('./review').then(m => ({ default: m.ReviewPage })))
export const LazyInspector = /* @__PURE__ */ lazy(() => import('./inspector').then(m => ({ default: m.Inspector })))
// The desk loads when Bridge draws the Reviews page.
export const LazyReviewDesk = /* @__PURE__ */ lazy(() => import('./desk').then(m => ({ default: m.ReviewDesk })))
