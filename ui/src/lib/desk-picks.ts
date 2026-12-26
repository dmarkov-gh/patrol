export type DeskPick = { key: string; at: number }

// Each desk's picked rows by mode, under the desk's prefix, until the page reloads.
const kept = new Map<string, Record<string, DeskPick>>()

export const picksOf = (prefix: string): Record<string, DeskPick> | undefined => kept.get(prefix)

export function keepPicks(prefix: string, picks: Record<string, DeskPick>) {
  kept.set(prefix, picks)
}

const PATH_ROW = 'path-row:'

// The prefix of Patrol's desk.
export const PATROL_DESK = 'desk:patrol:'

// The row of a desk that leads into a path of columns, which the desk opens on until another one is picked.
export const pathRow = (prefix: string): string | undefined => sessionStorage.getItem(PATH_ROW + prefix) ?? undefined

export function keepPathRow(prefix: string, key?: string) {
  try {
    if (key === undefined) sessionStorage.removeItem(PATH_ROW + prefix)
    else sessionStorage.setItem(PATH_ROW + prefix, key)
  } catch {
    // At the quota the desk opens on its own pick.
  }
}

// Tests only.
export function forgetPicks() {
  kept.clear()
  for (const key of Object.keys(sessionStorage)) if (key.startsWith(PATH_ROW)) sessionStorage.removeItem(key)
}
