import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { isGroom } from '../../lib/cards'
import {
  GroomBody,
  GroomChangeList,
  PlanBody,
  SpecBody,
  TextBlock,
  TextLinks,
  textAnchor,
  useItemDocs,
} from './item-texts'

import type { Plan } from '../../api/contract'
import type { DocVersion, GroomChange, PartSpec } from '../../api/tracker'

const docsMock = vi.hoisted(() => vi.fn<(id: number, kind: string) => Promise<DocVersion[]>>())
vi.mock('../../lib/api', async orig => ({
  ...(await orig<typeof import('../../lib/api')>()),
  getItemDocs: docsMock,
}))

beforeEach(() => {
  localStorage.clear()
  location.hash = '#/issues/issue/7'
})

afterEach(cleanup)

describe('GroomChangeList', () => {
  const changes: GroomChange[] = [
    { field: 'cause', op: 'changed', from: 'OLD-CAUSE', to: 'NEW-CAUSE' },
    { field: 'fix', op: 'added', key: 'b.go', to: 'do b' },
    { field: 'fix', op: 'changed', key: 'a.go', from: 'was a', to: 'now a' },
    { field: 'fix', op: 'removed', key: 'c.go', from: 'did c' },
    { field: 'done_when', op: 'added', to: 'it works' },
    { field: 'done_when', op: 'removed', from: 'it logs' },
  ]

  it('renders an added, removed and changed line for each field, a fix keyed by its path', () => {
    render(<GroomChangeList changes={changes} since={1} />)
    expect(screen.getByText('Changed since v1')).toBeTruthy()
    const items = screen.getAllByRole('listitem').map(li => li.textContent)
    expect(items).toEqual([
      '~Cause: OLD-CAUSE NEW-CAUSE',
      '+Fix b.go: do b',
      '~Fix a.go: was a now a',
      '−Fix c.go: did c',
      '+Done when: it works',
      '−Done when: it logs',
    ])
    expect(screen.getByText('OLD-CAUSE').tagName).toBe('S')
    expect(screen.getByText('b.go').tagName).toBe('CODE')
    expect(screen.getAllByRole('img', { name: 'added' })).toHaveLength(2)
  })

  it('draws nothing without changes', () => {
    const { container } = render(<GroomChangeList changes={[]} />)
    expect(container.firstChild).toBeNull()
  })
})

describe('GroomChangeList of a plan', () => {
  it('labels the files, tests and not-doing lines', () => {
    const changes: GroomChange[] = [
      { field: 'cause', op: 'changed', from: 'a.go:1', to: 'a.go:2' },
      { field: 'fix', op: 'added', key: 'b.go', to: 'edit b' },
      { field: 'fix', op: 'changed', key: 'a.go', from: 'old a', to: 'new a' },
      { field: 'fix', op: 'removed', key: 'c.go', from: 'edit c' },
      { field: 'tests', op: 'added', to: 'TestB: the fix' },
      { field: 'not_doing', op: 'removed', from: 'the rest' },
    ]
    render(<GroomChangeList changes={changes} since={1} />)
    expect(screen.getAllByRole('listitem').map(li => li.textContent)).toEqual([
      '~Cause: a.go:1 a.go:2',
      '+Fix b.go: edit b',
      '~Fix a.go: old a new a',
      '−Fix c.go: edit c',
      '+Tests: TestB: the fix',
      '−Not doing: the rest',
    ])
  })
})

describe('GroomBody', () => {
  it('says how each done-when line is checked, a stored string as it is', () => {
    const page = { text: 'It shows', by: 'page', route: '#/issues', state: 'armed', steps: 'press j', see: 'the row' }
    const stored: unknown = {
      cause: 'c',
      fix: [],
      done_when: [{ text: 'It holds', by: 'test', test: 'TestA' }, page, { text: 'It reads', by: 'code' }, 'It is old'],
      size: 'S',
    }
    if (!isGroom(stored)) throw new Error('no groom')
    render(<GroomBody groom={stored} />)
    const lines = screen.getAllByRole('listitem').map(li => li.textContent)
    expect(lines).toHaveLength(4)
    expect(lines[1]).toContain('press j')
    expect(lines[1]).toContain('the row')
    expect(lines[2]).toMatch(/^It reads.*code$/)
    expect(lines[3]).toBe('It is old')
    expect(screen.getByText('TestA').tagName).toBe('CODE')
    expect(screen.getByText('?state=armed#/issues').tagName).toBe('CODE')
  })
})

describe('SpecBody and PlanBody', () => {
  const spec: PartSpec = {
    name: 'retry',
    repo: 'core',
    branch: 'K-1',
    title: 'retry',
    items: ['Retry the poster'],
    done_when: ['It settles once'],
    size: 'S',
  }

  it('lists the spec items, the done-when lines and the test checks', () => {
    const { container, rerender } = render(<SpecBody spec={{ ...spec, test: ['POST /apps answers 201'] }} />)
    expect(container.textContent).toContain('Retry the poster')
    expect(screen.getByText('Done when')).toBeTruthy()
    expect(screen.getByText('It settles once')).toBeTruthy()
    expect(screen.getByText('Test')).toBeTruthy()
    expect(screen.getByText('POST /apps answers 201')).toBeTruthy()
    rerender(<SpecBody spec={spec} />)
    expect(screen.queryByText('Test')).toBeNull()
  })

  it('shows a plan’s cause, fix, tests and what it leaves out', () => {
    const plan: Plan = {
      cause: 'Why it breaks',
      files: [{ path: 'a.go', op: 'change', change: 'fix it' }],
      tests: [{ name: 'TestA', covers: 'the fix' }],
      not_doing: ['the rest'],
    }
    const { rerender } = render(<PlanBody plan={plan} />)
    expect(screen.getByText('Cause')).toBeTruthy()
    expect(screen.getByText('a.go').tagName).toBe('CODE')
    expect(screen.getByText('Tests')).toBeTruthy()
    expect(screen.getByText('TestA: the fix')).toBeTruthy()
    expect(screen.getByText('Not doing')).toBeTruthy()
    expect(screen.getByText('the rest')).toBeTruthy()
    rerender(<PlanBody plan={{ ...plan, tests: [], not_doing: [], no_tests: 'docs only' }} />)
    expect(screen.queryByText('Tests')).toBeNull()
    expect(screen.queryByText('Not doing')).toBeNull()
    expect(screen.getByText('No tests')).toBeTruthy()
  })
})

