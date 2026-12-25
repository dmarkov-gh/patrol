import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { setTeam } from '../lib/roster'
import { AgentLabel, AgentList, AgentSelect, agentText } from './agent-select'
import { Menu } from './menu'

import type { FeatureRow } from '../api/web'
import type { Board } from '../lib/types'

let board: Board
vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  const b = () => board
  return { ...real, useBoard: b, useLoadedBoard: b }
})

const feature = (name: string, lead: string): FeatureRow => ({ name, live: true, ready: true, lead })
const ISSUES = feature('issues', 'steward')

beforeEach(() => {
  setTeam([
    {
      id: 'd',
      title: 'D',
      what: '',
      members: [
        {
          role: 'steward',
          kind: 'steward',
          nick: 'Stewnick',
          title: 'Steward',
          what: '',
          roles: ['leader', 'area', 'step'],
        },
        { role: 'coder', kind: 'coder', nick: 'Codenick', title: 'Coder', what: '', roles: ['step'] },
      ],
    },
  ])
  board = testBoard({ features: [ISSUES] })
})

afterEach(cleanup)

describe('AgentLabel', () => {
  it('shows the nick and the id, no roles', () => {
    const { container } = render(<AgentLabel agent="steward" id />)
    expect(container.querySelector('svg')).toBeTruthy()
    expect(screen.getByText('steward').className).toContain('text-faint')
    expect(container.textContent).toMatch(/Stewnick\s*steward$/)
    expect(container.textContent).not.toContain('leader')
  })

  it('shows the nick alone without the id flag', () => {
    const { container } = render(<AgentLabel agent="steward" />)
    expect(container.textContent).toMatch(/Stewnick$/)
    expect(container.textContent).not.toContain('steward')
  })

  it('draws the bare id of an agent outside the roster', () => {
    const { container } = render(<AgentLabel agent="gone" id />)
    expect(container.textContent).toMatch(/gone$/)
    expect(container.querySelectorAll('span.text-faint')).toHaveLength(0)
  })
})

describe('agentText', () => {
  it('holds the id, nick, roles and feature names', () => {
    const t = agentText('steward', [ISSUES])
    for (const w of ['steward', 'Stewnick', 'leader', 'issues']) expect(t).toContain(w)
  })

  it('holds only id, nick and roles for an agent in no feature', () => {
    expect(agentText('coder', [ISSUES])).toBe('coder Codenick step')
  })
})

function Single() {
  const [picked, setPicked] = useState<string[]>([])
  const flip = (x: string) => setPicked(p => (p.includes(x) ? p.filter(y => y !== x) : [...p, x]))
  return <AgentSelect items={['steward', 'coder']} picked={picked} onPick={flip} placeholder="Pick agent" single />
}

describe('AgentSelect', () => {
  it.each(['stewn', 'steward', 'leader', 'issue'])('keeps Stewnick for %s', word => {
    render(<AgentSelect items={['steward', 'coder']} picked={[]} onPick={() => undefined} placeholder="Pick agent" />)
    const input = screen.getByLabelText('Pick agent')
    fireEvent.focus(input)
    fireEvent.change(input, { target: { value: word } })
    const options = screen.getAllByRole('option')
    expect(options).toHaveLength(1)
    expect(options[0].textContent).toMatch(/Stewnick\s*steward$/)
  })

  it('drops Stewnick for an unrelated word', () => {
    render(<AgentSelect items={['steward', 'coder']} picked={[]} onPick={() => undefined} placeholder="Pick agent" />)
    const input = screen.getByLabelText('Pick agent')
    fireEvent.focus(input)
    fireEvent.change(input, { target: { value: 'zzz' } })
    expect(screen.queryAllByRole('option')).toHaveLength(0)
  })

  it('replaces the pick in single mode and clears it on a repeat', () => {
    render(<Single />)
    fireEvent.focus(screen.getByLabelText('Pick agent'))
    fireEvent.click(screen.getByText('Stewnick'))
    expect(screen.getByLabelText('Remove steward')).toBeTruthy()
    fireEvent.focus(screen.getByLabelText('Pick agent'))
    fireEvent.click(screen.getByText('Codenick'))
    expect(screen.queryByLabelText('Remove steward')).toBeNull()
    expect(screen.getByLabelText('Remove coder')).toBeTruthy()
    fireEvent.click(screen.getByLabelText('Remove coder'))
    expect(screen.queryByLabelText(/^Remove /)).toBeNull()
  })
})

describe('AgentList', () => {
  it('lists the all choice and nicks, narrows by a feature name and marks the chosen one', () => {
    const onPick = vi.fn()
    render(<AgentList items={['', 'steward', 'coder']} picked="coder" onPick={onPick} />)
    expect(screen.getByText('all')).toBeTruthy()
    expect(screen.getByText('Stewnick')).toBeTruthy()
    expect(screen.getByRole('menuitemradio', { name: /Codenick/ }).getAttribute('aria-checked')).toBe('true')

    fireEvent.change(screen.getByLabelText('Search agents'), { target: { value: 'issue' } })
    expect(screen.queryByText('Codenick')).toBeNull()
    fireEvent.click(screen.getByText('Stewnick'))
    expect(onPick).toHaveBeenCalledWith('steward')
  })

  it('in a menu picks the first match on Enter and walks the rows with the arrows', async () => {
    const onPick = vi.fn()
    render(
      <Menu
        title="Agent"
        items={[]}
        panel={() => <AgentList items={['', 'steward', 'coder']} picked="" onPick={onPick} />}
      />,
    )
    fireEvent.keyDown(screen.getByRole('button', { name: 'Agent' }), { key: 'Enter' })
    const search = await screen.findByLabelText('Search agents')
    await waitFor(() => expect(document.activeElement).toBe(search))
    fireEvent.keyDown(search, { key: 'Enter' })
    expect(onPick).not.toHaveBeenCalled()

    fireEvent.keyDown(search, { key: 'ArrowDown' })
    const all = screen.getByRole('menuitemradio', { name: 'all' })
    expect(document.activeElement).toBe(all)
    fireEvent.keyDown(all, { key: 'ArrowUp' })
    expect(document.activeElement).toBe(search)

    fireEvent.change(search, { target: { value: 'coden' } })
    fireEvent.keyDown(search, { key: 'Enter' })
    expect(onPick.mock.calls).toEqual([['coder']])
  })
})
