export const isFixture = () => !!document.querySelector('meta[name="patrol-fixture"]')

// The patrol preview switches states with ?state=unreachable|locked|armed|stale|seen|new|offline|gone|hb-stale|you|query|asks|issue-ask|held|frozen|stopping|clearing|code|alone|land|land-pairs|land-mockup-result|land-no-pairs|leaders|docker-off|docker-failed|docker-starting|docker-stopping|docker-partial|docker-none|docker-unset|docker-blank|mac-off|mac-free|mac-screen|mac-failed|mac-runs|mac-unread|mac-error|mac-battery|mac-alone|remote-ok|remote-missing|remote-funnel|remote-unknown|remote-failed|remote-off|remote-stopped|remote-paired|remote-pairing|remote-claim|remote-lan-none|remote-lan-made|remote-lan-expiring|remote-lan-renamed|remote-lan-check|remote-lan-passed|remote-lan-failed|remote-lan-entry-off|remote-lan-entry-on|remote-lan-entry-qr|remote-lan-entry-claim|remote-lan-entry-closed|remote-lan-entry-failed|sent|calm|crowd|quiet|capped|internet|intake-off|flash-ok|flash-fail|crash|page-crash|tailnet|tailnet-lan|passkey-add|passkey-late|passkey-cancel|confirm-open|push-off|push-on|push-none|pair|pair-lan|installed|pair-installed|phone-outdated|phone-gone|deputy-unset|deputy-off|deputy-1|deputy-3|deputy-empty|deputy-check-counted|deputy-check-waiting|deputy-check-lost|deputy-check-widened|deputy-due|hunt-queued|hunt-failed|hunt-first|hunt-all|classes-empty|classes-rare|summary-writing|summary-ready|epics-open|config-refused|calls-bare|text-large|text-larger|read-failed|read-retry|figure-loading|figure-failed|empty|refused.
export const fixtureState = () => (isFixture() ? new URLSearchParams(location.search).get('state') : null)

const FAILABLE = /^\/patrol\/api\/(job-runs\?|journal\?kind=feature\.state|feature\/[^/]+\/sessions)/
const FIGURE = /^\/patrol\/api\/area\/[^/]+\/figure\//
const DOWN = '503 patrol is not running'
const failedOnce = new Set<string>()

// read-failed and figure-failed fail every try, read-retry the first alone; figure-loading never answers.
export function fixtureRead(path: string, signal?: AbortSignal): Promise<never> | undefined {
  const state = fixtureState()
  if (FIGURE.test(path)) {
    if (state === 'figure-loading') return new Promise(() => {})
    return state === 'figure-failed' ? Promise.reject(new Error(DOWN)) : undefined
  }
  if ((state !== 'read-failed' && state !== 'read-retry') || !FAILABLE.test(path)) return undefined
  return new Promise((_, reject) => {
    if (state === 'read-retry' && failedOnce.has(path)) return
    // StrictMode aborts its first read at once: that one is not the failure.
    queueMicrotask(() => {
      if (!signal?.aborted) failedOnce.add(path)
      reject(new Error(DOWN))
    })
  })
}
