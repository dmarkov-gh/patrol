import { lazy } from 'react'

export const LazyDeliveriesPage = /* @__PURE__ */ lazy(() =>
  import('./deliveries').then(m => ({ default: m.DeliveriesPage })),
)
export const LazySubscriptionsPage = /* @__PURE__ */ lazy(() =>
  import('./subscriptions').then(m => ({ default: m.SubscriptionsPage })),
)
