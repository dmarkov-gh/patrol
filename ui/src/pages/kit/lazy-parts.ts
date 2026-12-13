import { use, type ReactNode } from 'react'

import type { Fixture } from '../../features/page'

export type KitPart<M> = { load: () => Promise<M>; loaded?: M }

export type KitDemo = (name: string, fixture: Fixture) => ReactNode

export function kitPart<M>(load: () => Promise<M>): KitPart<M> {
  let pending: Promise<M> | undefined
  const part: KitPart<M> = {
    load: () =>
      (pending ??= load().then(m => {
        part.loaded = m
        return m
      })),
  }
  return part
}

// A loaded part renders at once; else the caller suspends until it loads.
export function useKitPart<M>(part: KitPart<M>): M {
  return part.loaded ?? use(part.load())
}

export const KIT_PARTS = {
  controls: kitPart(() => import('./controls')),
  rows: kitPart(() => import('./rows')),
  leaders: kitPart<KitDemo[]>(() =>
    Promise.all([import('./leaders'), import('./leader-issues'), import('./leader-reviews')]).then(([l, i, r]) => [
      l.leaderDemo,
      i.issuesDemo,
      r.reviewsDemo,
    ]),
  ),
  task: kitPart<KitDemo[]>(() =>
    Promise.all([import('./task-blocks'), import('./task-lists')]).then(([t, l]) => [t.taskDemo, l.listsDemo]),
  ),
  patrol: kitPart<KitDemo[]>(() => import('./patrol-blocks').then(m => [m.patrolDemo])),
  team: kitPart<KitDemo[]>(() => import('./team-blocks').then(m => [m.teamDemo])),
}

export async function preloadKitParts(): Promise<void> {
  await Promise.all(Object.values(KIT_PARTS).map(p => p.load()))
}
