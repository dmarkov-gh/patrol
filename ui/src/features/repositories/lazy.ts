import { lazy } from 'react'

export const LazyRepoCard = /* @__PURE__ */ lazy(() => import('./repo-card').then(m => ({ default: m.RepoCard })))
export const LazyReposList = /* @__PURE__ */ lazy(() => import('./repos').then(m => ({ default: m.ReposList })))
