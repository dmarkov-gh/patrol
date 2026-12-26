import type { AwakeHolder } from '../api/web'

type Named = Pick<AwakeHolder, 'process' | 'name' | 'cause' | 'for'>

// The Mac block of the os page.
export const MAC_ANCHOR = 'os-mac'

const CAUSE_WORDS: Record<string, string> = {
  cmux: 'cmux Keep Mac Awake button',
  patrol: "patrol's work",
  mode: 'Your Awake mode',
}

const SHORT_WORDS: Record<string, string> = { cmux: 'cmux button', mode: 'Awake mode' }

export function causeOf(h: Named): string {
  if (h.cause) return CAUSE_WORDS[h.cause] ?? h.cause
  if (h.process === 'caffeinate') return h.for ? `caffeinate for ${h.for}` : 'caffeinate, unrecognised'
  return h.name ? `${h.process} · ${h.name}` : h.process
}

// `causeOf` for a narrow line.
export const shortCause = (h: Named): string => SHORT_WORDS[h.cause ?? ''] ?? causeOf(h)
