import { onTestFinished, vi } from 'vitest'

// updateTrail() drops notes older than 5 s, so a count read on the real clock can fall mid-test.
export function freezeTrailClock(): void {
  vi.useFakeTimers({ toFake: ['Date'], now: Date.now() + 10_000 })
  onTestFinished(() => {
    vi.useRealTimers()
  })
}
