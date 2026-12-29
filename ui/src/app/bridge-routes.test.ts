import { describe, expect, it } from 'vitest'

import { FEATURE_ROUTES } from '../api/manifest'
import { KIT_ROUTE } from '../features/page'
import { TASK_VIEWS } from '../features/tasks'
import { INSPECTOR_VIEWS } from '../lib/hash'
import * as featurePages from '../pages/patrol/feature-pages'
import { DIFF_LEVEL, TASK_TAB_IDS } from '../pages/task/tabs'
import { MEMBER_TABS } from '../pages/team-route'
import { canonicalRoute, deskAt, PAGE_SECTIONS, pathOf } from './app-shell'
import { NAV } from './nav'

const { FEATURE_PAGES, memberRoute, pageRoute } = featurePages

// The addresses Bridge still draws as separate pages. The list only shrinks.
const SEPARATE: string[] = []

const PERMANENT = [KIT_ROUTE.join('/')]

// The record and item addresses of each section, with their deeper levels.
const SAMPLES: Record<string, string[]> = {
  task: [
    'task',
    'task/KEY-1',
    ...TASK_TAB_IDS.map(tab => `task/KEY-1/${tab}`),
    'task/KEY-1/part/api',
    `task/KEY-1/part/api/${DIFF_LEVEL}`,
  ],
  tasks: ['tasks', ...TASK_VIEWS.map(v => `tasks/${v}`), 'tasks/group/NAME', 'tasks/KEY-1'],
  reviews: [
    'reviews',
    ...INSPECTOR_VIEWS.map(v => `reviews/${v}`),
    'reviews/7',
    'reviews/7/findings',
    `reviews/7/${DIFF_LEVEL}`,
    'reviews/7/text/plan',
  ],
  issues: [
    'issues',
    'issues/board',
    'issues/banter',
    'issues/issue/7',
    `issues/issue/7/${DIFF_LEVEL}`,
    'issues/issue/7/activity/view/1',
    'issues/issue/7/view/1',
    'issues/issue/7/step/1/2',
  ],
  patrol: [
    'patrol',
    'patrol/record/event/1',
    'patrol/record/delivery/1',
    'patrol/record/mr/a',
    'patrol/feature/bus/record/mr/a',
    'patrol/feature/bus/tab/about',
    'patrol/feature/bus/job/deliver/1',
    memberRoute('guard').join('/'),
    ...MEMBER_TABS.map(tab => memberRoute('guard', tab).join('/')),
    memberRoute('guard', 'memory', 'notes.md').join('/'),
    'patrol/plans/renovator/slug',
    'patrol/settings/app',
    'patrol/settings/theme',
    'patrol/settings/features',
    'patrol/config/app',
    'patrol/config/granted',
    'patrol/feature/app/config',
    pageRoute('list', 'group', 'repo').join('/'),
    pageRoute('deliveries', 'coder').join('/'),
    pageRoute('calls', 'kind=database').join('/'),
  ],
}

function addresses(): string[][] {
  const constants = Object.entries(featurePages).flatMap(([name, v]) =>
    name.endsWith('_ROUTE') && Array.isArray(v) ? [v.map(String)] : [],
  )
  const features = Object.entries(FEATURE_ROUTES).flatMap(([name, f]) => [
    ['patrol', 'feature', name],
    ...f.pages.map(page => ['patrol', 'feature', name, page]),
  ])
  return [
    [],
    ...PAGE_SECTIONS.flatMap(s => (SAMPLES[s] ?? []).map(a => a.split('/'))),
    ...NAV.map(n => [n.id]),
    ...features,
    ...Object.keys(FEATURE_PAGES).map(page => pageRoute(page)),
    ...constants,
  ]
}

function separate(): string[] {
  const shown = addresses().map(a => canonicalRoute(a, true).to)
  return [...new Set(shown.filter(to => !deskAt(to) && !pathOf(to)).map(to => to.join('/')))].sort()
}

describe('Bridge routes', () => {
  it('have samples for every section', () => {
    expect(
      PAGE_SECTIONS.filter(s => !SAMPLES[s]),
      'add the section’s addresses to SAMPLES',
    ).toEqual([])
  })

  it('open a desk or columns unless listed', () => {
    const listed = new Set([...SEPARATE, ...PERMANENT])
    expect(
      separate().filter(a => !listed.has(a)),
      'these addresses are separate pages in Bridge: draw each as a desk or columns ' +
        '(`nested-columns`, `no-separate-page` in docs/ui/design.md)',
    ).toEqual([])
  })

  it('list no address that is gone or drawn', () => {
    const found = new Set(separate())
    expect(
      [...SEPARATE, ...PERMANENT].filter(a => !found.has(a)),
      'these addresses are no longer separate pages: delete them from the list',
    ).toEqual([])
  })
})
