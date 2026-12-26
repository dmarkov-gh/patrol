import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { WaitFeature } from '../../api/tracker'
import { testArea, testBoard } from '../../fixtures/test-board'
import { devkubeAnchor } from '../../lib/devkube'
import { routeOf } from '../../lib/hash'
import { setTeam } from '../../lib/roster'
import { clockTime } from '../../ui/marks'
import { FeaturePage } from './feature'
import { memberHref } from './feature-pages'
import { FeatureCards, featureHref, featureJobs, memberFeatures } from './feature-map'

import type { Event } from '../../api/journal'
import type { PinView } from '../../api/pins'
import type { Member } from '../../api/roster'
import type { ItemView } from '../../api/tracker'
import type { AccountUsage, CheckRow, FeatureRow, TaskCard } from '../../api/web'
import type { Board, Job } from '../../lib/types'

const hold = vi.hoisted((): { b?: Board } => ({}))

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () => hold.b
  return { ...real, useBoard: b, useLoadedBoard: b }
})

const runMock = vi.hoisted(() => vi.fn())
const getJournal = vi.hoisted(() => vi.fn())
const getFeatureSessions = vi.hoisted(() => vi.fn())
const getDeliveries = vi.hoisted(() => vi.fn(async () => []))
const getSubscriptions = vi.hoisted(() => vi.fn(async () => []))
const getTables = vi.hoisted(() => vi.fn(async () => []))
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getTables,
  run: runMock,
  getJournal,
  getFeatureSessions,
  getDeliveries,
  getSubscriptions,
}))

const NOW = 1_700_000_000
const feature = (f: Partial<FeatureRow> & { name: string }): FeatureRow => ({ live: true, ready: true, ...f })
const check = (c: Partial<CheckRow> & { name: string }): CheckRow => ({ type: 'tcp', state: 'up', ...c })
const job = (j: Partial<Job> & { name: string }): Job => ({
  label: j.name,
  owner: 'patrol',
  does: [],
  state: 'ok',
  every: '5m',
  ...j,
})

const FEATURES: FeatureRow[] = [
  feature({ name: 'net', needed_by: ['issues', 'tasks', 'docker'], since: NOW - 86400 }),
  feature({
    name: 'issues',
    needs: ['net'],
    jobs: ['items'],
    lead: 'steward',
    expert: 'steward',
    team: ['architect', 'coder'],
    since: NOW - 7200,
  }),
  feature({
    name: 'tasks',
    ready: false,
    holder: 'work-net',
    needs: ['net'],
    jobs: ['mrs', 'sessions', 'guard/scan'],
    live_checks: ['internet', 'work-net', 'ghost'],
    ready_checks: ['internet'],
    since: NOW - 300,
    lead: 'foreman',
    expert: 'foreman',
    team: ['architect', 'tester'],
  }),
  feature({ name: 'docker', needs: ['net'], needed_by: ['kind'], expert: 'keeper', team: ['tester'] }),
  feature({ name: 'kind', ready: false, holder: 'docker', needs: ['docker'], team: ['tester'] }),
  feature({ name: 'plugins', ready: false, holder: 'plugins', action: 'plugins', ready_checks: ['plugins'] }),
]
const CHECKS: CheckRow[] = [
  check({ name: 'internet', target: 'api.example:443', since: NOW - 7200 }),
  check({ name: 'work-net', target: 'git.example:443', state: 'down', since: NOW - 300 }),
  check({ name: 'plugins', type: 'job', state: 'down', output: 'rules 1.0.0 -> 1.1.0 (acme)' }),
]

const pick = (tab: string) => fireEvent.click(screen.getByRole('button', { name: tab }))
const tabNames = () => [...document.querySelectorAll('[role="tablist"] button')].map(b => b.getAttribute('aria-label'))

// Renders the page, opening `tab` when given.
const show = (name: string, over: Partial<Board> = {}, transitions?: Event[], tab?: string) => {
  hold.b = testBoard({ features: FEATURES, checks: CHECKS, ...over })
  const r = render(<FeaturePage name={name} transitions={transitions} />)
  if (tab) pick(tab)
  return r
}

const section = (title: string) => screen.getByRole('heading', { name: new RegExp('^' + title) }).parentElement

const move = (seq: number, at: number, from: string, to: string, check = ''): Event => ({
  seq,
  at,
  kind: 'feature.state',
  actor: 'patrol',
  payload: { feature: 'tasks', from, to, check },
})

// The History rows as their text, newest first.
const rowsOf = () =>
  [...(section('History')?.querySelectorAll(':scope > div.border-t') ?? [])].map(r => r.textContent ?? '')

const clock = (at: number) => clockTime(at)

beforeEach(() => {
  getJournal.mockReset()
  getJournal.mockResolvedValue([])
  getFeatureSessions.mockReset()
  getFeatureSessions.mockResolvedValue([])
  localStorage.clear()
  Reflect.set(globalThis, 'innerWidth', 1280)
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW * 1000)
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  history.replaceState(null, '', '/')
})

