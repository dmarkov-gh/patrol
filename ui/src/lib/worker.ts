import { isFixture } from '../fixtures/fixture'
import { fullPhone } from './entry'

// The worker draws the screen of a cold start without patrol.
export function registerWorker(): void {
  if (!fullPhone() || isFixture() || import.meta.env.DEV || !('serviceWorker' in navigator)) return
  navigator.serviceWorker.register('/patrol/assets/app/sw.js', { scope: '/patrol' }).catch(() => {})
}
