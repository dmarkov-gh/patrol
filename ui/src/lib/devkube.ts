import type { Board } from './types'

export type DevkubeRow = NonNullable<Board['devkubes']>[number]

export type DevkubeLine = { ns: string; repo?: string; holder: string; since: number; place: number }

export const DEVKUBE_PREFIX = 'devkube-'

export const devkubeAnchor = (ns: string) => DEVKUBE_PREFIX + ns.replace(/\W+/g, '-')

// How a task stands in the held devkubes: holding one (place 0) or waiting in a queue (place 1 is next).
export function devkubeLines(rows: DevkubeRow[] | undefined, key: string): DevkubeLine[] {
  return (rows ?? []).flatMap(r => {
    if (r.holder === key) return [{ ns: r.namespace, repo: r.repo, holder: r.holder, since: r.since, place: 0 }]
    const n = (r.waiting ?? []).findIndex(w => w.task === key)
    if (n < 0) return []
    const since = r.waiting?.[n]?.since ?? r.since
    return [{ ns: r.namespace, repo: r.repo, holder: r.holder, since, place: n + 1 }]
  })
}

const SUFFIX = ['th', 'st', 'nd', 'rd']

// 1 is the head of the queue, who gets the namespace next.
export function queuePlace(n: number) {
  if (n <= 1) return 'next in queue'
  const v = n % 100
  return n + (SUFFIX[(v - 20) % 10] ?? SUFFIX[v] ?? SUFFIX[0]) + ' in queue'
}
