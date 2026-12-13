import type { ReactNode } from 'react'

const MAX_COMMITS = 60
const MAX_NAMES = 6
// The fiber tags of function, class, forwardRef and simple memo components.
const COMPONENT_TAGS = new Set([0, 1, 11, 15])
const PERFORMED_WORK = 1

type Named = { displayName?: string; name?: string }

type Fiber = {
  tag: number
  flags: number
  type: (Named & { render?: Named }) | null
  memoizedProps: unknown
  alternate: Fiber | null
  child: Fiber | null
  sibling: Fiber | null
}

type FiberRoot = { current: Fiber }

type Hook = {
  supportsFiber?: boolean
  inject?: (internals: unknown) => number
  onCommitFiberRoot?: (renderer: number, root: FiberRoot, ...rest: unknown[]) => void
}

declare global {
  var __REACT_DEVTOOLS_GLOBAL_HOOK__: Hook | undefined
}

// `own` rendered with unchanged props: its state, a store or a context moved.
type Commit = { own: string[]; other: string[] }

const commits: Commit[] = []
let installed = false

const MINUTES = 60
const MINUTE_MS = 60_000
// A commit count per minute, `slotMinute` naming the minute each slot holds.
const perSlot = new Array<number>(MINUTES).fill(0)
const slotMinute = new Array<number>(MINUTES).fill(-1)
let since = 0

const SECTIONS = ['issues', 'tasks', 'reviews', 'patrol', 'shell'] as const
type SectionId = (typeof SECTIONS)[number]
const SHELL = SECTIONS.indexOf('shell')
// Per section and minute slot: commits that rendered in it, and the components they rendered.
const sectionSlots = SECTIONS.map(() => ({
  commits: new Array<number>(MINUTES).fill(0),
  components: new Array<number>(MINUTES).fill(0),
}))

// Marks the page's subtree: the trail counts the components under it to `section`.
export function PageSection({ children }: { section: string; children: ReactNode }): ReactNode {
  return children
}

function sectionOf(marker: Fiber): number {
  const props = marker.memoizedProps
  const section = typeof props === 'object' && props && 'section' in props ? props.section : ''
  const i = SECTIONS.findIndex(id => id === section)
  return i < 0 ? SHELL : i
}

function tick(): number {
  const minute = Math.floor(Date.now() / MINUTE_MS)
  const i = minute % MINUTES
  if (slotMinute[i] !== minute) {
    slotMinute[i] = minute
    perSlot[i] = 0
    for (const s of sectionSlots) s.commits[i] = s.components[i] = 0
  }
  perSlot[i]++
  return i
}

const nameOf = ({ type }: Fiber) =>
  type?.displayName || type?.name || type?.render?.displayName || type?.render?.name || 'Anonymous'

function rendered(top: Fiber): { commit: Commit; counts: number[] } {
  const commit: Commit = { own: [], other: [] }
  const counts = SECTIONS.map(() => 0)
  const stack: [Fiber, section: number][] = [[top, SHELL]]
  for (let next = stack.pop(); next; next = stack.pop()) {
    const [f, section] = next
    if (f.sibling) stack.push([f.sibling, section])
    const was = f.alternate
    const marker = Object.is(f.type, PageSection)
    if (!marker && COMPONENT_TAGS.has(f.tag) && (!was || f.flags & PERFORMED_WORK)) {
      const list = was && was.memoizedProps === f.memoizedProps ? commit.own : commit.other
      list.push(nameOf(f))
      counts[section]++
    }
    // A bailed-out subtree keeps its children, whose flags are from an earlier commit.
    if (f.child && !(was && was.child === f.child)) stack.push([f.child, marker ? sectionOf(f) : section])
  }
  return { commit, counts }
}

function record(root: FiberRoot): void {
  const slot = tick()
  try {
    const { commit, counts } = rendered(root.current)
    counts.forEach((n, s) => {
      if (!n) return
      sectionSlots[s].commits[slot]++
      sectionSlots[s].components[slot] += n
    })
    commits.push(commit)
    if (commits.length > MAX_COMMITS) commits.shift()
  } catch {
    // The trail never throws into React.
  }
}

// Must run before react-dom is evaluated: it reads the global hook only then.
export function installCommitTrail(): void {
  if (installed) return
  installed = true
  since = Date.now()
  const hook = globalThis.__REACT_DEVTOOLS_GLOBAL_HOOK__
  if (!hook) {
    globalThis.__REACT_DEVTOOLS_GLOBAL_HOOK__ = {
      supportsFiber: true,
      inject: () => 1,
      onCommitFiberRoot: (_renderer, root) => record(root),
    }
    return
  }
  const original = hook.onCommitFiberRoot
  hook.onCommitFiberRoot = (renderer, root, ...rest) => {
    record(root)
    original?.call(hook, renderer, root, ...rest)
  }
}

function tally(names: string[]): [name: string, count: number][] {
  const counts = new Map<string, number>()
  for (const name of names) counts.set(name, (counts.get(name) ?? 0) + 1)
  return [...counts].sort((a, b) => b[1] - a[1]).slice(0, MAX_NAMES)
}

const summary = (names: string[]) =>
  tally(names)
    .map(([name, n]) => `${name}×${n}`)
    .join(', ')

// Commits a minute over the last hour, or since install if shorter, the top components of the last `commits`, and each section's last hour.
export function commitStats(now = Date.now()): {
  perMin: number
  commits: number
  top: [name: string, count: number][]
  sections: { id: SectionId; commits: number; perCommit: number }[]
} {
  const minute = Math.floor(now / MINUTE_MS)
  const lastHour = (slots: number[]) =>
    slots.reduce((sum, n, i) => (slotMinute[i] > minute - MINUTES ? sum + n : sum), 0)
  const minutes = Math.min(MINUTES, Math.max(1, (now - since) / MINUTE_MS))
  return {
    perMin: Math.round((lastHour(perSlot) / minutes) * 10) / 10,
    commits: commits.length,
    top: tally(commits.flatMap(c => [...c.own, ...c.other])),
    sections: SECTIONS.map((id, s) => {
      const n = lastHour(sectionSlots[s].commits)
      const perCommit = n ? Math.round((lastHour(sectionSlots[s].components) / n) * 10) / 10 : 0
      return { id, commits: n, perCommit }
    }),
  }
}

// The components of the last commits as 'last 60; own update: Name×N, …; other renders: …', '' before a commit.
export function commitTrail(): string {
  if (!commits.length) return ''
  const own = summary(commits.flatMap(c => c.own))
  const other = summary(commits.flatMap(c => c.other))
  return [`last ${commits.length}`, own && `own update: ${own}`, other && `other renders: ${other}`]
    .filter(Boolean)
    .join('; ')
}
