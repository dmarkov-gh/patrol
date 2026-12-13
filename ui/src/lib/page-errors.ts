import { reportPageError } from './api'
import { commitTrail } from './commit-trail'
import { updateTrail } from './update-trail'

const sent = new Set<string>()
// React's update loop error, minified or not.
const LOOP = /React error #185\b|Maximum update depth exceeded/

// reportOnce sends one distinct message at most once per page load.
export function reportOnce(message: string, detail: string): void {
  if (!message || sent.has(message)) return
  sent.add(message)
  // The server cuts a long detail, so the route and the trail go ahead of the stack.
  const measured = updateTrail()
  const commits = LOOP.test(message) ? commitTrail() : ''
  const lines = [
    `route: ${location.hash || '#/'}`,
    measured && `measured: ${measured}`,
    commits && `commits: ${commits}`,
    detail,
  ]
  void reportPageError(message, lines.filter(Boolean).join('\n'))
}

function describe(reason: unknown): [string, string] {
  if (reason instanceof Error) return [reason.message, reason.stack ?? '']
  return [String(reason), '']
}

// installPageErrors reports uncaught errors and unhandled rejections.
export function installPageErrors(): void {
  window.addEventListener('error', e => {
    const [message, detail] = e.error ? describe(e.error) : [e.message, '']
    reportOnce(e.error ? message : e.message, detail)
  })
  window.addEventListener('unhandledrejection', e => {
    const [message, detail] = describe(e.reason)
    reportOnce(message, detail)
  })
}
