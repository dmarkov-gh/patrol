import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { devkubeAnchor } from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { PowerPanel, PowerWidget } from './docker'

import type {
  Board,
  DockerDiskView,
  DockerUsageView,
  FeatureRow,
  Job,
  NamespaceRow,
  PowerUnit,
  PowerView,
} from '../../sdk'

const runMock = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

const NOW = 1_700_000_000
const asked = new WeakMap<PowerUnit, string>()

// A unit as the panel reads it: `state` is what the board holds as a move, node counts and the docker and kind features.
const unit = ({ state = 'up', ...u }: Partial<PowerUnit> & { name: string; state?: string }): PowerUnit => {
  const out: PowerUnit = { managed: true, on: false, ...u }
  if (state === 'starting' || state === 'stopping') out.moving = state
  if (state === 'down') [out.nodes, out.nodes_up] = [out.nodes ?? 2, out.nodes_up ?? 0]
  if (state === 'none') out.nodes = 0
  if (state === 'partial') [out.nodes, out.nodes_up] = [out.nodes ?? 2, out.nodes_up ?? 1]
  asked.set(out, state)
  return out
}
// The units, each with its own auto as given.
const each = (...units: [PowerUnit, boolean][]): PowerView => ({
  units: units.map(([u, on]) => {
    const out = { ...u, on }
    asked.set(out, asked.get(u) ?? 'up')
    return out
  }),
})
const power = (on: boolean, ...units: PowerUnit[]): PowerView =>
  each(...units.map((u): [PowerUnit, boolean] => [u, on]))

// The docker and kind features the units' states imply: a kind that is not ready is held by docker while docker is not.
function featuresOf(s?: PowerView): FeatureRow[] {
  const ready = (name: string) => {
    const u = s?.units.find(x => x.name === name)
    return ['up', 'stopping'].includes((u && asked.get(u)) ?? 'up')
  }
  const docker = ready('docker')
  const kind = docker && ready('kind')
  const held = docker ? 'kind' : 'docker'
  return [
    { name: 'docker', live: true, ready: docker, holder: docker ? undefined : 'docker' },
    { name: 'kind', live: true, ready: kind, holder: kind ? undefined : held },
  ]
}
const DEVKUBES = [
  { context: 'kind-dev', namespace: 'pictures', holder: 'DEMO-101', worktree: '/w', since: NOW - 7200 },
  { context: 'kind-dev', namespace: 'gate', holder: '', worktree: '', since: NOW - 3000, waiting: [] },
]

const Both = ({ b }: { b: Board }) => (
  <>
    <PowerPanel b={b} name="docker" />
    <PowerPanel b={b} name="kind" />
  </>
)

const board = (s?: PowerView, over: Partial<Board> = {}) => testBoard({ power: s, features: featuresOf(s), ...over })
const text = (c: HTMLElement) => c.textContent ?? ''
const child = (c: HTMLElement, sel: string) => c.querySelector(sel)?.closest('.border-l')

beforeEach(() => {
  localStorage.clear()
  Reflect.set(globalThis, 'innerWidth', 1280)
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW * 1000)
  runMock.mockClear()
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  history.replaceState(null, '', '/')
})

const dockerUp = unit({ name: 'docker', needs: ['DEMO-101', 'kind-dev'], containers: 3, idle: 1800 })
const kindUp = unit({ name: 'kind', cluster: 'dev', needs: ['devkube pictures', 'devkube gate'], idle: 600 })
const kindDown = unit({ name: 'kind', cluster: 'dev', state: 'down', idle: 600 })

