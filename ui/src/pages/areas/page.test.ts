import { beforeAll, describe, expect, it } from 'vitest'

import { canonicalRoute, isFlush } from '../../app/app-shell'
import { KIT_ROUTE } from '../../features/page'
import { testBoard } from '../../fixtures/test-board'
import { setRegistry } from '../../lib/registry'
import { stewardRoute } from '../steward/route'
import { teamRoute } from '../team-route'
import { patrolRoute } from './route'

const route = (path: string) => patrolRoute(path.split('/'))
const to = (path: string) => canonicalRoute(path.split('/')).to
const OLD = testBoard().registry.moved

const CRITTERS = ['patrol', 'critters']
const member = (...rest: string[]) => [...CRITTERS, ...rest]
const kit = (...rest: string[]) => [...KIT_ROUTE, ...rest]

// The registry is module state: this runs before any test loads it.
describe('canonicalRoute before the registry loads', () => {
  it('keeps a deep old link where it is', () => {
    for (const old of Object.keys(OLD)) {
      expect(to(`${old}/issue/7`)).toEqual([old, 'issue', '7'])
      expect(to(`${old}/board`)).toEqual([old, 'board'])
    }
    expect(to('nope')).toEqual(['nope'])
  })
})

describe('record routes', () => {
  it('survive canonicalRoute with their table and id', () => {
    expect(to('patrol/record/event/4021')).toEqual(['patrol', 'record', 'event', '4021'])
    expect(to('patrol/feature/events/record/event/4021')).toEqual([
      'patrol',
      'feature',
      'events',
      'record',
      'event',
      '4021',
    ])
    expect(to('patrol/feature/bus/record/mr/a:b')).toEqual(['patrol', 'feature', 'bus', 'record', 'mr', 'a:b'])
  })

  it('fall back to Patrol and the feature without a table and id', () => {
    expect(route('patrol/record')).toEqual(['patrol'])
    expect(route('patrol/record/event')).toEqual(['patrol'])
    expect(route('patrol/feature/events/record/event')).toEqual(['patrol', 'feature', 'events'])
  })
})

