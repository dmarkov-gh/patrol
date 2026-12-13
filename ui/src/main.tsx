// First: react-dom reads the commit trail's hook when it is evaluated.
import './lib/commit-trail-install'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'

import { App } from './app/app-shell'
import { ErrorBoundary } from './app/error-boundary'
import { installPageErrors } from './lib/page-errors'
import { installPreloadReload } from './lib/preload'
import { applyTheme, isDark, readTheme } from './lib/theme'
import './index.css'

// The theme applies before the first paint, so colors do not transition in from the other one.
applyTheme(isDark(readTheme()))

installPageErrors()
installPreloadReload()

const root = document.getElementById('root')
if (!root) throw new Error('#root is missing')

createRoot(root).render(
  <StrictMode>
    <ErrorBoundary>
      <App />
    </ErrorBoundary>
  </StrictMode>,
)