describe('Docker rows', () => {
  it('reads each unit by its state, needs, idle stop and containers', () => {
    const idle = unit({ name: 'docker', stop_at: NOW + 22 * 60, containers: 0 })
    const kept = unit({ name: 'docker', containers: 2 })
    const { container, rerender } = render(<Both b={board(power(true, dockerUp, kindUp))} />)
    expect(text(container)).toContain('awake · needed by DEMO-101, kind-dev · 3 containers')
    expect(text(container)).not.toMatch(/\d awake/)
    expect(text(container)).toContain('needed by 2 devkubes')
    expect(text(container)).toContain('kind-dev')

    rerender(<Both b={board(power(true, idle, unit({ name: 'kind', state: 'down' })))} />)
    expect(text(container)).toContain('awake · no need · stops in 22m')
    expect(text(container)).toContain('down · no need')

    rerender(<Both b={board(power(true, kept, unit({ name: 'kind', state: 'partial', needs: ['devkube a'] })))} />)
    expect(text(container)).toContain('awake · no need · kept by 2 containers')
    expect(text(container)).not.toContain('stops in')
    expect(text(container)).toContain('partial · 1 of 2 nodes running · needed by 1 devkube')
  })

  it('reads a failed start with its retry, and the cluster waiting for docker', () => {
    const failed = unit({
      name: 'docker',
      state: 'down',
      verb: 'start',
      retry_at: NOW + 4 * 60,
      needs: ['DEMO-101'],
      error: 'start docker: exit 1',
    })
    const waiting = unit({ name: 'kind', cluster: 'dev', state: 'down', needs: ['devkube pictures'] })
    const { container, rerender } = render(<Both b={board(power(true, failed, kindDown))} />)
    expect(text(container)).toContain('start failed · retry in 4m · needed by DEMO-101')
    expect(text(container)).toContain('start docker: exit 1')
    expect(text(container)).toContain('down · docker')
    expect(screen.getByText('start failed').className).toContain('t-fail')

    rerender(<Both b={board(power(true, failed, waiting))} />)
    expect(text(container)).toContain('down · docker · for pictures')

    const tapped = unit({ name: 'docker', state: 'down', needs: ['DEMO-101'], error: 'start docker: exit 1' })
    rerender(<Both b={board(power(false, tapped, kindDown))} />)
    expect(screen.getByText('failed')).toBeTruthy()
    expect(text(container)).not.toContain('retry in')
    expect(text(container)).toContain('down · docker · no need')
  })

  it('reads the docker feature down and the cluster it holds, from the features', () => {
    const b = board(power(false, dockerUp, kindUp), {
      features: [
        { name: 'docker', live: true, ready: false, holder: 'docker' },
        { name: 'kind', live: true, ready: false, holder: 'docker' },
      ],
    })
    const { container } = render(<Both b={b} />)
    expect(text(container)).toContain('down · needed by DEMO-101')
    expect(text(container)).toContain('down · docker · needed by 2 devkubes')
    expect(screen.queryByTitle('Stop docker')).toBeNull()
    expect(screen.getByTitle('Start docker')).toBeTruthy()
  })

  it('reads the cluster down from its own feature while docker is ready', () => {
    const kind = unit({ name: 'kind', cluster: 'dev', state: 'down', needs: ['devkube pictures', 'devkube gate'] })
    const b = board(power(false, dockerUp, kind), {
      features: [
        { name: 'docker', live: true, ready: true },
        { name: 'kind', live: true, ready: false, holder: 'kind' },
      ],
    })
    const { container } = render(<Both b={b} />)
    expect(text(container)).toContain('awake · needed by DEMO-101')
    expect(text(container)).toMatch(/down · needed by 2 devkubes/)
    expect(text(container)).not.toContain('down · docker')
  })

  it('reads starting and stopping with their age, and never as no need', () => {
    const starting = unit({ name: 'docker', state: 'starting', needs: ['DEMO-101'], moved_at: NOW - 60 })
    const { container, rerender } = render(<Both b={board(power(true, starting, kindDown))} />)
    expect(text(container)).toContain('waking · for DEMO-101 · 1m')

    const stopping = unit({ name: 'kind', cluster: 'dev', state: 'stopping', idle: 600, moved_at: NOW - 60 })
    rerender(<Both b={board(power(true, unit({ name: 'docker', stop_at: NOW + 60 }), stopping))} />)
    expect(text(container)).toContain('stopping · no devkube for 10m · 1m')

    rerender(
      <Both
        b={board(power(true, unit({ name: 'docker', state: 'stopping', idle: 1800, moved_at: NOW - 60 }), kindDown))}
      />,
    )
    expect(text(container)).toContain('stopping · no need for 30m · 1m')

    rerender(<Both b={board(power(false, unit({ name: 'docker', state: 'starting', moved_at: NOW }), kindDown))} />)
    expect(text(container)).toContain('waking · now')
    expect(text(container)).not.toContain('waking · no need')

    rerender(<Both b={board(power(false, dockerUp, unit({ name: 'kind', state: 'stopping', moved_at: NOW })))} />)
    expect(text(container)).toContain('stopping · now')
    expect(text(container)).not.toMatch(/stopping · no (need|dev)/)
  })

  it('reads a partial cluster by its nodes, in the work tone', () => {
    const partial = unit({
      name: 'kind',
      cluster: 'dev',
      state: 'partial',
      needs: ['devkube a'],
      nodes_up: 1,
      nodes: 2,
    })
    const { container } = render(<Both b={board(power(true, dockerUp, partial))} />)
    expect(text(container)).toContain('partial · 1 of 2 nodes running · needed by 1 devkube')
    expect(screen.getByText('partial').className).toContain('t-work')
  })

  it('names a cluster with no node, and gives it no button', () => {
    render(<Both b={board(power(false, unit({ name: 'docker' }), unit({ name: 'kind', state: 'none' })))} />)
    expect(screen.getByText('no cluster')).toBeTruthy()
    expect(screen.getByText('no node with its label')).toBeTruthy()
    expect(screen.queryByTitle('Start kind')).toBeNull()
    expect(screen.queryByTitle('Stop kind')).toBeNull()
  })

  it('reads an unmanaged unit as not configured, with no button', () => {
    const { container } = render(
      <Both
        b={board(
          power(
            false,
            unit({ name: 'docker', managed: false, state: '' }),
            unit({ name: 'kind', managed: false, state: '' }),
          ),
        )}
      />,
    )
    expect(screen.getAllByText('not configured')).toHaveLength(2)
    expect(text(container)).toContain('docker.start and docker.stop are empty')
    expect(text(container)).toContain('kind.power start and stop are empty')
    expect(container.querySelector('[title^="Start"], [title^="Stop"]')).toBeNull()
  })

  it('says there is no reading yet, with the job pace', () => {
    const jobs: Job[] = [{ name: 'power', label: 'Power', owner: 'patrol', does: [], state: 'ok', every: '30s' }]
    const { container } = render(<Both b={board(undefined, { jobs })} />)
    expect(screen.getAllByText('no reading yet')).toHaveLength(2)
    expect(text(container)).toContain('job runs every 30s')
  })
})