describe('patrolRoute', () => {
  it('sends an area to the member’s page', () => {
    expect(route('patrol/area/guard')).toEqual(member('guard'))
    expect(route('patrol/area/designer/other')).toEqual(member('designer'))
  })

  it('sends the UI kit and its group to the kit’s own page', () => {
    expect(route('patrol/area/designer/kit')).toEqual(kit())
    expect(route('patrol/area/designer/kit/motion')).toEqual(kit('foundations', 'motion'))
    expect(route('patrol/area/designer/kit/pages')).toEqual(kit())
    expect(route('patrol/feature/page/ui-kit')).toEqual(kit())
    expect(route('patrol/feature/page/ui-kit/components/rows')).toEqual(kit('components', 'rows'))
  })

  it('sends an unknown kit group to the kit’s front page', () => {
    expect(route('patrol/area/designer/kit/nope')).toEqual(kit())
    expect(route('patrol/feature/page/ui-kit/components/nope')).toEqual(kit())
  })

  it('sends the security checks to the member’s security page', () => {
    expect(route('patrol/area/guard/security')).toEqual(member('guard', 'security'))
  })

  it('sends the old instructions and repos routes to their feature pages', () => {
    expect(route('patrol/instructions')).toEqual(['patrol', 'feature', 'prompts', 'instructions'])
    expect(route('patrol/repos')).toEqual(['patrol', 'feature', 'repositories', 'list'])
    expect(route('patrol/repos/group/pictures')).toEqual([
      'patrol',
      'feature',
      'repositories',
      'list',
      'group',
      'pictures',
    ])
  })

  it('keeps a feature page and, for repos, a repo path of any depth', () => {
    expect(route('patrol/feature/app/settings')).toEqual(['patrol', 'feature', 'app', 'settings'])
    expect(route('patrol/feature/prompts/instructions')).toEqual(['patrol', 'feature', 'prompts', 'instructions'])
    expect(route('patrol/feature/repositories/list')).toEqual(['patrol', 'feature', 'repositories', 'list'])
    expect(route('patrol/feature/repositories/list/a/b/c/d/e')).toEqual([
      'patrol',
      'feature',
      'repositories',
      'list',
      'a',
      'b',
      'c',
      'd',
      'e',
    ])
    expect(route('patrol/feature/app')).toEqual(['patrol', 'feature', 'app'])
  })

  it('keeps the filter segment of Calls, cutting the rest', () => {
    const calls = ['patrol', 'feature', 'events', 'calls']
    expect(patrolRoute(calls)).toEqual(calls)
    expect(patrolRoute([...calls, 'target=a%2Fb', 'x'])).toEqual([...calls, 'target=a%2Fb'])
  })

  it('keeps the team feature page, and sends its old gallery and members to Critters', () => {
    expect(route('patrol/feature/team')).toEqual(['patrol', 'feature', 'team'])
    expect(route('patrol/feature/team/gallery')).toEqual(CRITTERS)
    expect(route('patrol/feature/team/keeper')).toEqual(member('keeper'))
    expect(route('patrol/feature/team/keeper/other')).toEqual(member('keeper'))
  })

  it('sends an inline page, a page of another feature and an unknown page to the feature', () => {
    expect(route('patrol/feature/store/disk')).toEqual(['patrol', 'feature', 'store'])
    expect(route('patrol/feature/app/instructions')).toEqual(['patrol', 'feature', 'app'])
    expect(route('patrol/feature/app/nope')).toEqual(['patrol', 'feature', 'app'])
  })

  it('keeps the tab, job and run of a feature, cutting the rest', () => {
    const at = (...rest: string[]) => ['patrol', 'feature', ...rest]
    for (const name of ['store', 'team', 'claude/work'])
      for (const path of [
        ['tab', 'access'],
        ['job', 'sync'],
        ['job', 'keeper/check', '12'],
      ]) {
        expect(patrolRoute(at(name.replace('/', ':'), ...path))).toEqual(at(name, ...path))
        expect(canonicalRoute(at(name, ...path, 'x')).to).toEqual(at(name, ...path))
      }
    for (const run of ['0', 'x', '-1', '1.5']) expect(route('patrol/feature/store/job/sync/' + run)).toHaveLength(5)
    for (const part of ['tab', 'job']) expect(route('patrol/feature/team/' + part)).toEqual(at('team'))
  })

  it('reads a sub-feature’s NAME:SUB back into one segment', () => {
    expect(route('patrol/feature/claude:work')).toEqual(['patrol', 'feature', 'claude/work'])
    expect(route('patrol/feature/claude:work/record/event/1')).toEqual([
      'patrol',
      'feature',
      'claude/work',
      'record',
      'event',
      '1',
    ])
  })

  it('keeps Critters and a member inside Patrol, cutting a deeper route', () => {
    expect(route('patrol/critters')).toEqual(CRITTERS)
    expect(route('patrol/critters/designer')).toEqual(member('designer'))
  })

  it('keeps the plans, one plan by its agent and slug and a plan of a member, cutting a deeper route', () => {
    const plans = ['patrol', 'plans']
    expect(route('patrol/plans')).toEqual(plans)
    expect(route('patrol/plans/guard')).toEqual(plans)
    expect(route('patrol/plans/guard/pond/x')).toEqual([...plans, 'guard', 'pond'])
    expect(teamRoute(['critters', 'guard', 'plans', 'pond', 'x'])).toEqual(member('guard', 'plans', 'pond'))
  })

  it('keeps the settings of a feature and sends the old Settings sections and Config to them', () => {
    const settings = ['patrol', 'settings']
    for (const old of ['settings', 'config', 'settings/features', 'config/granted'])
      expect(route('patrol/' + old)).toEqual(settings)
    for (const old of ['settings/kube/x', 'config/kube', 'config/kube/x'])
      expect(route('patrol/' + old)).toEqual([...settings, 'kube'])
    expect(route('patrol/settings/text-size')).toEqual([...settings, 'page'])
    expect(route('patrol/settings/power')).toEqual([...settings, 'docker'])
    expect(route('patrol/config/profiles')).toEqual([...settings, 'claude'])
    expect(route('patrol/feature/app/config')).toEqual(['patrol', 'feature', 'app', 'settings'])
  })

  it('sends the old Features page to the expanded Engine', () => {
    expect(route('patrol/features')).toEqual(['patrol', 'engine'])
    expect(route('patrol/features/x')).toEqual(['patrol', 'engine'])
  })

  it('sends the areas list to Critters and anything else to Patrol', () => {
    expect(route('patrol/area')).toEqual(CRITTERS)
    expect(route('patrol/areas')).toEqual(CRITTERS)
    expect(route('patrol/nope')).toEqual(['patrol'])
    expect(route('patrol/feature')).toEqual(['patrol'])
  })
})

