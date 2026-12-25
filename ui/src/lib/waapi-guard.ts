import { reportOnce } from './page-errors'

type Keyframes = Keyframe[] | PropertyIndexedKeyframes | null
type Args = [Element | null, Keyframes, (number | KeyframeEffectOptions)?]

const REFUSED = 'KeyframeEffect refused the animation parameters'
const TIMING = ['duration', 'delay', 'endDelay', 'iterations', 'easing'] as const

// String, unlike JSON.stringify, keeps NaN and Infinity visible.
const show = (value: unknown): string => (Array.isArray(value) ? `[${value.map(show).join(',')}]` : String(value))

const showAll = (values: object): string =>
  Object.entries(values)
    .map(([key, value]) => `${key}=${show(value)}`)
    .join(' ')

function showElement(element: Element | null): string {
  if (!element) return 'null'
  const attributes = [...element.attributes]
    .filter(a => a.name === 'class' || a.name.startsWith('data-'))
    .map(a => ` ${a.name}="${a.value}"`)
  return `<${element.localName}${attributes.join('')}>`
}

function frameAt(keyframes: Keyframes, index: 0 | -1): string {
  if (!keyframes) return 'null'
  if (Array.isArray(keyframes)) return showAll(keyframes.at(index) ?? {})
  return Object.entries(keyframes)
    .map(([key, v]) => `${key}=${show(Array.isArray(v) ? v.at(index) : v)}`)
    .join(' ')
}

const timingOf = (options: Args[2]): KeyframeEffectOptions =>
  typeof options === 'object' ? { ...options } : { duration: options }

function describeRefusal([element, keyframes, options]: Args, error: unknown): string {
  const timing = timingOf(options)
  const offsets = Array.isArray(keyframes) ? keyframes.map(k => k.offset) : keyframes?.offset
  return [
    `element: ${showElement(element)}`,
    `timing: ${TIMING.map(key => `${key}=${show(timing[key])}`).join(' ')}`,
    `offsets: ${show(offsets)}`,
    `first: ${frameAt(keyframes, 0)}`,
    `last: ${frameAt(keyframes, -1)}`,
    String(error),
  ].join('\n')
}

function sanitizeTiming(options: Args[2]): KeyframeEffectOptions {
  const timing = timingOf(options)
  const { duration, iterations, endDelay } = timing
  if (duration !== undefined && !(typeof duration === 'number' && duration >= 0 && duration < Infinity))
    timing.duration = 0
  // Infinite iterations are valid.
  if (iterations !== undefined && !(iterations >= 0)) timing.iterations = 1
  if (endDelay !== undefined && !Number.isFinite(endDelay)) timing.endDelay = 0
  return timing
}

function sanitizeKeyframes(keyframes: Keyframes): Keyframes {
  let last = 0
  const clamp = (offset: number | null) => {
    if (offset === null) return offset
    last = Math.max(last, Math.min(1, Number.isNaN(offset) ? last : offset))
    return last
  }
  if (Array.isArray(keyframes))
    return keyframes.map(k => (k.offset === undefined ? k : { ...k, offset: clamp(k.offset) }))
  if (!keyframes || !Array.isArray(keyframes.offset)) return keyframes
  return { ...keyframes, offset: keyframes.offset.map(clamp) }
}

// installWaapiGuard keeps a refused KeyframeEffect from throwing into motion's build pass, and reports what it refused.
export function installWaapiGuard(): void {
  if (!globalThis.KeyframeEffect) return
  const Native = globalThis.KeyframeEffect
  function Guarded(...args: Args): KeyframeEffect {
    try {
      return new Native(...args)
    } catch (error) {
      reportOnce(REFUSED, describeRefusal(args, error))
      const [element, keyframes, options] = args
      const timing = sanitizeTiming(options)
      try {
        return new Native(element, sanitizeKeyframes(keyframes), timing)
      } catch {
        // An empty effect still finishes on time, so motion's onfinish does not spin.
        delete timing.easing
        return new Native(element, null, timing)
      }
    }
  }
  Guarded.prototype = Native.prototype
  Reflect.set(globalThis, 'KeyframeEffect', Guarded)
}