describe('Power panel', () => {
  it('reads a feature that sleeps as asleep, idle, with a Start while its auto is off', () => {
    const b = board(power(false, dockerUp, kindDown), {
      features: [
        { name: 'docker', live: true, ready: true },
        { name: 'kind', live: false, ready: false, asleep: true },
      ],
    })
    const { container } = render(<PowerPanel b={b} name="kind" />)
    expect(text(container)).toContain('asleep · no need')
    expect(screen.getByText('asleep').className).not.toMatch(/t-(work|fail)/)
    expect(container.querySelector('svg.size-4.text-faint')).toBeTruthy()
    expect(screen.getByTitle('Start kind')).toBeTruthy()
    expect(screen.queryByTitle('Stop kind')).toBeNull()
  })

  it('reads the states as awake, waking, stopping, partial, no cluster and down', () => {
    const words = (u: PowerUnit) => {
      const { container } = render(<PowerPanel b={board(power(false, u))} name={u.name} />)
      const out = text(container)
      cleanup()
      return out
    }
    expect(words(unit({ name: 'docker' }))).toContain('awake')
    expect(words(unit({ name: 'docker', state: 'starting' }))).toContain('waking')
    expect(words(unit({ name: 'docker', state: 'stopping' }))).toContain('stopping')
    expect(words(unit({ name: 'kind', state: 'partial' }))).toContain('partial')
    expect(words(unit({ name: 'kind', state: 'none' }))).toContain('no cluster')
    expect(words(unit({ name: 'docker', state: 'down' }))).toContain('down')
  })

  it('gives a feature of neither docker nor kind its state, needs, stop timer, auto and button', () => {
    const relay = (over: Partial<PowerUnit>): Board => {
      const u: PowerUnit = { name: 'relay', on: true, managed: true, needs: ['DEMO-101'], stop_at: NOW + 600, ...over }
      return testBoard({ power: { units: [u] }, features: [{ name: 'relay', live: true, ready: true }] })
    }
    const { container, rerender } = render(<PowerPanel b={relay({})} name="relay" />)
    expect(text(container)).toContain('awake · needed by DEMO-101 · stops in 10m')
    expect(screen.getByText('auto')).toBeTruthy()
    expect(text(container)).not.toContain('CPU and memory')

    rerender(<PowerPanel b={relay({ on: false })} name="relay" />)
    expect(screen.getByTitle('Stop relay')).toBeTruthy()

    rerender(<PowerPanel b={relay({ managed: false })} name="relay" />)
    expect(text(container)).toContain('relay power is not configured')
  })

  it('reads a switch unit with a live toggle and no button', async () => {
    const gauge = (over: Partial<PowerUnit>): Board => {
      const u: PowerUnit = { name: 'gauge', on: true, by: 'user', at: NOW - 120, managed: false, switch: true, ...over }
      return testBoard({ power: { units: [u] }, features: [{ name: 'gauge', live: true, ready: true }] })
    }
    const { container, rerender } = render(<PowerPanel b={gauge({})} name="gauge" />)
    expect(text(container)).toContain('on')
    expect(text(container)).toContain('user')
    expect(text(container)).not.toContain('not configured')
    expect(container.querySelector('[title^="Start"], [title^="Stop"]')).toBeNull()
    const toggle = screen.getByText('switch').closest('button')
    expect(toggle?.className).toContain('t-accent')
    if (toggle) fireEvent.click(toggle)
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('power', { action: 'off', feature: 'gauge' }))

    rerender(<PowerPanel b={gauge({ on: false })} name="gauge" />)
    expect(screen.getByText('off')).toBeTruthy()
    expect(screen.getByText('switch').closest('button')?.className).not.toContain('t-accent')

    rerender(<PowerPanel b={gauge({ error: 'gauge answered 429; turn the switch off and on' })} name="gauge" />)
    expect(text(container)).toContain('answered 429')
  })

  it('counts the devkubes among the needs of kind only', () => {
    const kind = unit({ name: 'kind', cluster: 'dev', needs: ['DEMO-1', 'devkube a', 'devkube b'] })
    const { container, rerender } = render(<PowerPanel b={board(power(true, dockerUp, kind))} name="kind" />)
    expect(text(container)).toContain('needed by DEMO-1, 2 devkubes')

    const docker = unit({ name: 'docker', needs: ['devkube a'] })
    rerender(<PowerPanel b={board(power(true, docker, kindUp))} name="docker" />)
    expect(text(container)).toContain('needed by devkube a')
  })
})

