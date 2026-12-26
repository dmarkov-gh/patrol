import { lazy } from 'react'

// The Issues pages load when their route opens.
export const LazySteward = /* @__PURE__ */ lazy(() => import('./page').then(m => ({ default: m.Steward })))
// The desk loads when Bridge draws the Issues page.
export const LazyIssueDesk = /* @__PURE__ */ lazy(() => import('./desk').then(m => ({ default: m.IssueDesk })))
