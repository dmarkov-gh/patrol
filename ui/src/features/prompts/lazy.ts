import { lazy } from 'react'

export const LazyInstructions = /* @__PURE__ */ lazy(() =>
  import('./instructions').then(m => ({ default: m.Instructions })),
)