describe('Docker unit icons', () => {
  const icons = (c: HTMLElement, cls: string) => c.querySelectorAll(`svg.size-4.${cls}:not(.flex-none)`).length

  it('are grey on down, no cluster, not configured and no reading, and accent while working', () => {
    const { container, rerender } = render(<Both b={board(power(true, dockerUp, kindDown))} />)
    expect(icons(container, 'text-accent')).toBe(1)
    expect(icons(container, 'text-faint')).toBe(1)

    rerender(<Both b={board(power(true, dockerUp, unit({ name: 'kind', state: 'none' })))} />)
    expect(icons(container, 'text-faint')).toBe(1)

    rerender(
      <Both
        b={board(power(true, unit({ name: 'docker', state: 'starting' }), unit({ name: 'kind', state: 'starting' })))}
      />,
    )
    expect(icons(container, 'text-accent')).toBe(2)

    rerender(<Both b={board(power(true, dockerUp, unit({ name: 'kind', state: 'partial' })))} />)
    expect(icons(container, 'text-accent')).toBe(2)

    rerender(
      <Both
        b={board(power(false, unit({ name: 'docker', managed: false }), unit({ name: 'kind', managed: false })))}
      />,
    )
    expect(icons(container, 'text-faint')).toBe(2)

    rerender(<Both b={board(undefined)} />)
    expect(icons(container, 'text-faint')).toBe(2)
  })

  it('go red on a failed unit', () => {
    const failed = unit({ name: 'docker', state: 'down', error: 'start docker: exit 1' })
    const { container } = render(<Both b={board(power(true, failed, kindDown))} />)
    expect(icons(container, 'text-fail')).toBe(1)
    expect(icons(container, 'text-faint')).toBe(1)
  })

  it('show in the wide row as a state dot named by the state', () => {
    const { container } = render(<PowerWidget b={board(power(true, dockerUp, kindDown))} />)
    expect(container.querySelector('.dot.t-work[title="awake"]')).toBeTruthy()
    expect(container.querySelector('.dot.t-idle[title="down"]')).toBeTruthy()
    const failed = unit({ name: 'docker', state: 'down', error: 'start docker: exit 1' })
    const { container: other } = render(<PowerWidget b={board(power(true, failed, kindDown))} />)
    expect(other.querySelector('.dot.t-fail[title="failed"]')).toBeTruthy()
  })
})

describe('Docker wide rows', () => {
  it('PowerWidget title reads Power over the docker and kind rows', () => {
    const { container } = render(<PowerWidget b={board(power(true, dockerUp, kindUp))} />)
    expect(screen.getByRole('heading', { name: 'Power' })).toBeTruthy()
    expect(text(container)).toContain('docker')
    expect(text(container)).toContain('kind')
    expect(text(container)).toContain('2 awake')
  })

  it('keep the container count whole in the right slot, off the facts', () => {
    const { container } = render(<PowerWidget b={board(power(true, dockerUp, kindUp))} />)
    expect(screen.getByText('3 containers').parentElement?.parentElement?.className).toContain('flex-none')
    expect(container.querySelector('[title^="awake ·"] > .truncate')?.textContent).toBe(
      'awake · needed by DEMO-101, kind-dev',
    )
    expect(text(container)).toContain('2 awake')
  })

  it('hold the full facts in the tip, the error after a blank line', () => {
    const failed = unit({
      name: 'docker',
      state: 'down',
      verb: 'start',
      retry_at: NOW + 4 * 60,
      needs: ['DEMO-101'],
      error: 'start docker: exit 1',
    })
    const { container } = render(<PowerWidget b={board(power(true, failed, kindDown))} />)
    const row = container.querySelector('[title^="start failed"]')
    expect(row?.getAttribute('title')).toBe('start failed · retry in 4m · needed by DEMO-101\n\nstart docker: exit 1')
    expect(container.querySelector('[title^="down · docker"]')?.getAttribute('title')).toBe('down · docker')
  })

  it('give a long namespace room to shrink, and open its tip with it', () => {
    const long = 'lesson-reconciliation-sandbox-eu-central'
    const env = {
      context: 'kind-dev',
      namespace: long,
      holder: 'DEMO-099',
      worktree: '',
      since: NOW - 3000,
      stale: 'planner ended',
    }
    const { container } = render(<PowerWidget b={board(power(true, dockerUp, kindUp), { devkubes: [env] })} />)
    const row = container.querySelector(`[title^="${long}"]`)
    expect(row?.getAttribute('title')).toBe(`${long} · stale · held by DEMO-099 · planner ended`)
    expect(screen.getByText(long).className).toContain('truncate')
  })
})

