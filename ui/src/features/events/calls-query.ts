import { pageRoute } from '../../sdk'

// What the Calls page is narrowed to; `from` and `to` are epoch seconds, `to` exclusive.
export type CallsFilter = {
  session?: string
  agent?: string
  task?: string
  item?: number
  kind?: string
  target?: string
  status?: string
  from?: number
  to?: number
}

const TEXT = {
  session: /^\P{Cc}{1,512}$/u,
  agent: /^[A-Za-z0-9][A-Za-z0-9-]*$/,
  task: /^([A-Z][A-Z0-9]*-\d+|NOTASK-[a-z0-9-]+)$/,
  kind: /^[a-z]+$/,
  target: /^\P{Cc}{1,512}$/u,
  status: /^[a-z]+$/,
}
const TEXTS = ['session', 'agent', 'task', 'kind', 'target', 'status'] as const
const NUMBERS = ['item', 'from', 'to'] as const
const ORDER = ['session', 'agent', 'task', 'item', 'kind', 'target', 'status', 'from', 'to'] as const

/** The filter of the page's address segment; an unknown key and a malformed value are left out. */
export function parseCalls(segment = ''): CallsFilter {
  const q = new URLSearchParams(segment)
  const f: CallsFilter = {}
  for (const key of TEXTS) {
    const v = q.get(key)
    if (v && TEXT[key].test(v)) f[key] = v
  }
  for (const key of NUMBERS) {
    const v = q.get(key) ?? ''
    if (/^[1-9]\d*$/.test(v) && Number.isSafeInteger(+v)) f[key] = +v
  }
  return f
}

/** The filter as a query string, its keys in one order; empty for none. */
export function printCalls(f: CallsFilter): string {
  const q = new URLSearchParams()
  for (const key of ORDER) if (f[key]) q.set(key, String(f[key]))
  return q.toString()
}

export function callsRoute(f: CallsFilter): string[] {
  const segment = printCalls(f)
  return segment ? pageRoute('calls', segment) : pageRoute('calls')
}
