import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { installWaapiGuard } from './waapi-guard'

const reportOnce = vi.hoisted(() => vi.fn<(message: string, detail: string) => void>())
vi.mock('./page-errors', () => ({ reportOnce }))

// Refuses with a TypeError, as WebKit does.
class Effect {
  target: Element
  keyframes: { offset?: number[] } | null
  timing: KeyframeEffectOptions
  constructor(target: Element, keyframes: { offset?: number[] } | null, timing: KeyframeEffectOptions) {
    const offsets = keyframes?.offset ?? []
    const badOffset = offsets.some((o, i) => !(o >= (offsets[i - 1] ?? 0) && o <= 1))
    if (!(Number(timing.duration) >= 0) || badOffset || timing.easing === 'bad') throw new TypeError('Type error')
    this.target = target
    this.keyframes = keyframes
    this.timing = timing
  }
}

const element = document.createElement('div')
element.className = 'chip'
element.dataset.lane = '7'

function build(keyframes: PropertyIndexedKeyframes, timing: KeyframeEffectOptions) {
  const effect: unknown = new globalThis.KeyframeEffect(element, keyframes, timing)
  if (!(effect instanceof Effect)) throw new Error('not built by the stub')
  return effect
}

describe('installWaapiGuard', () => {
  beforeEach(() => {
    reportOnce.mockReset()
    vi.stubGlobal('KeyframeEffect', Effect)
    installWaapiGuard()
  })
  afterEach(() => vi.unstubAllGlobals())

  it('retries a refused effect with sanitized timing and reports the element', () => {
    const effect = build({ opacity: [0, 1, 0], offset: [-0.5, 0.6, 0.4] }, { duration: -20, endDelay: NaN })

    expect(effect.timing).toEqual({ duration: 0, endDelay: 0 })
    expect(effect.keyframes).toEqual({ opacity: [0, 1, 0], offset: [0, 0.6, 0.6] })
    expect(reportOnce).toHaveBeenCalledTimes(1)
    const detail = reportOnce.mock.calls[0]?.[1]
    expect(detail).toContain('<div class="chip" data-lane="7">')
    expect(detail).toContain('duration=-20')
    expect(detail).toContain('endDelay=NaN')
    expect(detail).toContain('[-0.5,0.6,0.4]')
  })

  it('falls back to an empty effect when the retry is refused too', () => {
    const effect = build({ opacity: [0, 1] }, { duration: 100, easing: 'bad' })

    expect(effect.keyframes).toBeNull()
    expect(effect.timing).toEqual({ duration: 100 })
  })
})
