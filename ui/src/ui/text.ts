export const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

/** A run time in ms: `42ms`, `1.4s`, `1m 12s`, `2h 5m`. */
export function runTime(ms: number): string {
  if (ms < 1000) return `${ms}ms`
  const s = Math.floor(ms / 1000)
  if (s < 60) return `${Math.floor(ms / 100) / 10}s`
  if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`
}