describe('Docker auto toggles', () => {
  // The auto buttons in row order: docker's, then kind's.
  const autos = () =>
    screen.getAllByText('auto').map(a => {
      const btn = a.closest('button')
      if (!btn) throw new Error('auto outside a button')
      return btn
    })

  it('are one per unit, each lit by its own switch and turning only it', async () => {
    render(<Both b={board(each([dockerUp, true], [kindUp, false]))} />)
    const [docker, kind] = autos()
    expect(docker.className).toContain('t-accent')
    expect(kind.className).not.toContain('t-accent')
    expect(screen.queryByText('on')).toBeNull()
    fireEvent.click(docker)
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('power', { action: 'off', feature: 'docker' }))
    fireEvent.click(kind)
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('power', { action: 'on', feature: 'kind' }))
  })

  it('sit on the wide rows too', async () => {
    render(<PowerWidget b={board(each([dockerUp, false], [kindUp, true]))} />)
    const [docker, kind] = autos()
    expect(kind.className).toContain('t-accent')
    fireEvent.click(docker)
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('power', { action: 'on', feature: 'docker' }))
  })

  it('are inert on an unmanaged unit, naming what to set', () => {
    render(<Both b={board(each([unit({ name: 'docker', managed: false }), false], [kindUp, true]))} />)
    const [docker, kind] = autos()
    expect(docker.getAttribute('aria-disabled')).toBe('true')
    expect(docker.getAttribute('title')).toContain('Set docker.start')
    expect(kind.getAttribute('aria-disabled')).toBeNull()
  })

  it('are inert before the first reading, saying so', () => {
    render(<Both b={board(undefined)} />)
    for (const btn of autos()) {
      expect(btn.getAttribute('aria-disabled')).toBe('true')
      expect(btn.getAttribute('title')).toBe('No reading yet')
    }
  })
})

describe('Docker start and stop buttons', () => {
  it('confirm a kind stop by the cluster, and a docker stop by saying kind stops first', () => {
    const stopTitles = (kind: PowerUnit, button: string) => {
      render(<Both b={board(power(false, dockerUp, kind))} />)
      fireEvent.click(screen.getByTitle(button))
      const armed = screen.getByRole('button', { name: /^Confirm: / }).getAttribute('aria-label')
      cleanup()
      return armed
    }
    expect(stopTitles(kindUp, 'Stop kind')).toBe('Confirm: Stop kind-dev? Held devkubes lose their cluster.')
    expect(stopTitles(kindUp, 'Stop docker')).toBe(
      'Confirm: Stop docker? Its running containers stop with it, and kind-dev stops first.',
    )
    expect(stopTitles(kindDown, 'Stop docker')).toBe('Confirm: Stop docker? Its running containers stop with it.')
  })

  it('show only while their own auto is off, and send the tap', async () => {
    const { rerender } = render(<Both b={board(power(false, dockerUp, kindDown))} />)
    fireEvent.click(screen.getByTitle('Start kind'))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('power', { action: 'start', feature: 'kind' }))

    const stop = screen.getByTitle('Stop docker')
    fireEvent.click(stop)
    expect(runMock).toHaveBeenCalledTimes(1)
    fireEvent.click(screen.getByTitle(/^Stop docker\?/))
    await waitFor(() => expect(runMock).toHaveBeenCalledWith('power', { action: 'stop', feature: 'docker' }))

    rerender(<Both b={board(power(true, dockerUp, kindDown))} />)
    expect(screen.queryByTitle('Start kind')).toBeNull()
    expect(screen.queryByTitle('Stop docker')).toBeNull()

    rerender(<Both b={board(each([dockerUp, true], [kindDown, false]))} />)
    expect(screen.getByTitle('Start kind')).toBeTruthy()
    expect(screen.queryByTitle('Stop docker')).toBeNull()
  })

  it('are icon only', () => {
    render(<Both b={board(power(false, dockerUp, kindUp))} />)
    const stop = screen.getByTitle('Stop docker')
    expect(stop.textContent).toBe('')
  })
})

describe('Docker dev envs', () => {
  it('are child rows under a managed kind row, each with its anchor', () => {
    const { container } = render(<Both b={board(power(true, dockerUp, kindUp), { devkubes: DEVKUBES })} />)
    const child = container.querySelector('#' + devkubeAnchor('pictures'))
    expect(child).toBeTruthy()
    expect(container.querySelector('#' + devkubeAnchor('gate'))).toBeTruthy()
    expect(text(container)).not.toContain('Devkubes')
    expect(text(container).indexOf('needed by 2 devkubes')).toBeLessThan(text(container).indexOf('pictures'))
  })

  it('hang from a line at the kind icon, on the panel and the wide page', () => {
    const b = board(power(true, dockerUp, kindUp), { devkubes: DEVKUBES })
    const { container } = render(<Both b={b} />)
    expect(child(container, '#' + devkubeAnchor('pictures'))?.className).toContain('ml-4 pl-3 border-l border-line')
    const wide = render(<PowerWidget b={b} />).container
    expect(wide.querySelector('.ml-4.pl-3.border-l.border-line')).toBeTruthy()
  })

  it('strip the left padding of every child row, so their titles share one line', () => {
    const b = board(power(true, dockerUp, kindUp), { devkubes: DEVKUBES })
    expect(child(render(<Both b={b} />).container, '#' + devkubeAnchor('pictures'))?.className).toContain('*:pl-0!')
    const wide = render(<PowerWidget b={b} />).container
    const groups = [...wide.querySelectorAll('.border-l')]
    expect(groups.length).toBeGreaterThan(1)
    for (const g of groups) expect(g.className).toContain('*:pl-0!')
  })

  it('stay under an unmanaged kind row, and before any reading', () => {
    const unmanaged = power(false, unit({ name: 'docker', managed: false }), unit({ name: 'kind', managed: false }))
    const { container, rerender } = render(<Both b={board(unmanaged, { devkubes: DEVKUBES })} />)
    expect(container.querySelector('#' + devkubeAnchor('pictures'))).toBeTruthy()
    rerender(<Both b={board(undefined, { devkubes: DEVKUBES })} />)
    expect(container.querySelector('#' + devkubeAnchor('pictures'))).toBeTruthy()
  })

  it('show in the wide widget as rows after the kind row', () => {
    const { container } = render(<PowerWidget b={board(power(true, dockerUp, kindUp), { devkubes: DEVKUBES })} />)
    expect(text(container)).toContain('pictures')
    expect(text(container)).toContain('held by DEMO-101')
    expect(text(container)).toContain('free')
  })
})

