import { lazy } from 'react'

export const LazyConfigPage = /* @__PURE__ */ lazy(() => import('./config').then(m => ({ default: m.ConfigPage })))