describe('teamRoute', () => {
  it('keeps a member, its panel pages and a prompt file, and cuts the rest', () => {
    expect(teamRoute(['team'])).toEqual(CRITTERS)
    expect(teamRoute(['critters'])).toEqual(CRITTERS)
    expect(teamRoute(['critters', 'steward', '1', 'x'])).toEqual(member('steward', '1'))
    expect(teamRoute(['patrol', 'critters'])).toEqual(CRITTERS)
    expect(teamRoute(['patrol', 'critters', 'steward', '1', 'x'])).toEqual(member('steward', '1'))
    expect(teamRoute(['patrol', 'critters', 'designer', 'kit'])).toEqual(kit())
    expect(teamRoute(['team', 'steward'])).toEqual(member('steward'))
    expect(teamRoute(['team', 'steward', '1'])).toEqual(member('steward', '1'))
    expect(teamRoute(['team', 'steward', 'other', 'x'])).toEqual(member('steward'))
    expect(teamRoute(['team', 'designer', 'kit'])).toEqual(kit())
    expect(teamRoute(['team', 'designer', 'kit', 'rows'])).toEqual(kit('components', 'rows'))
    expect(teamRoute(['team', 'designer', 'kit', 'heroes'])).toEqual(kit('components', 'hero-states'))
    expect(teamRoute(['team', 'designer', 'kit', 'nope'])).toEqual(kit())
    expect(teamRoute(['team', 'guard', 'security', 'x'])).toEqual(member('guard', 'security'))
  })

  it('keeps a tab and a memory file of a member', () => {
    const at = (...rest: string[]) => teamRoute(member('keeper', ...rest))
    expect(at('banter')).toEqual(member('keeper', 'banter'))
    expect(at('banter', 'x')).toEqual(member('keeper', 'banter'))
    expect(at('memory', 'notes.md')).toEqual(member('keeper', 'memory', 'notes.md'))
    expect(at('memory', 'notes.md', 'x')).toEqual(member('keeper', 'memory', 'notes.md'))
    expect(at('nope')).toEqual(member('keeper'))
  })
})

describe('stewardRoute', () => {
  it('keeps the Board and an issue route, else the overview', () => {
    expect(stewardRoute(['issues', 'board'])).toEqual(['issues', 'board'])
    expect(stewardRoute(['issues', 'issue', '7', 'view', '2'])).toEqual(['issues', 'issue', '7', 'view', '2'])
    expect(stewardRoute(['issues', 'areas'])).toEqual(['issues'])
  })

  it('redirects the old issue list to the Board', () => {
    for (const r of [['all'], ['all', 'closed'], ['all', 'working'], ['done']])
      expect(stewardRoute(['issues', ...r])).toEqual(['issues', 'board'])
  })
})