const MIB = 1 << 20
const NAMESPACES: NamespaceRow[] = [
  { name: 'gate', pods: 3, not_ready: 0 },
  { name: 'monitoring', pods: 7, not_ready: 2 },
  { name: 'pictures', pods: 6, not_ready: 0 },
  { name: 'scratch', pods: 0, not_ready: 0 },
]
const usage = (over: Partial<DockerUsageView> = {}): DockerUsageView => ({
  up: true,
  at: NOW - 30,
  running: 4,
  stopped: 1,
  foreign: [
    { name: 'legacy-control-plane', image: 'kindest/node:v1.35.1', cluster: 'legacy', since: NOW - 14 * 86400 },
    { name: 'mock-redis', image: 'redis:7.4', since: NOW - 3 * 86400 },
  ],
  cpu: 4.1,
  mem: 545 * MIB,
  mem_limit: 12_605_000_000,
  kind_cpu: 4.1,
  kind_mem: 545 * MIB,
  kind_nodes: 2,
  namespaces: { state: 'up', rows: NAMESPACES },
  ...over,
})
const disk = (over: Partial<DockerDiskView> = {}): DockerDiskView => ({
  up: true,
  at: NOW - 720,
  rows: [
    { type: 'Images', size: 18_730_000_000, reclaimable: 15_200_000_000, percent: 80, active: 2, total: 35 },
    { type: 'Containers', size: 4_346_000, reclaimable: 233_500, percent: 5, active: 2, total: 3 },
    { type: 'Local Volumes', size: 17_920_000_000, reclaimable: 0, percent: 0, active: 2, total: 2 },
    { type: 'Build Cache', size: 15_830_000_000, reclaimable: 9_720_000_000, active: 0, total: 426 },
  ],
  ...over,
})
const full = (over: Partial<Board> = {}) =>
  board(power(true, dockerUp, kindUp), {
    devkubes: DEVKUBES,
    docker_usage: usage(),
    docker_disk: disk(),
    ...over,
  })

describe('Docker containers', () => {
  it('count the running and stopped ones, and name each running one patrol did not start', () => {
    const { container } = render(<Both b={full()} />)
    const text = container.textContent ?? ''
    expect(text).toContain('needed by DEMO-101, kind-dev · 4 running · 1 stopped')
    expect(text).toContain('mock-redis')
    expect(text).toContain('not started by patrol')
    expect(text).toContain('redis:7.4')
    expect(text).toContain('legacy-control-plane')
    expect(text).toContain('node of kind cluster legacy')
    expect(text).not.toContain('3 containers')
  })

  it('name a running container of a make run with its run and age, in the panel and the widget', () => {
    const own = [{ name: 'quirky_hopper', image: 'golang:1.26', run: 'copy-4821', since: NOW - 2 * 86400 }]
    const b = full({ docker_usage: usage({ own, foreign: undefined }) })
    const panel = render(<Both b={b} />).container.textContent
    expect(panel).toMatch(/quirky_hopper.*patrol make run copy-4821.*2d/)
    cleanup()
    const { container } = render(<PowerWidget b={b} />)
    fireEvent.click(screen.getByText(/All$/))
    expect(container.textContent).toMatch(/quirky_hopper.*patrol make run copy-4821.*2d/)
  })

  it('name no one while patrol started every running one', () => {
    const { container } = render(<Both b={full({ docker_usage: usage({ foreign: undefined }) })} />)
    expect(container.textContent).not.toContain('not started by patrol')
    expect(container.textContent).toContain('4 running · 1 stopped')
  })

  it('keep docker up while no task needs it', () => {
    const idle = unit({ name: 'docker', containers: 4 })
    const { container } = render(<Both b={board(power(true, idle, kindUp), { docker_usage: usage() })} />)
    expect(container.textContent).toContain('no need · kept by 4 containers · 1 stopped')
  })

  it('show a failed list as the docker row’s error, with no counts', () => {
    const { container } = render(
      <Both b={full({ docker_usage: usage({ running: 0, stopped: 0, foreign: undefined, error: 'bad ps' }) })} />,
    )
    expect(container.textContent).toContain('containers: bad ps')
    expect(container.textContent).not.toContain('0 running')
    expect(container.textContent).toContain('not read')
  })
})

