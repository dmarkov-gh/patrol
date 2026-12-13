import { lazy } from 'react'

import { onTailnet, pageRoute } from '../../sdk'

import type { Board } from '../../sdk'
import type { PocketAct } from './act'

export type { PocketAct }

export const POCKET_PAGE = 'pocket'

export const isPocket = (route: string[]) => pageRoute(POCKET_PAGE).every((part, i) => route[i] === part)

export const issueRoute = (id: number) => [...pageRoute(POCKET_PAGE), 'issue', String(id)]

const idOf = ([kind, id = '']: string[]) => (kind === 'issue' && /^[1-9]\d*$/.test(id) ? Number(id) : undefined)

// The id in the desktop's issue route.
export const deskIssueOf = (route: string[]) => (route[0] === 'issues' ? idOf(route.slice(1)) : undefined)

// The issue a route opens on the pocket page; on the tailnet entry the desktop's issue route opens it too.
export function issueOf(route: string[]): number | undefined {
  if (isPocket(route)) return idOf(route.slice(pageRoute(POCKET_PAGE).length))
  return onTailnet() ? deskIssueOf(route) : undefined
}

// Approving a task's waiting design; none without its split and hash, which only the pocket board carries.
export function designAct(b: Board, task: string, locked?: string): PocketAct | undefined {
  const design = b.designs?.[task]
  return design?.hash ? { kind: 'design', task, hash: design.hash, design, locked } : undefined
}

// The screen loads only where it shows, so the desktop bundle does not carry it.
export const LazyPocket = /* @__PURE__ */ lazy(() => import('./pocket').then(m => ({ default: m.Pocket })))
