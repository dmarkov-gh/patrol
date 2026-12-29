import { Blocks, Bot, Cat, FolderGit2, PawPrint, Rocket, Ship, Ticket } from 'lucide-react'
import { beforeAll, describe, expect, it } from 'vitest'

import { setTeam } from '../lib/roster'
import { testBoard } from '../fixtures/test-board'
import { ENGINE_ID } from '../pages/patrol/feature-pages'
import { crumbs, pageFeature } from './crumbs'
import { NAV, navIcon } from './nav'

import type { Board } from '../lib/types'

const BOARD = testBoard({
  features: [
    { name: 'app', route: 'patrol', icon: 'Rocket', live: true, ready: true },
    { name: 'tasks', route: 'tasks', icon: 'Ship', live: true, ready: true },
  ],
})

const at = (path: string, board: Board | null = BOARD) => crumbs(path.split('/').filter(Boolean), board)
const labels = (path: string) => at(path).map(c => c.label)

beforeAll(() =>
  setTeam([
    {
      id: 'ops',
      title: 'Ops',
      what: '',
      members: [{ role: 'keeper', kind: 'squirrel', nick: 'Keepnick', title: 'Keeper', what: '' }],
    },
  ]),
)

describe('crumbs chains per route', () => {
  it('puts a feature page under Patrol and its feature', () => {
    expect(labels('patrol/feature/app/settings')).toEqual(['Patrol', 'App'])
    expect(at('patrol/feature/app/settings')[1].to).toEqual(['patrol', 'feature', 'app'])
    expect(labels('patrol/feature/prompts/instructions')).toEqual(['Patrol', 'Prompts'])
  })

  it('puts a record under its owner feature, a short record route under Patrol', () => {
    expect(labels('patrol/feature/app/record/delivery/12')).toEqual(['Patrol', 'App'])
    expect(at('patrol/feature/app/record/delivery/12')[1].to).toEqual(['patrol', 'feature', 'app'])
    expect(labels('patrol/record/delivery/12')).toEqual(['Patrol'])
  })

  it('puts a repo card under List', () => {
    expect(labels('patrol/feature/repositories/list')).toEqual(['Patrol', 'Repositories'])
    expect(labels('patrol/feature/repositories/list/billing')).toEqual(['Patrol', 'Repositories', 'List'])
    expect(at('patrol/feature/repositories/list/billing')[2].to).toEqual(['patrol', 'feature', 'repositories', 'list'])
  })

  it('anchors the Patrol crumb of a feature page on the Engine', () => {
    expect(at('patrol/feature/store')).toEqual([{ label: 'Patrol', to: ['patrol'], anchor: ENGINE_ID, icon: Bot }])
  })

  it('puts Critters, a member and its security page under Patrol', () => {
    expect(labels('patrol/critters')).toEqual(['Patrol'])
    expect(labels('patrol/critters/keeper')).toEqual(['Patrol', 'Critters'])
    expect(labels('patrol/critters/keeper/security')).toEqual(['Patrol', 'Critters', 'Keepnick'])
    expect(at('patrol/critters/keeper/security')[2].to).toEqual(['patrol', 'critters', 'keeper'])
    expect(labels('patrol/critters/ghost/security')).toEqual(['Patrol', 'Critters', 'ghost'])
  })

  it('puts a task, a part, an issue and a review under their section', () => {
    expect(labels('task/DEMO-1/overview')).toEqual(['Tasks'])
    expect(labels('task/DEMO-1/part/7')).toEqual(['Tasks', 'DEMO-1'])
    expect(at('task/DEMO-1/part/7')[1].to).toEqual(['task', 'DEMO-1'])
    expect(labels('issues/issue/12')).toEqual(['Issues'])
    expect(labels('issues/board')).toEqual(['Issues'])
    expect(labels('reviews/77')).toEqual(['Reviews'])
  })
})

describe('crumb icons', () => {
  const icons = (path: string, board: Board | null = BOARD) => at(path, board).map(c => c.icon)
  const nav = (id: string) => {
    const item = NAV.find(n => n.id === id)
    if (!item) throw new Error(id)
    return navIcon(item, BOARD)
  }

  it('gives a section crumb the icon of its header entry', () => {
    expect(icons('task/DEMO-1/part/7')).toEqual([Ship, Ticket])
    expect(icons('issues/issue/12')).toEqual([nav('issues')])
    expect(icons('reviews/77')).toEqual([nav('reviews')])
    expect(icons('patrol/engine')).toEqual([Bot])
    expect(icons('task/DEMO-1/part/7', null)).toEqual([Blocks, Ticket])
  })

  it('gives Critters the paw and a feature crumb its feature icon', () => {
    expect(icons('patrol/critters/keeper')).toEqual([Bot, PawPrint])
    expect(icons('patrol/feature/app/settings')).toEqual([Bot, Rocket])
    expect(icons('patrol/feature/prompts/instructions')).toEqual([Bot, Blocks])
  })

  it('gives member and List crumbs their icons', () => {
    expect(icons('patrol/critters/keeper/security')[2]).toBe(Cat)
    expect(icons('patrol/feature/repositories/list/billing')[2]).toBe(FolderGit2)
  })
})

describe('crumbs of the card pages', () => {
  it('puts each card page of the wide Tasks page under Tasks', () => {
    for (const p of ['chats', 'progress', 'research', 'loose', 'group/Backlog']) {
      expect(labels('tasks/' + p)).toEqual(['Tasks'])
      expect(at('tasks/' + p)[0].to).toEqual(['tasks'])
    }
  })

  it('puts each Patrol block page under Patrol', () => {
    for (const p of ['garage', 'engine', 'runtime'])
      expect(at('patrol/' + p)).toEqual([{ label: 'Patrol', to: ['patrol'], icon: Bot }])
  })
})

describe('pageFeature', () => {
  const to = (path: string) => pageFeature(path.split('/').filter(Boolean), BOARD)?.to.join('/')

  it('gives section, item and Board pages their feature', () => {
    for (const p of ['', 'tasks', 'tasks/board', 'task/DEMO-1/overview', 'task/DEMO-1/part/7'])
      expect(to(p)).toBe('patrol/feature/tasks')
    expect(to('patrol')).toBe('patrol/feature/app')
  })

  it('gives none where a crumb leads to the feature, on a feature page or elsewhere under Patrol', () => {
    for (const p of ['patrol/feature/app', 'patrol/feature/app/settings', 'patrol/critters', 'patrol/engine', 'ui-kit'])
      expect(to(p)).toBeUndefined()
  })
})

describe('crumbs with no ancestors', () => {
  it('gives none for the main sections and the kit', () => {
    for (const p of ['', 'tasks', 'issues', 'reviews', 'patrol', 'task', 'ui-kit']) expect(at(p)).toEqual([])
  })

  it('gives the section for a leader board and the old settled link', () => {
    expect(labels('tasks/board')).toEqual(['Tasks'])
    expect(labels('issues/board')).toEqual(['Issues'])
    expect(labels('reviews/board')).toEqual(['Reviews'])
    expect(labels('reviews/auto')).toEqual(['Reviews'])
  })
})