describe('Docker CPU and memory', () => {
  it('show the total and the kind nodes’ share', () => {
    const { container } = render(<Both b={full()} />)
    const text = container.textContent ?? ''
    expect(text).toContain('CPU and memory')
    expect(text).toContain('CPU 4.1% · memory 545 MiB of 11.7 GiB')
    expect(text).toContain('kind nodes · CPU 4.1% · 545 MiB')
  })

  it('say no kind node runs, and leave the share out with kind unmanaged', () => {
    const none = usage({ kind_nodes: 0, kind_cpu: 0, kind_mem: 0 })
    const { container, rerender } = render(<Both b={full({ docker_usage: none })} />)
    expect(container.textContent).toContain('kind nodes · none running')

    const unmanaged = board(power(true, dockerUp, unit({ name: 'kind', managed: false, state: '' })), {
      docker_usage: usage(),
    })
    rerender(<Both b={unmanaged} />)
    expect(container.textContent).toContain('CPU 4.1%')
    expect(container.textContent).not.toContain('kind nodes')
  })

  it('show a failed read in place', () => {
    const { container } = render(<Both b={full({ docker_usage: usage({ use_error: 'stats: bad line' }) })} />)
    expect(container.textContent).toContain('stats: bad line')
    expect(container.textContent).not.toContain('CPU 4.1%')
  })
})

describe('Docker disk', () => {
  it('shows the use and what is reclaimable, per type', () => {
    const { container } = render(<Both b={full()} />)
    const text = container.textContent ?? ''
    expect(text).toContain('52.5 GB used · 24.9 GB reclaimable · 12m')
    expect(text).toContain('Images18.7 GB15.2 GB (80%)2/35 active')
    expect(text).toContain('Containers4.3 MB233.5 kB (5%)2/3 active')
    expect(text).toContain('Local volumes17.9 GB0 B (0%)2/2 active')
  })

  it('shows a build cache’s reclaimable space without a percent', () => {
    const { container } = render(<Both b={full()} />)
    const text = container.textContent ?? ''
    expect(text).toContain('Build cache15.8 GB9.7 GB0/426 active')
    expect(text).not.toContain('9.7 GB (')
  })

  it('shows a failed read in place with its age', () => {
    const failed = disk({ rows: undefined, error: 'docker system df: bad line', at: NOW - 900 })
    const { container } = render(<Both b={full({ docker_disk: failed })} />)
    const text = container.textContent ?? ''
    expect(text).toContain('failed · last read 15m')
    expect(text).toContain('docker system df: bad line')
    expect(text).not.toContain('used')
  })

  it('says there is no reading before the first run', () => {
    const { container } = render(<Both b={full({ docker_disk: undefined })} />)
    expect(container.textContent).toContain('no reading yet')
  })
})

describe('Docker namespaces', () => {
  it('count the non-system namespaces on the kind row', () => {
    const { container } = render(<Both b={full()} />)
    expect(container.textContent).toContain('needed by 2 devkubes · 4 namespaces')
  })

  it('give a dev env its pods, and each other namespace a row, a not-ready pod in the fail tone', () => {
    const rows = [...NAMESPACES.slice(0, 2), { name: 'pictures', pods: 5, not_ready: 1 }, NAMESPACES[3]]
    const { container } = render(<Both b={full({ docker_usage: usage({ namespaces: { state: 'up', rows } }) })} />)
    const pictures = container.querySelector('#' + devkubeAnchor('pictures'))
    expect(pictures?.textContent).toContain('held by DEMO-101')
    expect(screen.getByText('1 not ready').className).toContain('t-fail')

    const text = container.textContent ?? ''
    expect(text).toContain('held by DEMO-101 · 2h · 5 pods · 1 not ready')
    expect(text).toContain('· 3 pods')
    expect(text).not.toContain('pods3')
    expect(pictures?.textContent).toContain('5 pods · 1 not ready')
    expect(text).toContain('monitoring')
    expect(text).toContain('namespace · 7 pods · 2 not ready')
    expect(text).toContain('namespace · 0 pods')
    expect(text).not.toContain('kube-system')
    expect(container.textContent?.match(/pictures/g)).toHaveLength(1)
  })

  it('read as cluster down with kind down, and give a dev env no pods', () => {
    const down = usage({ namespaces: { state: 'down' } })
    const { container } = render(<Both b={full({ docker_usage: down })} />)
    const text = container.textContent ?? ''
    expect(text).toContain('namespaces: cluster down')
    expect(text).not.toContain('pods')
    expect(text).not.toContain('monitoring')
    expect(container.querySelector('#' + devkubeAnchor('pictures'))).toBeTruthy()
  })

  it('show a failed read on the kind row', () => {
    const failed = usage({ namespaces: { state: 'up', error: 'kubectl: refused' } })
    const { container } = render(<Both b={full({ docker_usage: failed })} />)
    expect(container.textContent).toContain('namespaces: kubectl: refused')
    expect(container.textContent).not.toContain('namespaces: cluster down')
    expect(container.textContent).not.toContain('pods')
  })

  it('say nothing of namespaces with kind unmanaged', () => {
    const kind = unit({ name: 'kind', managed: false, state: '' })
    const unmanaged = usage({ namespaces: { state: 'unmanaged' } })
    const { container } = render(<Both b={board(power(true, dockerUp, kind), { docker_usage: unmanaged })} />)
    expect(container.textContent).not.toContain('namespace')
  })
})