describe('FeaturePage', () => {
  it('shows the state with its age, the marks and why a feature is not ready', () => {
    const { container } = show('tasks')
    const text = container.textContent ?? ''
    const chips = [...container.querySelectorAll('span.bg-hover')].map(c => c.textContent)
    expect(chips).toEqual(['not ready', '5m'])
    expect(text).toContain('livenot ready')
    expect(text).toContain('work-net down')
    expect(text).toContain('takes nothing new')
  })

  it('names a provider’s role in the head and shows none for a feature without one', () => {
    const features = [feature({ name: 'jira', role: 'tracker', class: 'provider' }), feature({ name: 'os' })]
    const { container } = show('jira', { features })
    expect([...container.querySelectorAll('span.bg-hover')].map(c => c.textContent)).toContain('tracker · jira')
    cleanup()
    const plain = show('os', { features })
    expect(plain.container.textContent).not.toContain(' · os')
  })

  it('holds the Mac block of os under the id the heroes link to', () => {
    const { container } = show('os', { features: [feature({ name: 'os' })] })
    expect(container.querySelector('#os-mac h2')?.textContent).toBe('Mac')
  })

  it('says not live for a feature its check holds', () => {
    const features = [feature({ name: 'reviews', live: false, ready: false, holder: 'work-net', since: NOW - 60 })]
    const { container } = show('reviews', { features })
    expect([...container.querySelectorAll('span.bg-hover')].map(c => c.textContent)).toEqual(['not live', '1m'])
    expect(container.textContent).toContain('takes nothing new · its jobs stop')
  })

  it('shows what as the subtitle and nothing for a feature without it', () => {
    const features = [
      feature({ name: 'issues', what: 'The steward’s work' }),
      feature({ name: 'docker', expert: 'keeper' }),
    ]
    show('issues', { features })
    expect(screen.getByText('The steward’s work').tagName).toBe('P')
    cleanup()
    const { container } = show('docker', { features })
    expect(container.querySelector('p')).toBeNull()
  })

  it('sends errors to mechanic, linking its page, only for a feature without an expert', () => {
    const link = () => screen.queryByRole('link', { name: 'mechanic' })
    const { container } = show('kind')
    expect(container.textContent).toContain('Errors go to mechanic')
    expect(link()?.getAttribute('href')).toBe(memberHref('mechanic'))
    cleanup()
    const other = show('issues')
    expect(other.container.textContent).not.toContain('Errors go to')
  })

  it('shows no why box for a ready feature', () => {
    const { container } = show('issues')
    expect(container.textContent).not.toContain('takes nothing new')
  })

  it('lists the features it needs and those that need it, each linking its page', () => {
    show('net')
    const links = (title: string) => [...(section(title)?.querySelectorAll('a') ?? [])].map(a => a.getAttribute('href'))
    expect(links('Cascade')).toEqual(['#/patrol/feature/issues', '#/patrol/feature/tasks', '#/patrol/feature/docker'])
    cleanup()
    show('kind')
    expect(links('Cascade')).toEqual(['#/patrol/feature/docker'])
  })

  it('writes a need reached through a role as role (provider), a plain need by its name', () => {
    const rows = FEATURES.map(f =>
      f.name === 'kind' ? { ...f, needs: ['docker', 'net'], need_roles: { docker: 'runtime' } } : f,
    )
    show('kind', { features: rows })
    const text = section('Cascade')?.textContent ?? ''
    expect(text).toContain('runtime (docker)')
    expect(text).toContain('net')
    expect(text).not.toContain('(net)')
  })

  it('marks only a need the config added, linking its Config row', () => {
    const rows = FEATURES.map(f => (f.name === 'kind' ? { ...f, needs: ['docker', 'net'], needs_added: ['net'] } : f))
    show('kind', { features: rows })
    const links = [...(section('Cascade')?.querySelectorAll('a') ?? [])]
    const marks = links.filter(a => a.textContent === 'from config.yml')
    expect(marks).toHaveLength(1)
    expect(marks[0].getAttribute('href')).toContain('#config-kind-needs')
    expect(marks[0].previousElementSibling?.textContent).toContain('net')
    cleanup()
    show('kind')
    expect(section('Cascade')?.textContent).not.toContain('from config.yml')
  })

  it('shows the lead and the team in the Crew, each with the icons of its other features', () => {
    show('tasks')
    const crew = section('Crew')
    expect(crew?.querySelector('a[href="#/patrol/critters/foreman"]')).not.toBeNull()
    expect(crew?.querySelector('a[href="#/patrol/critters/architect"]')).not.toBeNull()
    const row = (role: string) =>
      crew?.querySelector('a[href="#/patrol/critters/' + role + '"]')?.closest('div.flex-col')
    const also = [...(row('architect')?.querySelectorAll('a[href^="#/patrol/feature/"]') ?? [])]
    expect(also.map(a => a.getAttribute('href'))).toEqual(['#/patrol/feature/issues'])
    expect(also[0].getAttribute('aria-label')).toBe('issues · team')
    const tester = [...(row('tester')?.querySelectorAll('a[href^="#/patrol/feature/"]') ?? [])]
    expect(tester.map(a => a.getAttribute('href'))).toEqual(['#/patrol/feature/docker', '#/patrol/feature/kind'])
  })

  it('shows the expert in the Crew linking its page, and the card draws its face', () => {
    show('docker')
    expect(section('Crew')?.querySelector('a[href="#/patrol/critters/keeper"]')).not.toBeNull()
    cleanup()
    show('net')
    expect(screen.queryByRole('heading', { name: /^Crew/ })).toBeNull()
    cleanup()
    hold.b = testBoard({ features: FEATURES, checks: CHECKS })
    const { container } = render(<FeatureCards b={hold.b} />)
    const card = (name: string) => container.querySelector('a[href="#/patrol/feature/' + name + '"]')
    expect(card('docker')?.querySelector('[title^="expert"]')).not.toBeNull()
    expect(card('net')?.querySelector('[title^="expert"]')).toBeNull()
  })

  it('draws one row, reading lead · expert, when the expert is the lead', () => {
    show('issues')
    expect(screen.queryByRole('heading', { name: /^Expert/ })).toBeNull()
    expect(screen.queryByRole('heading', { name: /^Lead/ })).toBeNull()
    const crew = section('Crew')
    expect(crew?.querySelectorAll('a[href="#/patrol/critters/steward"]')).toHaveLength(1)
    expect(crew?.textContent?.match(/lead · expert/g)).toHaveLength(1)
    cleanup()
    hold.b = testBoard({ features: FEATURES, checks: CHECKS })
    const { container } = render(<FeatureCards b={hold.b} />)
    const card = container.querySelector('a[href="#/patrol/feature/issues"]')
    expect(card?.querySelectorAll('[title^="lead"], [title^="expert"]')).toHaveLength(1)
    expect(card?.querySelector('[title^="lead · expert · "]')).not.toBeNull()
  })

  it('keeps a row each for a different expert and lead, the lead first', () => {
    const features = [...FEATURES, feature({ name: 'extra', lead: 'architect', expert: 'keeper' })]
    show('extra', { features })
    const hrefs = [...(section('Crew')?.querySelectorAll('a') ?? [])]
      .map(a => a.getAttribute('href') ?? '')
      .filter(h => /^#\/patrol\/critters\/\w+$/.test(h))
    expect(hrefs).toEqual(['#/patrol/critters/architect', '#/patrol/critters/keeper'])
    expect(section('Crew')?.textContent).not.toContain('lead · expert')
    cleanup()
    hold.b = testBoard({ features, checks: CHECKS })
    const { container } = render(<FeatureCards b={hold.b} />)
    const card = container.querySelector('a[href="#/patrol/feature/extra"]')
    expect(card?.querySelector('[title^="expert · "]')).not.toBeNull()
    expect(card?.querySelector('[title^="lead · "]')).not.toBeNull()
  })

  it('counts the expert as a member of the feature', () => {
    expect(memberFeatures('keeper', FEATURES).map(x => x.f.name)).toEqual(['docker'])
    expect(memberFeatures('foreman', FEATURES)).toEqual([{ f: FEATURES[2], roles: ['lead', 'expert'] }])
  })

  it('names every role of a member in a feature, in the order lead, expert, team', () => {
    const features = [
      feature({ name: 'a', lead: 'architect', expert: 'architect', team: ['architect'] }),
      feature({ name: 'b', expert: 'keeper', team: ['architect'] }),
      feature({ name: 'c', team: ['tester'] }),
    ]
    expect(memberFeatures('architect', features).map(x => [x.f.name, x.roles])).toEqual([
      ['a', ['lead', 'expert', 'team']],
      ['b', ['team']],
    ])
    expect(memberFeatures('tester', features).map(x => x.roles)).toEqual([['team']])
    show('c', { features: [...features, feature({ name: 'd', lead: 'tester', expert: 'tester' })] })
    const also = section('Crew')?.querySelector('a[href="#/patrol/feature/d"]')
    expect(also?.getAttribute('aria-label')).toBe('d · lead · expert')
    expect(also?.className).toContain('text-accent')
    expect(also?.className).not.toContain('border')
    expect(also?.querySelector('svg')?.getAttribute('class')).toContain('size-4')
  })

  it('marks the other feature a member leads', () => {
    show('issues')
    const steward = section('Crew')?.querySelector('a[href="#/patrol/critters/steward"]')?.closest('div.flex-col')
    expect(steward).not.toBeNull()
    expect(steward?.querySelector('a[href^="#/patrol/feature/"]')).toBeNull()
    cleanup()
    show('tasks', { features: [...FEATURES, feature({ name: 'extra', lead: 'architect' })] })
    expect(section('Crew')?.querySelector('a[aria-label="extra · lead"]')).not.toBeNull()
  })

  it('says each member’s duties, linking the job row and the seat row', () => {
    const features = [
      feature({
        name: 'store',
        jobs: ['store/deep'],
        expert: 'keeper',
        team: ['lead'],
        seats: [{ agent: 'lead', verbs: ['audit'] }],
        duties: [
          { agent: 'keeper', text: '1 job · deep every 7d', job: 'store/deep' },
          { agent: 'keeper', text: 'gone', job: 'store/gone' },
          { agent: 'lead', text: 'uses 1 command', seat: true },
        ],
      }),
    ]
    show('store', { features, jobs: [job({ name: 'store/deep' })] })
    const link = (name: string) => screen.queryByRole('link', { name })
    expect(link('1 job · deep every 7d')?.getAttribute('href')).toBe('#/patrol/feature/store#job-store-deep')
    expect(link('gone')).toBeNull()
    expect(section('Crew')?.textContent).toContain('gone')
    expect(section('Crew')?.textContent).not.toContain('expert')
    const seat = link('uses 1 command')?.getAttribute('href') ?? ''
    expect(seat).toBe('#/patrol/feature/store#seat-lead')
    act(() => {
      history.replaceState(null, '', seat)
      window.dispatchEvent(new HashChangeEvent('hashchange'))
    })
    expect(document.getElementById('seat-lead')?.textContent).toContain('lead')
  })

  describe('Crew', () => {
    const member = (role: string, over: Partial<Member> = {}): Member => ({
      role,
      kind: 'kitten',
      nick: role[0].toUpperCase() + role.slice(1) + 'nick',
      title: role,
      what: 'does ' + role,
      ...over,
    })
    const agentFile = (role: string) => ({ prompts: ['.claude/agents/' + role + '.md'] })
    const roster = (...members: Member[]) => setTeam([{ id: 'all', title: 'All', what: '', members }])
    const rowOf = (role: string) =>
      section('Crew')
        ?.querySelector('a[href="#/patrol/critters/' + role + '"]')
        ?.closest('div.flex-col')
    const names = (el: Element | null | undefined) =>
      [...(el?.querySelectorAll('[role="group"] a, [role="group"] button') ?? [])].map(e =>
        e.getAttribute('aria-label'),
      )

    it('lists every member once, the lead and the expert first, with the roles it holds here in words', () => {
      roster(member('foreman'), member('architect'), member('tester'))
      show('tasks')
      const hrefs = [...(section('Crew')?.querySelectorAll('a') ?? [])]
        .map(a => a.getAttribute('href') ?? '')
        .filter(h => /^#\/patrol\/critters\/\w+$/.test(h))
      expect(hrefs).toEqual(['#/patrol/critters/foreman', '#/patrol/critters/architect', '#/patrol/critters/tester'])
      expect(rowOf('foreman')?.textContent).toContain('Foremannick')
      expect(rowOf('foreman')?.textContent).toContain('lead · expert')
      expect(rowOf('architect')?.textContent).toContain('agent')
      expect(section('Crew')?.querySelector('h2')?.textContent).toBe('Crew3')
    })

    it('shows what an idle member does and, for a working one, a blue working line instead', () => {
      roster(member('steward'), member('coder'), member('architect'))
      show('issues', {
        sessions: [{ name: 'item:405:coder:1', kind: 'step', state: 'running', item: '405' }],
      })
      expect(rowOf('steward')?.textContent).toContain('does steward')
      expect(rowOf('coder')?.textContent).toContain('working · #405')
      expect(rowOf('coder')?.textContent).not.toContain('does coder')
      expect(rowOf('coder')?.querySelector('.t-work')?.textContent).toBe('working · #405')
    })

    it('draws the actions of a member that has them: Message, Deep pass, History and Chat', () => {
      roster(member('foreman', agentFile('foreman')), member('architect'), member('tester'))
      show('tasks', { areas: [testArea('foreman')] })
      expect(names(rowOf('foreman'))).toEqual(['Message', 'Deep pass', 'History', 'Chat'])
      const talk = rowOf('foreman')?.querySelector('a[aria-label="Message"]')
      expect(talk?.getAttribute('href')).toBe('#/patrol/critters/foreman#st-area-talk')
      expect(rowOf('foreman')?.querySelector('a[aria-label="History"]')?.getAttribute('href')).toBe(
        '#/patrol/critters/foreman#st-area-history',
      )
      expect(rowOf('architect')?.querySelector('[role="group"]')?.children).toHaveLength(0)
    })

    it('draws Sketch for the designer alone', () => {
      roster(member('steward', agentFile('steward')), member('designer', agentFile('designer')))
      const features = [...FEATURES, feature({ name: 'extra', lead: 'steward', team: ['designer'] })]
      show('extra', { features, areas: [testArea('steward'), testArea('designer')] })
      expect(names(rowOf('designer'))).toEqual(['Message', 'Deep pass', 'History', 'Chat', 'Sketch'])
      expect(names(rowOf('steward'))).toEqual(['Message', 'Deep pass', 'History', 'Chat'])
    })

    it('disables the deep pass while one is due or running, else sends area-deep', async () => {
      roster(member('foreman'))
      const card = (over: Parameters<typeof testArea>[1]) => show('tasks', { areas: [testArea('foreman', over)] })
      const output = { result: '', report: '' }
      const open = (kind: string) => ({ runs: [{ id: 2, area: 'foreman', kind, started: NOW, output, outcome: {} }] })
      const button = () => screen.getByRole('button', { name: 'Deep pass' })
      card({ deep_due: true })
      expect(button().getAttribute('aria-disabled')).toBe('true')
      expect(button().getAttribute('title')).toBe('deep pass queued')
      cleanup()
      card(open('deep'))
      expect(button().getAttribute('title')).toBe('deep pass running')
      cleanup()
      card(open('message'))
      expect(button().getAttribute('aria-disabled')).toBeNull()
      await act(async () => {
        fireEvent.click(button())
      })
      expect(runMock).toHaveBeenCalledWith('area-deep', { name: 'foreman' })
    })

    it('draws a member the roster lacks as its role, with no actions', () => {
      roster(member('steward'))
      show('issues')
      const row = rowOf('architect')
      expect(row?.textContent).toContain('architect')
      expect(row?.querySelector('[role="group"]')).toBeNull()
    })

    it('opens the Crew first and orders the tabs Crew, Checks, Jobs, History', () => {
      roster(member('foreman'))
      show('tasks', { jobs: [job({ name: 'mrs' })] })
      expect(tabNames()).toEqual(['Crew', 'Checks', 'Jobs', 'Pins', 'Sidebar', 'History'])
      expect(screen.getByRole('button', { name: 'Crew' }).getAttribute('aria-current')).toBe('true')
      expect(section('Crew')).not.toBeNull()
      expect(screen.queryByRole('heading', { name: /^Jobs/ })).toBeNull()
    })
  })

  it('lists the live and ready checks the registry knows, and leaves out a name it lacks', () => {
    const { container } = show('tasks', {}, undefined, 'Checks')
    expect(section('Live checks')?.textContent).toContain('api.example:443')
    expect(section('Live checks')?.textContent).toContain('git.example:443')
    expect(section('Ready checks')?.textContent).toContain('api.example:443')
    expect(container.textContent).not.toContain('ghost')
  })

  it('lists the jobs of the feature, a failing one first', () => {
    const jobs = [
      job({ name: 'mrs', label: 'Mrs', ran: NOW - 120 }),
      job({ name: 'sessions', label: 'Sessions', state: 'error', error: 'boom', ran: NOW - 3600 }),
      job({ name: 'items', label: 'Items' }),
    ]
    show('tasks', { jobs }, undefined, 'Jobs')
    const rows = section('Jobs')?.textContent ?? ''
    expect(rows.indexOf('Sessions')).toBeGreaterThan(-1)
    expect(rows.indexOf('Sessions')).toBeLessThan(rows.indexOf('Mrs'))
    expect(rows).toContain('boom')
    expect(rows).not.toContain('Items')
  })

  describe('windows', () => {
    const names = Array.from({ length: 11 }, (_, i) => 'j' + String(i).padStart(2, '0'))
    const jobs = names.map(n => job({ name: n, label: 'Job ' + n }))
    const many = { jobs, features: [feature({ name: 'many', jobs: names })] }

    afterEach(() => history.replaceState(null, '', '/'))

    it('draws ten job rows and the rest on Show more 1', () => {
      show('many', many, undefined, 'Jobs')
      const block = section('Jobs')
      expect(block?.querySelectorAll('[id^="job-"]')).toHaveLength(10)
      expect(block?.textContent).not.toContain('Job j10')
      fireEvent.click(screen.getByRole('button', { name: 'Show more 1' }))
      expect(block?.querySelectorAll('[id^="job-"]')).toHaveLength(11)
      expect(screen.queryByRole('button', { name: /^Show more/ })).toBeNull()
    })

    it('opens the window to a job row an anchor names past it', () => {
      history.replaceState(null, '', '/#/patrol/feature/many#job-j10')
      show('many', many, undefined, 'Jobs')
      expect(section('Jobs')?.querySelector('#job-j10')).not.toBeNull()
      expect(screen.queryByRole('button', { name: /^Show more/ })).toBeNull()
    })

    it('draws ten settings and the rest on Show more 1', () => {
      const settings = names.map(n => ({ key: n, value: 'v' }))
      show('many', { features: [feature({ name: 'many', settings })] }, undefined, 'Settings')
      expect(section('Settings')?.querySelectorAll('a')).toHaveLength(10)
      fireEvent.click(screen.getByRole('button', { name: 'Show more 1' }))
      expect(section('Settings')?.querySelectorAll('a')).toHaveLength(11)
    })

    it('draws ten checks and opens the window to one an anchor names', () => {
      const checks = names.map(n => check({ name: n, target: n + ':1' }))
      const features = [feature({ name: 'many', live_checks: names })]
      history.replaceState(null, '', '/#/patrol/feature/many#check-j10')
      show('many', { checks, features }, undefined, 'Checks')
      expect(section('Live checks')?.querySelector('#check-j10')).not.toBeNull()
      cleanup()
      history.replaceState(null, '', '/')
      show('many', { checks, features }, undefined, 'Checks')
      expect(section('Live checks')?.querySelector('#check-j10')).toBeNull()
      expect(screen.getByRole('button', { name: 'Show more 1' })).toBeTruthy()
    })

    it('draws ten Recent rows of the crew and the rest on Show more 1', () => {
      const ended = names.map((n, i) => ({ name: 'area:' + n, kind: 'step', at: NOW - 60 * i }))
      hold.b = testBoard({ features: [...FEATURES, feature({ name: 'many', team: ['coder'] })], checks: CHECKS })
      render(<FeaturePage name="many" transitions={[]} ended={ended} />)
      expect(section('Crew')?.textContent).not.toContain('area:j10')
      fireEvent.click(screen.getByRole('button', { name: 'Show more 1' }))
      expect(section('Crew')?.textContent).toContain('area:j10')
    })
  })

  it('gives a job of the feature refresh and Output, and an agent script from other_jobs Output alone', () => {
    const jobs = [job({ name: 'mrs', label: 'Mrs', output: 'polled 3 MRs' })]
    const other_jobs = [
      job({ name: 'guard/scan', label: 'scan', owner: 'guard', no_refresh: true, output: 'clean' }),
      job({ name: 'guard/other', label: 'other', owner: 'guard', no_refresh: true }),
    ]
    show('tasks', { jobs, other_jobs }, undefined, 'Jobs')
    const jobsBlock = section('Jobs')
    expect(jobsBlock?.textContent).toContain('Mrs')
    expect(jobsBlock?.textContent).toContain('scan')
    expect(jobsBlock?.textContent).not.toContain('other')
    expect(screen.getByLabelText('Refresh Mrs')).toBeTruthy()
    expect(screen.queryByLabelText('Refresh scan')).toBeNull()
    expect(screen.getAllByText('Output')).toHaveLength(2)
  })

  it('reads the jobs of the feature from both job lists', () => {
    const jobs = [job({ name: 'mrs' }), job({ name: 'items' })]
    const other_jobs = [job({ name: 'guard/scan' }), job({ name: 'guard/x' })]
    const b = testBoard({ features: FEATURES, jobs, other_jobs })
    expect(featureJobs(FEATURES[2], b).map(j => j.name)).toEqual(['mrs', 'guard/scan'])
    expect(featureJobs(FEATURES[0], b)).toEqual([])
    const bare = testBoard({ features: FEATURES, jobs, other_jobs: undefined })
    expect(featureJobs(FEATURES[2], bare).map(j => j.name)).toEqual(['mrs'])
  })

  it('reads the jobs and needed by from the row, not from j.feature or other rows’ needs', () => {
    const jobs = [job({ name: 'mrs', feature: 'issues' }), job({ name: 'items', feature: 'tasks' })]
    const features = [
      feature({ name: 'net', needed_by: ['tasks'] }),
      feature({ name: 'issues', needs: ['net'], jobs: ['items'] }),
      feature({ name: 'tasks', needs: ['net'] }),
    ]
    show('issues', { jobs, features }, undefined, 'Jobs')
    expect(section('Jobs')?.textContent).toContain('items')
    expect(section('Jobs')?.textContent).not.toContain('mrs')
    cleanup()
    show('net', { features })
    const needed = [...(section('Cascade')?.querySelectorAll('a') ?? [])].map(a => a.getAttribute('href'))
    expect(needed).toEqual(['#/patrol/feature/tasks'])
  })

  it('has no Jobs or Crew tab for a feature without them', () => {
    show('net')
    expect(tabNames()).toEqual(['Pins', 'Sidebar', 'History'])
  })

  it('draws a Targets tab with the feature’s own targets, each linking Instructions filtered to it', () => {
    const target = (id: string, title: string) => ({
      id,
      title,
      does: title + ' does',
      repos: 'none',
      readers: ['coder'],
      reads: [{ agent: 'coder', at: 'part code' }],
    })
    show(
      'net',
      { instruction_targets: [target('net.rule', 'Net rule'), target('other.rule', 'Other rule')] },
      undefined,
      'Targets',
    )
    expect(tabNames()).toContain('Targets')
    expect(screen.getByText('Net rule')).toBeTruthy()
    expect(screen.queryByText('Other rule')).toBeNull()
    expect(screen.getByText('reads at part code')).toBeTruthy()
    const link = screen.getByRole('link', { name: 'Instructions' })
    expect(link.getAttribute('href')).toBe('#/patrol/instructions')
    fireEvent.click(link)
    expect(JSON.parse(localStorage.getItem('patrol:patrol:instructions:target-id') ?? '""')).toBe('net.rule')
    cleanup()
    show('net')
    expect(tabNames()).not.toContain('Targets')
  })

  it('draws an Access tab with grants, grantees, seats and the controls table, none without access', () => {
    const access = feature({
      name: 'acc',
      grants: [
        { verb: 'issue list', to: ['set:read', 'seat:coder@acc'] },
        { verb: 'issue', group: true, to: ['kind:step'] },
      ],
      seats: [{ agent: 'coder', verbs: ['issue list'] }],
      controls: [{ name: 'run', does: 'runs', line: 'runs (page item-start)', page: ['item-start'], who: ['user'] }],
    })
    show('acc', { features: [...FEATURES, access] }, undefined, 'Access')
    expect(tabNames()).toContain('Access')
    expect(screen.getAllByText('issue list')).toHaveLength(2)
    expect(screen.getByText('set:read')).toBeTruthy()
    const links = screen.getAllByRole('link', { name: /coder/ })
    expect(links.map(a => a.getAttribute('href'))).toEqual(['#/patrol/critters/coder', '#/patrol/critters/coder'])
    expect(screen.getByRole('table').textContent).toContain('runs (page item-start)')
    cleanup()
    show('net')
    expect(tabNames()).not.toContain('Access')
  })

  it('windows the Access grants, seats and controls at ten rows each with Show more 1, and folds the seat verbs', () => {
    const n = Array.from({ length: 11 }, (_, k) => k)
    const access = feature({
      name: 'acc',
      grants: n.map(k => ({ verb: 'verb' + k, to: ['set:read'] })),
      seats: n.map(k => ({ agent: 'agent' + k, verbs: ['a', 'b'] })),
      controls: n.map(k => ({ name: 'ctl' + k, does: 'd', line: 'l', page: ['p'], who: ['user'] })),
    })
    show('acc', { features: [...FEATURES, access] }, undefined, 'Access')
    expect(screen.getAllByRole('button', { name: 'Show more 1' })).toHaveLength(3)
    expect(screen.queryByText('verb10')).toBeNull()
    expect(screen.queryByText('agent10')).toBeNull()
    expect(screen.queryByText('ctl10')).toBeNull()
    expect(screen.getAllByText('2 verbs')).toHaveLength(10)
    expect(screen.getAllByText('2 verbs')[0].closest('details')?.open).toBe(false)
    for (const b of screen.getAllByRole('button', { name: 'Show more 1' })) fireEvent.click(b)
    expect(screen.getByText('verb10')).toBeTruthy()
    expect(screen.getByText('agent10')).toBeTruthy()
    expect(screen.getByText('ctl10')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /^Show more/ })).toBeNull()
  })

  it('shows the power panel of docker and kind alone', () => {
    const power = { units: [{ name: 'docker', on: true, managed: true }] }
    show('docker', { power })
    expect(section('Power')?.textContent).toContain('auto')
    cleanup()
    show('tasks', { power })
    expect(screen.queryByRole('heading', { name: /^Power/ })).toBeNull()
  })

  it('lists the plugin versions and offers Update only while a plugin of a ready plugins feature is behind', () => {
    runMock.mockClear()
    const plugin = (profile: string, name: string, version: string, latest: string) => ({
      marketplace: 'acme',
      profile,
      plugin: name,
      version,
      latest,
    })
    const plugins = [
      plugin('patrol', 'rules', '1.0.0', '1.1.0'),
      plugin('patrol', 'tools', '2.0.0', '2.0.0'),
      plugin('work', 'rules', '1.0.0', '1.1.0'),
    ]
    const features = [feature({ name: 'plugins' })]
    const { container } = show('plugins', { features, plugins })
    const row = (name: string) => container.querySelector(`[data-plugin="${name}"]`)?.textContent
    expect(row('rules')).toBe('rulespatrol, work1.0.0 -> 1.1.0')
    expect(row('tools')).toBe('toolspatrol2.0.0')
    expect(screen.getByText('claude plugin update')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Update' }))
    expect(runMock.mock.calls[0].slice(0, 2)).toEqual(['plugins', undefined])
    cleanup()
    show('plugins', { features, plugins: [plugins[1], plugin('patrol', 'unread', '1.0.0', '')] })
    expect(screen.queryByRole('button', { name: 'Update' })).toBeNull()
    expect(screen.queryByText('claude plugin update')).toBeNull()
    cleanup()
    show('plugins', { features: [feature({ name: 'plugins', ready: false, off_by: 'plugins' })], plugins })
    expect(screen.queryByRole('button', { name: 'Update' })).toBeNull()
    expect(screen.queryByText('claude plugin update')).toBeNull()
    cleanup()
    show('tasks')
    expect(screen.queryByRole('button', { name: 'Update' })).toBeNull()
  })

  describe('holds', () => {
    const part = (id: number, title: string, over: Partial<ItemView> = {}): ItemView => ({
      id,
      created: NOW,
      updated: NOW,
      kind: 'part',
      category: 'friction',
      origin: 'user',
      title,
      state: 'waiting',
      waiting: { reason: WaitFeature, ref: 'tasks' },
      shape: { plan: true, review: 'sonnet', rounds: 2, design: '', land: '' },
      files: [],
      attempt: 1,
      ...over,
    })
    const task = (key: string, ...parts: ItemView[]): TaskCard => ({ key, summary: key, stage: 'parts', parts })
    const account = (over: Partial<AccountUsage> = {}): AccountUsage => ({
      profile: 'work',
      state: 'rejected',
      threshold: 80,
      windows: [],
      rejected_until: NOW + 3600,
      held: [
        { feature: 'tasks', steps: 2 },
        { feature: 'issues', steps: 5 },
      ],
      ...over,
    })
    const withProfile = FEATURES.map(f => (f.name === 'tasks' ? { ...f, profile: 'work' } : f))

    it('lists the parts waiting on the feature, each linking its part', () => {
      const tasks = [
        task(
          'DEMO-1',
          part(7, 'Wait for tasks'),
          part(8, 'Wait for reviews', { waiting: { reason: WaitFeature, ref: 'reviews' } }),
          part(9, 'Wait for you', { waiting: { reason: 'user-action', ref: 'tasks' } }),
          part(10, 'Working part', { state: 'working', waiting: {} }),
        ),
        task('DEMO-2', part(11, 'Other task part')),
      ]
      show('tasks', { tasks })
      const holds = section('Holds')
      const links = [...(holds?.querySelectorAll('a') ?? [])].map(a => a.getAttribute('href'))
      expect(links).toEqual(['#/task/DEMO-1/part/7', '#/task/DEMO-2/part/11'])
      expect(holds?.textContent).toContain('DEMO-1')
      expect(holds?.textContent).toContain('Wait for tasks')
      expect(holds?.textContent).not.toContain('Wait for reviews')
      expect(holds?.textContent).not.toContain('Wait for you')
      expect(holds?.textContent).not.toContain('Working part')
    })

    it('shows the rejected account with the steps held for the feature and the Usage link', () => {
      show('tasks', { features: withProfile, accounts: [account(), account({ profile: 'patrol' })] })
      const holds = section('Holds')
      expect(holds?.textContent).toContain('work')
      expect(holds?.textContent).toContain('rejected')
      expect(holds?.textContent).toContain('2 steps wait')
      expect(holds?.textContent).not.toContain('5 steps')
      expect(holds?.textContent).not.toContain('Parts waiting')
      expect(holds?.querySelector('a[href="#/patrol/critters/treasurer/usage"]')).not.toBeNull()
    })

    it('shows no step count for an account that is not rejected', () => {
      show('tasks', { features: withProfile, accounts: [account({ state: 'ok', held: undefined })] })
      expect(section('Holds')?.textContent).not.toContain('wait')
      expect(section('Holds')?.querySelector('a[href="#/patrol/critters/treasurer/usage"]')).not.toBeNull()
    })

    it('has no Holds block with no waiting part and no profile', () => {
      const other = part(8, 'Wait for reviews', { waiting: { reason: WaitFeature, ref: 'reviews' } })
      show('tasks', { tasks: [task('DEMO-1', other)] })
      expect(screen.queryByRole('heading', { name: /^Holds/ })).toBeNull()
    })
  })

  it('says so for a name no feature has', () => {
    show('nothing')
    expect(screen.getByText('No such feature.')).toBeTruthy()
  })

  describe('History', () => {
    const MOVES = [
      move(1, NOW - 7500, 'off', 'ready'),
      move(2, NOW - 7200, 'ready', 'off', 'work-net'),
      move(3, NOW - 3600, 'off', 'live', 'ghost'),
    ]

    it("asks the journal for the feature's last 10 transitions", async () => {
      show('tasks')
      await waitFor(() => expect(getJournal).toHaveBeenCalledTimes(1))
      const [q, signal] = getJournal.mock.calls[0]
      expect(Object.fromEntries(q)).toEqual({ kind: 'feature.state', feature: 'tasks', limit: '10' })
      expect(signal).toBeInstanceOf(AbortSignal)
      cleanup()
      getJournal.mockClear()
      show('tasks', {}, MOVES)
      expect(getJournal).not.toHaveBeenCalled()
    })

    it('lists transitions newest first with when, to and the holding check', async () => {
      getJournal.mockResolvedValue(MOVES)
      show('tasks', {}, undefined, 'History')
      await waitFor(() => expect(rowsOf()).toHaveLength(3))
      const rows = rowsOf()
      expect(rows[0]).toContain(clock(NOW - 3600))
      expect(rows[0]).toContain('live')
      expect(rows[0]).toContain('ghost')
      expect(rows[1]).toContain('off')
      expect(rows[1]).toContain('work-net')
      expect(rows[2]).toContain('ready')
      expect(rows[0]).toContain('1h')
    })

    it("shows each row's duration until the next and since on the newest", async () => {
      show('tasks', {}, MOVES, 'History')
      const rows = rowsOf()
      expect(rows[2]).toMatch(/5m$/)
      expect(rows[1]).toMatch(/1h00m$/)
      expect(rows[0]).toMatch(/since$/)
    })

    it('marks the first-start row from ready as since at least', () => {
      const first = [move(1, NOW - 600, 'ready', 'off', 'work-net'), move(2, NOW - 300, 'off', 'ready')]
      show('tasks', {}, first, 'History')
      expect(rowsOf()[1]).toContain('since at least ' + clock(NOW - 600))
      expect(rowsOf()[1]).toMatch(/at least 5m$/)
      expect(rowsOf()[0]).not.toContain('at least')
    })

    it('reads older pages with before and marks no first start while a page is older', async () => {
      const page = (from: number) =>
        Array.from({ length: 10 }, (_, i) =>
          move(from + i, NOW - 6000 + (from + i) * 60, from + i === 1 ? 'ready' : 'off', 'off', 'work-net'),
        )
      getJournal.mockResolvedValueOnce(page(11)).mockResolvedValueOnce([page(1)[0], page(1)[1]])
      show('tasks', {}, undefined, 'History')
      await waitFor(() => expect(rowsOf()).toHaveLength(10))
      fireEvent.click(screen.getByRole('button', { name: 'Show more' }))
      await waitFor(() => expect(rowsOf()).toHaveLength(12))
      expect(Object.fromEntries(getJournal.mock.calls[1][0])).toEqual({
        kind: 'feature.state',
        feature: 'tasks',
        limit: '10',
        before: '11',
      })
      expect(rowsOf().at(-1)).toContain('since at least')
      expect(screen.queryByRole('button', { name: /^Show more/ })).toBeNull()
    })

    it('links a known holding check to its row', () => {
      const { container } = show('tasks', {}, MOVES, 'History')
      const links = [...(section('History')?.querySelectorAll('a') ?? [])].map(a => a.getAttribute('href'))
      expect(links).toEqual(['#/patrol/feature/tasks#check-work-net'])
      pick('Checks')
      expect(section('Live checks')?.querySelector('#check-work-net')).not.toBeNull()
      expect(container.querySelectorAll('#check-internet')).toHaveLength(1)
    })

    it('says No transitions recorded for an empty journal', async () => {
      show('tasks', {}, [], 'History')
      expect(screen.getByText('No transitions recorded.')).toBeTruthy()
      cleanup()
      getJournal.mockResolvedValue(null)
      show('tasks', {}, undefined, 'History')
      expect(await screen.findByText('No transitions recorded.')).toBeTruthy()
    })

    it('shows a failed load as a line in the block', async () => {
      getJournal.mockRejectedValue(new Error('journal down'))
      show('tasks', {}, undefined, 'History')
      expect(await screen.findByText('journal down')).toBeTruthy()
      expect(screen.queryByText('No transitions recorded.')).toBeNull()
    })
  })

  describe('Settings, Events and Crew', () => {
    const WORK: FeatureRow = feature({
      name: 'work',
      jobs: ['mrs'],
      settings: [
        { key: 'queued_grace', value: '90s' },
        { key: 'disk_classes[0]', value: 'a' },
      ],
      publishes: [{ kind: 'task.*', keys: ['phase'] }, { kind: 'say' }],
      hears: [
        { kind: 'item.state', match: ['to'], by: 'unblocks' },
        { kind: 'job.failed', match: ['owner'], by: 'agents' },
      ],
      now: ['DEMO-1', 'mrs', 'ghost'],
    })
    const withWork = (): Partial<Board> => ({
      features: [...FEATURES, WORK],
      jobs: [job({ name: 'mrs', label: 'Mrs' })],
      sessions: [{ name: 'DEMO-1', kind: 'planner', state: 'running', task: 'DEMO-1' }],
    })

    it('links each setting to its row of the Config page', () => {
      show('work', withWork(), undefined, 'Settings')
      const rows = [...(section('Settings')?.querySelectorAll('a') ?? [])]
      expect(rows.map(a => a.getAttribute('href'))).toEqual([
        '#/patrol/feature/app/config#config-work-queued_grace',
        '#/patrol/feature/app/config#config-work-disk_classes-0-',
      ])
      expect(rows[0].textContent).toBe('queued_grace90s')
    })

    it("asks the journal for the feature's kinds and items and lists the events newest first", async () => {
      const at = (seq: number, kind: string, text: string): Event => ({
        seq,
        at: NOW - 60 * seq,
        kind,
        actor: 'x',
        text,
      })
      getJournal.mockImplementation((q: URLSearchParams) =>
        Promise.resolve(
          q.get('kind') === 'feature.state' ? [] : [at(2, 'say', 'second'), at(1, 'task.phase', 'first')],
        ),
      )
      show('work', withWork(), undefined, 'Events')
      expect(await screen.findByText('first')).toBeTruthy()
      const call = getJournal.mock.calls.find(([q]) => q.get('kind') !== 'feature.state')
      expect(Object.fromEntries(call?.[0] ?? [])).toEqual({ kind: 'task.*,say', of: 'work', limit: '10' })
      const block = section('Events')
      expect(block?.textContent).toContain('task.*')
      const text = block?.textContent ?? ''
      expect(text.indexOf('first')).toBeLessThan(text.indexOf('second'))
      expect(screen.queryByRole('button', { name: /^Show more/ })).toBeNull()
    })

    it('narrows the journal to a picked kind and shows its payload keys and the hears', async () => {
      getJournal.mockResolvedValue([])
      show('work', withWork(), undefined, 'Events')
      const chip = screen.getByRole('button', { name: 'task.*phase' })
      fireEvent.click(chip)
      await waitFor(() => expect(getJournal.mock.calls.some(([q]) => q.get('kind') === 'task.*')).toBe(true))
      expect(chip.getAttribute('aria-pressed')).toBe('true')
      fireEvent.click(chip)
      expect(chip.getAttribute('aria-pressed')).toBe('false')
      const rows = [...(section('Events')?.querySelectorAll('div.border-t') ?? [])].map(r => r.textContent)
      expect(rows).toContain('item.stateunblocksto')
      expect(rows).toContain('job.failedagents with jobsowner')
    })

    it('reads the page of events before the oldest held on Show more', async () => {
      const at = (seq: number): Event => ({ seq, at: NOW - seq, kind: 'say', actor: 'x', text: 'event ' + seq })
      getJournal.mockImplementation((q: URLSearchParams) => {
        if (q.get('kind') === 'feature.state') return Promise.resolve([])
        return Promise.resolve(q.get('before') ? [at(1), at(2)] : Array.from({ length: 10 }, (_, i) => at(i + 3)))
      })
      show('work', withWork(), undefined, 'Events')
      expect(await screen.findByText('event 12')).toBeTruthy()
      fireEvent.click(screen.getByRole('button', { name: 'Show more' }))
      expect(await screen.findByText('event 1')).toBeTruthy()
      const call = getJournal.mock.calls.find(([q]) => q.get('before'))
      expect(call?.[0].get('before')).toBe('3')
      expect(screen.queryByRole('button', { name: /^Show more/ })).toBeNull()
    })

    it('makes no events call for a feature without events and shows a failed one', async () => {
      show('tasks')
      await waitFor(() => expect(getJournal).toHaveBeenCalledTimes(1))
      expect(tabNames()).not.toContain('Events')
      cleanup()
      getJournal.mockRejectedValue(new Error('journal down'))
      show('work', withWork(), undefined, 'Events')
      expect(await screen.findAllByText('journal down')).not.toHaveLength(0)
      expect(section('Events')?.textContent).toContain('journal down')
    })

    it('takes the given events and sessions instead of fetching them', () => {
      const given: Event[] = [{ seq: 1, at: NOW - 30, kind: 'say', actor: 'x', text: 'given' }]
      const ended = [{ name: 'area:work:1', kind: 'step', at: NOW - 30 }]
      hold.b = testBoard({ ...withWork(), checks: CHECKS })
      render(<FeaturePage name="work" transitions={[]} events={given} ended={ended} />)
      expect(section('Crew')?.textContent).toContain('area:work:1')
      pick('Events')
      expect(section('Events')?.textContent).toContain('given')
      expect(getJournal).not.toHaveBeenCalled()
      expect(getFeatureSessions).not.toHaveBeenCalled()
    })

    it('shows what runs now, linking a session and a job, and the sessions that ended lately', async () => {
      getFeatureSessions.mockResolvedValue([
        { name: 'item:7:coder:1', kind: 'step', item: 'issue', at: NOW - 600 },
        { name: 'DEMO-9', kind: 'planner', task: 'DEMO-9', at: NOW - 7200 },
      ])
      show('work', withWork())
      expect(await screen.findByText('item:7:coder:1')).toBeTruthy()
      expect(getFeatureSessions.mock.calls[0][0]).toBe('work')
      const crew = section('Crew')
      const hrefs = [...(crew?.querySelectorAll('a') ?? [])].map(a => a.getAttribute('href'))
      expect(hrefs).toEqual(['#/task/DEMO-1', '#/patrol/feature/work#job-mrs'])
      expect(crew?.textContent).toContain('ghost')
      expect(crew?.textContent).toContain('step')
      expect(crew?.textContent).toContain('issue')
      expect(crew?.textContent).toContain('DEMO-9')
      expect(crew?.textContent).toContain('10m')
      pick('Jobs')
      expect(section('Jobs')?.querySelector('#job-mrs')).not.toBeNull()
    })

    it('hides Recent with no ended sessions and Crew with nothing in it', async () => {
      show('work', withWork())
      await waitFor(() => expect(getFeatureSessions).toHaveBeenCalled())
      expect(section('Crew')?.textContent).toContain('Now')
      expect(section('Crew')?.textContent).not.toContain('Recent')
      cleanup()
      show('net')
      expect(tabNames()).not.toContain('Crew')
    })

    it('gives a feature without members Crew for its ended sessions alone', async () => {
      getFeatureSessions.mockResolvedValue([{ name: 'area:work:1', kind: 'step', at: NOW - 600 }])
      show('docker', { features: [feature({ name: 'docker' })] })
      expect(await screen.findByText('area:work:1')).toBeTruthy()
      expect(tabNames()[0]).toBe('Crew')
      expect(section('Crew')?.textContent).toContain('Recent')
      expect(section('Crew')?.textContent).not.toContain('Now')
    })

    it('opens a feature without members on its next tab while only a job runs', async () => {
      show('work', {
        features: [feature({ name: 'work', jobs: ['mrs'], now: ['mrs'] })],
        jobs: [job({ name: 'mrs', label: 'Mrs' })],
      })
      await waitFor(() => expect(getFeatureSessions).toHaveBeenCalled())
      expect(tabNames()).not.toContain('Crew')
      expect(tabNames()[0]).toBe('Jobs')
      expect(section('Jobs')).toBeTruthy()
    })

    it('shows no block, none line or dash for a bare feature', () => {
      const { container } = show('docker', { features: [feature({ name: 'docker' })] })
      expect(tabNames()).toEqual(['Pins', 'Sidebar', 'History'])
      for (const title of ['Settings', 'Events', 'Crew', 'Cascade', 'Jobs', 'Holds'])
        expect(screen.queryByRole('heading', { name: new RegExp('^' + title) })).toBeNull()
      expect(container.textContent).not.toMatch(/none|—/i)
    })
  })

  describe('Cascade', () => {
    it('leaves out the row of a side with no features, and the block when both are empty', () => {
      show('issues')
      expect(section('Cascade')?.textContent).toContain('Needs')
      expect(section('Cascade')?.textContent).not.toContain('Needed by')
      cleanup()
      show('net')
      expect(section('Cascade')?.textContent).toContain('Needed by')
      expect(section('Cascade')?.textContent).not.toMatch(/Needs/)
      cleanup()
      show('plugins')
      expect(screen.queryByRole('heading', { name: /^Cascade/ })).toBeNull()
    })
  })

  describe('Sub-features', () => {
    const claude = [
      feature({ name: 'claude', needed_by: ['claude/work', 'claude/home', 'usage'] }),
      feature({ name: 'claude/work', parent: 'claude', needs: ['claude'] }),
      feature({ name: 'claude/home', parent: 'claude', needs: ['claude'], ready: false, holder: 'home-login' }),
      feature({ name: 'usage', needs: ['claude'] }),
    ]

    it('lists them in their own block, apart from Needed by, and names the parent on theirs', () => {
      show('claude', { features: claude })
      const subs = section('Sub-features')
      expect(subs?.querySelector(`a[href="${featureHref('claude/work')}"]`)).toBeTruthy()
      expect(subs?.querySelector(`a[href="${featureHref('claude/home')}"]`)?.textContent).toContain('home-login')
      const by = section('Cascade')?.textContent ?? ''
      expect(by).toContain('Needed by')
      expect(by).toContain('usage')
      expect(by).not.toContain('claude/')
      cleanup()
      show('claude/work', { features: claude })
      const c = section('Cascade')?.textContent ?? ''
      expect(c).toContain('Parent')
      expect(c).toContain('claude')
      expect(screen.queryByRole('heading', { name: /^Sub-features/ })).toBeNull()
    })
  })

  it('lands on the devkube row of kind named by the anchor', async () => {
    Element.prototype.scrollIntoView = vi.fn()
    history.replaceState(null, '', '/#/patrol/feature/kind#' + devkubeAnchor('pictures'))
    const { container } = show('kind', {
      power: { units: [{ name: 'kind', on: true, managed: true }] },
      devkubes: [{ context: 'kind-dev', namespace: 'pictures', holder: 'DEMO-101', worktree: '/w', since: NOW - 7200 }],
    })
    await waitFor(() => expect(container.querySelector('#' + devkubeAnchor('pictures') + '[data-flash]')).toBeTruthy())
  })
})

describe('FeaturePage tabs', () => {
  const JOBS = [job({ name: 'mrs', label: 'Mrs' })]

  it('keeps the picked tab per feature', () => {
    show('tasks', { jobs: JOBS }, [], 'Jobs')
    expect(localStorage.getItem('patrol:feature:tab:tasks')).toBe('"jobs"')
    cleanup()
    show('tasks', { jobs: JOBS })
    expect(screen.getByRole('button', { name: 'Jobs' }).getAttribute('aria-current')).toBe('true')
    cleanup()
    show('issues', { jobs: [job({ name: 'items' })] })
    expect(screen.getByRole('button', { name: 'Crew' }).getAttribute('aria-current')).toBe('true')
  })

  const offer = (id: number, name: string, widget = 'feature'): PinView => ({
    id,
    route: 'patrol/feature/' + name,
    kind: 'feature',
    widget,
    name: widget,
    label: name,
    cols: 2,
    rows: 1,
    sizes: ['2x1'],
    size: 's',
    body: { head: { title: name } },
  })
  const pin_catalog = [
    offer(-1, 'claude'),
    offer(-2, 'claude', 'account'),
    offer(-3, 'tasks'),
    offer(-4, 'claude/work'),
  ]

  it('draws a Pins tab for every feature: the default pin, then its own ones', () => {
    show('claude', { features: [feature({ name: 'claude' })], pin_catalog }, [], 'Pins')
    expect(screen.getAllByRole('option')).toHaveLength(2)
    expect(screen.queryByRole('button', { name: 'Pin to Patrol' })).toBeNull()
    fireEvent.click(screen.getAllByRole('option')[1])
    expect(screen.getAllByRole('button', { name: 'Pin to Patrol' })).toHaveLength(1)
    expect(screen.getByText('account')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /Remove/ })).toBeNull()
    cleanup()
    show('tasks', { pin_catalog }, [], 'Pins')
    expect(screen.getAllByRole('option')).toHaveLength(1)
    fireEvent.click(screen.getByRole('option'))
    expect(screen.getAllByRole('button', { name: 'Pin to Patrol' })).toHaveLength(1)
    expect(screen.getAllByText('tasks').length).toBeGreaterThan(0)
  })

  it('adds, removes and drops a broken sidebar entry on the Sidebar tab', async () => {
    const entry = { tone: 'done', text: 'tasks' }
    const added = { ...offer(7, 'tasks'), page: 'sidebar', entry }
    const gone = { ...offer(8, 'tasks', 'gone'), page: 'sidebar', broken: 'widget gone of tasks is not declared' }
    const post = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => new Response('{"ok":true}'))
    const open = (items: PinView[]) => {
      cleanup()
      post.mockClear()
      show(
        'tasks',
        { pin_catalog: [{ ...offer(-3, 'tasks'), entry }], pins: { place: '', fold: '', items } },
        [],
        'Sidebar',
      )
    }
    const flip = async (name: RegExp) => {
      await act(async () => {
        fireEvent.click(screen.getByRole('switch', { name }))
      })
      const [url, init] = post.mock.calls[0]
      return [url, JSON.parse(new URLSearchParams(String(init?.body)).get('args') ?? '{}')]
    }

    open([])
    expect(await flip(/Show tasks/)).toEqual(['/patrol/pin', expect.objectContaining({ page: 'sidebar' })])
    open([added, gone])
    expect(await flip(/Show tasks/)).toEqual(['/patrol/unpin', { id: 7 }])
    open([added, gone])
    expect(screen.getByText(gone.broken)).toBeTruthy()
    expect(await flip(/Show gone/)).toEqual(['/patrol/unpin', { id: 8 }])
    post.mockRestore()
  })

  it('opens a sub-feature named with a slash and lists its pin under its full route', () => {
    expect(routeOf('#/patrol/feature/claude%2Fwork')).toEqual(['patrol', 'feature', 'claude/work'])
    const row = feature({ name: 'claude/work', parent: 'claude', needs: ['claude'] })
    show('claude/work', { features: [feature({ name: 'claude' }), row], pin_catalog }, [], 'Pins')
    fireEvent.click(screen.getByRole('option'))
    expect(screen.getAllByText('claude/work').length).toBeGreaterThan(0)
    expect(screen.getAllByRole('button', { name: 'Pin to Patrol' })).toHaveLength(1)
  })

  it('opens the Crew when the stored tab is one the feature lacks', () => {
    localStorage.setItem('patrol:feature:tab:tasks', '"settings"')
    show('tasks')
    expect(screen.getByRole('button', { name: 'Crew' }).getAttribute('aria-current')).toBe('true')
    expect(section('Crew')).not.toBeNull()
  })

  it('draws the fixed blocks and the body of the one picked tab', () => {
    show('tasks', { jobs: JOBS, tasks: [], accounts: [] }, [], 'Jobs')
    expect(section('Cascade')).not.toBeNull()
    expect(section('Jobs')).not.toBeNull()
    for (const gone of ['Crew', 'Live checks', 'History'])
      expect(screen.queryByRole('heading', { name: new RegExp('^' + gone) })).toBeNull()
  })

  describe('anchors', () => {
    const flashed = (id: string) => document.getElementById(id)?.hasAttribute('data-flash')

    beforeEach(() => {
      Element.prototype.scrollIntoView = vi.fn()
    })

    it('opens the Jobs tab for a job anchor and flashes the row', async () => {
      history.replaceState(null, '', '/#/patrol/feature/tasks#job-mrs')
      show('tasks', { jobs: JOBS })
      await waitFor(() => expect(flashed('job-mrs')).toBe(true))
      expect(screen.getByRole('button', { name: 'Jobs' }).getAttribute('aria-current')).toBe('true')
    })

    it('opens the Checks tab for a check anchor and flashes the row', async () => {
      history.replaceState(null, '', '/#/patrol/feature/tasks#check-work-net')
      show('tasks')
      await waitFor(() => expect(flashed('check-work-net')).toBe(true))
      expect(screen.getByRole('button', { name: 'Checks' }).getAttribute('aria-current')).toBe('true')
    })

    it('opens the tab of an inline page for a page anchor', async () => {
      history.replaceState(null, '', '/#/patrol/feature/store#page-tables')
      show('store', { features: [feature({ name: 'store', pages: ['disk', 'tables'] })] })
      await waitFor(() => expect(flashed('page-tables')).toBe(true))
      expect(screen.getByRole('button', { name: 'Tables' }).getAttribute('aria-current')).toBe('true')
    })
  })
})