describe('canonicalRoute', () => {
  beforeAll(() => setRegistry({ ...testBoard().registry, stages: ['plan'] }))

  it('sends the old names to their pages, deep routes included', () => {
    const [steward, foreman, inspector] = ['issues', 'tasks', 'reviews'].map(
      page => Object.entries(OLD).find(([, now]) => now === page)?.[0] ?? '',
    )
    expect(to(`${steward}/issue/7`)).toEqual(['issues', 'issue', '7'])
    expect(to(`${foreman}/board`)).toEqual(['tasks', 'board'])
    expect(to(`${inspector}/4`)).toEqual(['reviews', '4'])
    expect(to(`${steward}/instructions`)).toEqual(['patrol', 'feature', 'prompts', 'instructions'])
  })

  it('sends the pages before the leaders to theirs', () => {
    expect(to('steward')).toEqual(['issues'])
    expect(to('steward/issue/7')).toEqual(['issues', 'issue', '7'])
    expect(to('steward/instructions')).toEqual(['patrol', 'feature', 'prompts', 'instructions'])
    expect(to('issues/instructions')).toEqual(['patrol', 'feature', 'prompts', 'instructions'])
    expect(to('steward/areas')).toEqual(CRITTERS)
    expect(to('steward/area/guard')).toEqual(member('guard'))
    expect(to('steward/area/designer/kit/motion')).toEqual(kit('foundations', 'motion'))
    expect(to('steward/security')).toEqual(member('guard', 'security'))
  })

  it('sends the old repos list and a repo path of up to five segments to the repositories feature', () => {
    const list = ['patrol', 'feature', 'repositories', 'list']
    expect(to('patrol/feature/repositories/repos/a/b/c/d/e')).toEqual([...list, 'a', 'b', 'c', 'd', 'e'])
    expect(to('patrol/feature/repositories/list/a/b/c/d/e')).toEqual([...list, 'a', 'b', 'c', 'd', 'e'])
  })

  it('sends an old member route to Critters, cutting a deeper one', () => {
    expect(to('team')).toEqual(CRITTERS)
    expect(to('team/keeper')).toEqual(member('keeper'))
    expect(to('team/designer/kit/motion')).toEqual(kit('foundations', 'motion'))
    expect(to('gallery')).toEqual(CRITTERS)
  })

  it('keeps a task, a leader board and a review', () => {
    expect(to('task/K-1')).toEqual(['task', 'K-1'])
    expect(to('tasks')).toEqual(['tasks'])
    expect(to('tasks/board')).toEqual(['tasks', 'board'])
    expect(to('tasks/nope')).toEqual(['tasks'])
    expect(to('reviews/board')).toEqual(['reviews', 'board'])
    expect(to('reviews/12')).toEqual(['reviews', '12'])
    expect(to('reviews/auto')).toEqual(['reviews', 'auto'])
  })

  it('sends an unknown section home once the registry has loaded', () => {
    expect(to('nope')).toEqual([])
    expect(to('workspaces/W')).toEqual([])
  })

  it('keeps the anchor of a moved page', () => {
    expect(canonicalRoute(['chats'])).toEqual({ to: ['tasks'], anchor: 'tasks-chats' })
  })
})

describe('isFlush', () => {
  it('insets the three leader boards in a panel', () => {
    for (const leader of ['issues', 'tasks', 'reviews']) expect(isFlush(true, [leader, 'board'])).toBe(false)
  })

  it('keeps the list pages, the reviews a rule settled and a review flush in a panel', () => {
    for (const route of [['tasks'], ['reviews'], ['reviews', 'auto'], ['reviews', '12'], ['issues']]) {
      expect(isFlush(true, route)).toBe(true)
    }
  })

  it('keeps a margin on a member’s security page, and the member page flush', () => {
    expect(isFlush(true, member('guard', 'security'))).toBe(false)
    expect(isFlush(true, member('keeper'))).toBe(true)
    expect(isFlush(true, member('keeper', '1'))).toBe(true)
  })

  it('keeps the repos list and card and the settings flush in a panel, the instructions not', () => {
    expect(isFlush(true, ['patrol', 'feature', 'repositories', 'list'])).toBe(true)
    expect(isFlush(true, ['patrol', 'feature', 'repositories', 'list', 'group', 'pictures'])).toBe(true)
    expect(isFlush(true, ['patrol', 'feature', 'app', 'settings'])).toBe(true)
    expect(isFlush(true, ['patrol', 'feature', 'prompts', 'instructions'])).toBe(false)
  })

  it('keeps a margin on a record in a panel', () => {
    expect(isFlush(true, ['patrol', 'record', 'delivery', '12'])).toBe(false)
    expect(isFlush(true, ['patrol', 'feature', 'bus', 'record', 'delivery', '12'])).toBe(false)
  })

  it('is never flush outside a panel', () => {
    for (const route of [['tasks', 'board'], ['tasks'], ['reviews', '12'], ['issues']]) {
      expect(isFlush(false, route)).toBe(false)
    }
  })
})