describe('TextBlock', () => {
  const block = (folded?: boolean) => (
    <ol>
      <TextBlock kind="groom" version={1} slot={<i />} label="Groom v1" at={0} folded={folded}>
        <p>THE-TEXT</p>
      </TextBlock>
    </ol>
  )

  it('carries the anchor of its text as its id', () => {
    const { container } = render(block())
    expect(container.querySelector('li')?.id).toBe(textAnchor('groom', 1))
    expect(textAnchor('filed')).toBe('text-filed')
    expect(textAnchor('result')).toBe('text-result')
  })

  it('tones the label of a posted or verdict text done and the others accent', () => {
    for (const kind of ['posted', 'verdict', 'description', 'summary'] as const)
      render(
        <ol>
          <TextBlock kind={kind} slot={<i />} label={'L-' + kind} at={0}>
            <p>x</p>
          </TextBlock>
        </ol>,
      )
    expect(screen.getByText('L-posted').className).toContain('text-done')
    expect(screen.getByText('L-verdict').className).toContain('text-done')
    expect(screen.getByText('L-description').className).toContain('text-accent')
    expect(screen.getByText('L-summary').className).toContain('text-accent')
    expect(textAnchor('posted')).toBe('text-posted')
    expect(textAnchor('summary', 2)).toBe('text-summary-v2')
  })

  it('shows its body without a toggle unless folded', () => {
    render(block())
    expect(screen.getByText('THE-TEXT')).toBeTruthy()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('opens a folded block with its toggle and folds it again after a remount', () => {
    const { unmount } = render(block(true))
    expect(screen.queryByText('THE-TEXT')).toBeNull()
    expect(screen.getByText('Groom v1')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Show Groom v1' }))
    expect(screen.getByText('THE-TEXT')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Hide Groom v1' }))
    expect(screen.queryByText('THE-TEXT')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Show Groom v1' }))
    unmount()
    render(block(true))
    expect(screen.queryByText('THE-TEXT')).toBeNull()
  })

  it('opens a folded block when the anchor names it', async () => {
    location.hash = '#/issues/issue/7#text-groom-v1'
    const { unmount } = render(block(true))
    await waitFor(() => expect(screen.getByText('THE-TEXT')).toBeTruthy())
    unmount()
    location.hash = '#/issues/issue/7'
    render(block(true))
    expect(screen.queryByText('THE-TEXT')).toBeNull()
  })
})

describe('TextLinks', () => {
  it('links each text to its anchor on the current route and draws none without links', () => {
    const { container, rerender } = render(
      <TextLinks
        links={[
          { label: 'Filed', anchor: 'text-filed' },
          { label: 'Groom v2', anchor: 'text-groom-v2' },
        ]}
      />,
    )
    const hrefs = Array.from(container.querySelectorAll('a')).map(a => [a.textContent, a.getAttribute('href')])
    expect(hrefs).toEqual([
      ['Filed', '#/issues/issue/7#text-filed'],
      ['Groom v2', '#/issues/issue/7#text-groom-v2'],
    ])
    rerender(<TextLinks links={[]} />)
    expect(container.firstChild).toBeNull()
  })
})

describe('useItemDocs', () => {
  function Probe({ rev }: { rev: string }) {
    const { docs, err } = useItemDocs(7, 'groom', rev)
    return <span>{err ?? docs?.map(d => d.version).join(',') ?? 'pending'}</span>
  }

  it('reads the versions again when the rev changes and fetches nothing for a blank rev', async () => {
    docsMock.mockReset()
    docsMock.mockResolvedValueOnce([{ version: 1, at: 1, actor: 'lead', body: {} }])
    docsMock.mockResolvedValueOnce([
      { version: 1, at: 1, actor: 'lead', body: {} },
      { version: 2, at: 2, actor: 'lead', body: {} },
    ])
    const { container, rerender } = render(<Probe rev="a" />)
    await waitFor(() => expect(screen.getByText('1')).toBeTruthy())
    rerender(<Probe rev="b" />)
    await waitFor(() => expect(screen.getByText('1,2')).toBeTruthy())
    expect(docsMock).toHaveBeenCalledTimes(2)
    rerender(<Probe rev="" />)
    expect(container.textContent).toBe('')
    expect(docsMock).toHaveBeenCalledTimes(2)
  })

  it('reports a failed fetch', async () => {
    docsMock.mockReset()
    docsMock.mockRejectedValue(new Error('boom'))
    render(<Probe rev="a" />)
    expect(await screen.findByText('boom')).toBeTruthy()
  })
})
