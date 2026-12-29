import { lazy } from 'react'

// The desk loads when Bridge draws the Tasks page.
export const LazyDesk = /* @__PURE__ */ lazy(() => import('./desk').then(m => ({ default: m.TaskDesk })))

// New chat over the page, loaded as the hero opens it.
export const LazyLauncher = /* @__PURE__ */ lazy(() => import('./launcher').then(m => ({ default: m.Launcher })))