describe('Docker down', () => {
  it('reads as down with no number from the last reads', () => {
    const b = full({
      docker_usage: usage({
        up: false,
        running: 0,
        stopped: 0,
        foreign: undefined,
        cpu: 0,
        mem: 0,
        mem_limit: 0,
        kind_nodes: 0,
        namespaces: { state: 'down' },
      }),
      docker_disk: disk({ up: false, rows: undefined }),
    })
    const { container } = render(<Both b={b} />)
    const text = container.textContent ?? ''
    expect(text.match(/docker is down/g)).toHaveLength(2)
    expect(text).toContain('namespaces: cluster down')
    expect(text).not.toMatch(/\d+ running|CPU \d|\d GB|\d MiB/)
  })
})

describe('Power awake rows', () => {
  const caffeinate = {
    pid: 38802,
    process: 'caffeinate',
    name: 'caffeinate command-line tool',
    kinds: ['PreventUserIdleSystemSleep', 'PreventUserIdleDisplaySleep', 'PreventSystemSleep'],
    since: NOW - 9585,
  }
  const handoff = { pid: 421, process: 'sharingd', name: 'Handoff', kinds: ['PreventUserIdleSystemSleep'], since: 0 }
  const widget = (awake: Board['awake']) => {
    const { container } = render(<PowerWidget b={full({ awake })} />)
    fireEvent.click(screen.getByText(/All$/))
    return container.textContent ?? ''
  }

  it('give each holder a row with its process, kinds and age', () => {
    const t = widget({ at: NOW, holders: [caffeinate, handoff] })
    expect(t).toContain('caffeinate')
    expect(t).toContain('idle sleep · display sleep · system sleep · "caffeinate command-line tool"')
    expect(t).toContain('sharingd')
    expect(t).toContain('idle sleep · "Handoff"')
    expect(t).not.toContain('nothing keeps the Mac awake')
    expect(screen.getByTitle(/pid 38802 · PreventUserIdleSystemSleep, /)).toBeTruthy()
  })

  it('show on the folded card, above the docker row', () => {
    const { container } = render(<PowerWidget b={full({ awake: { at: NOW, holders: [caffeinate] } })} />)
    const t = container.textContent ?? ''
    expect(t).toContain('caffeinate')
    expect(t.indexOf('caffeinate')).toBeLessThan(t.indexOf('docker'))
  })

  it('say nothing keeps the Mac awake with no holder', () => {
    expect(widget({ at: NOW })).toContain('nothing keeps the Mac awake')
  })

  it('say there is no reading before the first run, and show a failed read', () => {
    expect(widget(undefined)).toContain('no reading yet')
    cleanup()
    expect(widget({ at: NOW, error: 'pmset: not found' })).toContain('failed · pmset: not found')
  })
})

describe('Docker panel', () => {
  it('has no prune button and no kube context reachability', () => {
    const { container } = render(<Both b={full()} />)
    expect(screen.queryByText(/prune/i)).toBeNull()
    expect(container.querySelector('[title*="rune" i]')).toBeNull()
    expect(container.textContent).not.toMatch(/reachab|kube context/i)
  })

  it('shows the same facts in the wide widget', () => {
    const { container } = render(<PowerWidget b={full()} />)
    fireEvent.click(screen.getByText(/All$/))
    const text = container.textContent ?? ''
    expect(text).toContain('4 running · 1 stopped')
    expect(text).toContain('4.1% · 545 MiB of 11.7 GiB · kind nodes 4.1%, 545 MiB')
    expect(text).toContain('52.5 GB used · 24.9 GB reclaimable')
    expect(text).toContain('not started by patrol · redis:7.4')
    expect(text).toContain('node of kind cluster legacy')
    expect(text).toContain('6 pods')
    expect(text).toContain('namespace · 7 pods · 2 not ready')
  })
})

describe('Machine load sparklines', () => {
  const machine = {
    samples: [
      { at: 1, host: true, tiers: [{ label: 'P', active: 0.5 }], ram_used: 8, ram_total: 16 },
      { at: 2, host: false },
      { at: 3, host: true, tiers: [{ label: 'P', active: 0.25 }], ram_used: 4, ram_total: 16 },
    ],
    now: [],
  }

  it('shows a cpu and memory row in the widget and the docker panel with samples', () => {
    const b = board(power(true, dockerUp, kindUp), { machine })
    const { container } = render(<PowerWidget b={b} />)
    expect(text(container)).toContain('cpu 25% · memory 25%')
    expect(container.querySelectorAll('svg[data-spark]')).toHaveLength(2)
    const panel = render(<PowerPanel b={b} name="docker" />)
    expect(panel.container.querySelectorAll('svg[data-spark]')).toHaveLength(2)
    expect(panel.container.querySelector('a[data-load]')?.getAttribute('href')).toContain('machine')
  })

  it('leaves the row out without samples', () => {
    const b = board(power(true, dockerUp, kindUp), { machine: { samples: [], now: [] } })
    const { container } = render(<PowerWidget b={b} />)
    expect(container.querySelector('svg[data-spark]')).toBeNull()
    expect(render(<PowerPanel b={b} name="docker" />).container.querySelector('[data-load]')).toBeNull()
  })
})