describe('FeaturePage pages', () => {
  const PAGED = [
    ...FEATURES,
    feature({ name: 'app', pages: ['config'] }),
    feature({ name: 'prompts', pages: ['instructions'] }),
    feature({ name: 'repositories', pages: ['list'] }),
    feature({ name: 'page', pages: ['ui-kit'] }),
    feature({ name: 'store', pages: ['disk', 'tables'] }),
    feature({ name: 'errors', pages: ['garage'] }),
    feature({ name: 'team', jobs: [], expert: 'supervisor', team: ['supervisor'] }),
  ]
  const open = (name: string) => show(name, { features: PAGED })
  const rows = () => [...(section('Pages')?.querySelectorAll('a') ?? [])].map(a => a.getAttribute('href'))

  it('lists the one page of a feature as a row on the page, to its route', () => {
    open('app')
    expect(rows()).toEqual(['#/patrol/feature/app/config'])
    expect(section('Pages')?.textContent).toContain('Every setting in effect')
    expect(tabNames()).toEqual(['Pins', 'Sidebar', 'History'])
    cleanup()
    open('prompts')
    expect(rows()).toEqual(['#/patrol/feature/prompts/instructions'])
    cleanup()
    open('repositories')
    expect(rows()).toEqual(['#/patrol/feature/repositories/list'])
    expect(section('Pages')?.textContent).toContain('List')
  })

  it('leads the rows with the section page', () => {
    show('app', { features: [...FEATURES, feature({ name: 'app', route: 'patrol', pages: ['config'] })] })
    pick('Pages')
    expect(rows()).toEqual(['#/patrol', '#/patrol/feature/app/config'])
  })

  it('draws no Pages block for a feature without pages', () => {
    open('net')
    expect(screen.queryByRole('heading', { name: /^Pages/ })).toBeNull()
  })

  it('puts several routed pages in a Pages tab, after the Jobs', () => {
    const features = [...PAGED, feature({ name: 'bus', pages: ['deliveries', 'subscriptions'], jobs: ['mrs'] })]
    show('bus', { features, jobs: [job({ name: 'mrs' })] })
    expect(tabNames()).toEqual(['Jobs', 'Pages', 'Pins', 'Sidebar', 'History'])
    expect(screen.queryByRole('heading', { name: /^Pages/ })).toBeNull()
    pick('Pages')
    expect(rows()).toEqual(['#/patrol/feature/bus/deliveries', '#/patrol/feature/bus/subscriptions'])
  })

  it('draws the inline pages of the store feature as tabs of their own, each under its anchor', () => {
    const { container } = open('store')
    expect(tabNames()).toEqual(['Pins', 'Sidebar', 'History', 'Disk', 'Tables'])
    expect(screen.queryByRole('heading', { name: /^Pages/ })).toBeNull()
    expect(container.querySelector('#page-disk')).toBeNull()
    pick('Disk')
    expect(container.querySelector('#page-disk #patrol-disk')).not.toBeNull()
    expect(container.querySelector('#page-tables')).toBeNull()
    pick('Tables')
    expect(container.querySelector('#page-tables #store-tables')).not.toBeNull()
  })

  it('draws the Garage block of the errors feature from the board causes, as no row', () => {
    const { container } = show(
      'errors',
      { features: PAGED, causes: [{ kind: 'problem', what: 'feed', why: 'disk full', fix: { kind: 'none' } }] },
      undefined,
      'Garage',
    )
    expect(screen.queryByRole('heading', { name: /^Pages/ })).toBeNull()
    expect(container.querySelector('#page-garage #patrol-garage')).not.toBeNull()
    expect(screen.getByText('disk full', { exact: false })).toBeTruthy()
    expect(screen.queryByLabelText('Collapse Garage')).toBeNull()
  })

  it('draws no members directory and no gallery row on the team feature page', () => {
    open('team')
    expect(screen.queryByLabelText('Search members')).toBeNull()
    expect(screen.queryByRole('heading', { name: /^Members/ })).toBeNull()
    expect(screen.queryByRole('heading', { name: /^Pages/ })).toBeNull()
    expect(section('Crew')?.querySelector('a[href="#/patrol/critters/supervisor"]')).not.toBeNull()
  })

  it('draws the This phone block on the remote page of a paired phone and not on the desktop', () => {
    const over = { features: [feature({ name: 'remote' })] }
    show('remote', over)
    expect(screen.queryByRole('region', { name: 'This phone' })).toBeNull()
    cleanup()
    const metas = [
      ['patrol-entry', 'tailnet'],
      ['patrol-token', 't'],
      ['patrol-push-key', 'k'],
    ].map(([name, content]) => Object.assign(document.createElement('meta'), { name, content }))
    document.head.append(...metas)
    try {
      show('remote', over)
      const block = screen.getByRole('region', { name: 'This phone' })
      expect(block.querySelector('[data-push]')).not.toBeNull()
      expect(within(block).getByRole('button', { name: 'Forget this device' })).toBeTruthy()
    } finally {
      metas.forEach(m => m.remove())
    }
  })

  it('opens the UI kit tab from its row in cmux and its route in a browser', () => {
    open('page')
    const link = screen.getByRole('link', { name: /UI kit/ })
    expect(link.getAttribute('href')).toBe('#/patrol/feature/page/ui-kit')
    fireEvent.click(link)
    expect(runMock).not.toHaveBeenCalled()
    history.replaceState(null, '', '/?in=cmux')
    fireEvent.click(link)
    expect(runMock).toHaveBeenCalledWith('kit', { route: 'patrol/feature/page/ui-kit' })
  })
})
