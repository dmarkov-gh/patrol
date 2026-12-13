export const isFixture = () => !!document.querySelector('meta[name="patrol-fixture"]')

// The patrol preview switches states with ?state=unreachable|locked|armed|stale|seen|new|offline|gone|hb-stale|paired|you|query|asks|issue-ask|held|frozen|stopping|clearing|code|alone|land|leaders|docker-off|docker-failed|docker-starting|docker-stopping|docker-partial|docker-none|docker-unset|docker-blank|remote-ok|remote-missing|remote-funnel|remote-unknown|remote-failed|remote-off|remote-stopped|remote-paired|remote-pairing|remote-claim|remote-lan-none|remote-lan-made|remote-lan-expiring|remote-lan-renamed|remote-lan-check|remote-lan-passed|remote-lan-failed|remote-lan-entry-off|remote-lan-entry-on|remote-lan-entry-qr|remote-lan-entry-claim|remote-lan-entry-closed|remote-lan-entry-failed|sent|calm|capped|internet|intake-off|flash-ok|flash-fail|crash|page-crash|tailnet|tailnet-lan|passkey-add|passkey-late|passkey-cancel|confirm-open|pair|pair-lan|installed|pair-installed|epics-open.
export const fixtureState = () => (isFixture() ? new URLSearchParams(location.search).get('state') : null)

// With &land=moved a phone's Land in the preview is refused, as when the change moved after the screen loaded.
export const fixtureLandMoved = () => isFixture() && new URLSearchParams(location.search).get('land') === 'moved'
