const INDEX = 'history-entries'
const MAX = 50
// The keys kept per history entry, which is their second `:` part.
const KEPT = /^(columns|scroll|pin):/

function written(): string[] {
  const raw: unknown = JSON.parse(sessionStorage.getItem(INDEX) ?? '[]')
  return Array.isArray(raw) ? raw.filter((x): x is string => typeof x === 'string') : []
}

// Writes a key of a history entry; the keys of all but the last MAX entries written go.
export function keepForEntry(entry: string, key: string, value: string) {
  try {
    const index = written()
    if (index.at(-1) !== entry) {
      const next = [...index.filter(x => x !== entry), entry].slice(-MAX)
      for (const k of Object.keys(sessionStorage))
        if (KEPT.test(k) && !next.includes(k.split(':')[1] ?? '')) sessionStorage.removeItem(k)
      sessionStorage.setItem(INDEX, JSON.stringify(next))
    }
    sessionStorage.setItem(key, value)
  } catch {
    // At the quota the place is not kept.
  }
}
