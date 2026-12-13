const MAX = 100
const WINDOW_MS = 5000

const trail: { name: string; at: number }[] = []

// `name` is a literal, so it survives minification.
export function noteUpdate(name: string): void {
  trail.push({ name, at: Date.now() })
  if (trail.length > MAX) trail.shift()
}

// The names noted in the last few seconds as 'Name×N, …', highest count first.
export function updateTrail(): string {
  const since = Date.now() - WINDOW_MS
  const counts = new Map<string, number>()
  for (const { name, at } of trail) {
    if (at >= since) counts.set(name, (counts.get(name) ?? 0) + 1)
  }
  return [...counts]
    .sort((a, b) => b[1] - a[1])
    .map(([name, n]) => `${name}×${n}`)
    .join(', ')
}
