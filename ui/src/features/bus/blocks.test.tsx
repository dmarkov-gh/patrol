import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { dropLocks, PanelContext } from '../../sdk'
import { Blocks, QuestionAnswer } from './blocks'

import type { BusBlocks, QuestionBlock } from '../../sdk'

afterEach(cleanup)
afterEach(() => dropLocks(''))
afterEach(() => localStorage.clear())

const NOW = Math.floor(Date.now() / 1000)

const full: BusBlocks = {
  text: { markdown: 'Pruned **five** worktrees' },
  question: {
    text: 'Tag now?',
    options: [
      { key: 'now', label: 'Tag now' },
      { key: 'wait', label: 'Wait' },
    ],
  },
  refs: [
    { kind: 'item', id: '1387' },
    { kind: 'task', id: 'DEMO-101' },
    { kind: 'mr', id: '12' },
  ],
  facts: { pruned: '5', kept: '1' },
  commands: [{ command: 'scripts/patrol worktree prune', dir: '/repo' }],
  meta: { at: NOW - 3420, model: 'opus', tokens: 41000, minutes: 12, branch: 'steward-i1387' },
}

describe('Blocks', () => {
  it('draws text as markdown', () => {
    render(<Blocks blocks={{ text: { markdown: 'Pruned **five** worktrees' } }} />)
    expect(screen.getByText('five').tagName).toBe('STRONG')
  })

  it('draws a question as its text and option labels', () => {
    render(<Blocks blocks={{ question: full.question }} />)
    expect(screen.getByText('Tag now?')).toBeTruthy()
    expect(screen.getByText('Wait')).toBeTruthy()
  })

  it('draws refs as links to their records and an MR as text', () => {
    render(<Blocks blocks={{ refs: full.refs }} />)
    expect(screen.getByRole('link', { name: '#1387' }).getAttribute('href')).toContain('item/1387')
    expect(screen.getByRole('link', { name: /DEMO-101/ }).getAttribute('href')).toContain('DEMO-101')
    expect(screen.getByText('!12')).toBeTruthy()
  })

  it('leaves file refs to the row’s attachment list', () => {
    const { container } = render(<Blocks blocks={{ refs: [{ kind: 'file', id: '1-a.png', name: 'a.png' }] }} />)
    expect(container.textContent).toBe('')
  })

  it('draws facts as a key/value list', () => {
    const { container } = render(<Blocks blocks={{ facts: full.facts }} />)
    expect(container.querySelector('dl')?.textContent).toBe('pruned5kept1')
    expect(screen.getByText('pruned').tagName).toBe('DT')
  })

  it('draws a command with its dir and a copy button', () => {
    render(<Blocks blocks={{ commands: full.commands }} />)
    expect(screen.getByText('cd /repo && scripts/patrol worktree prune')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Copy command' })).toBeTruthy()
  })

  const fenced = 'cd /repo\nscripts/patrol cmux get tree'

  const fencedCases: [string, BusBlocks][] = [
    ['text', { text: { markdown: 'Run it:\n\n```\n' + fenced + '\n```\n\nthen answer done.' } }],
    [
      'a list item',
      { text: { markdown: '- run it:\n\n  ```\n  ' + fenced.replace('\n', '\n  ') + '\n  ```\n- done' } },
    ],
    ['a question', { question: { text: 'Run it?\n\n```sh\n' + fenced + '\n```' } }],
  ]

  it.each(fencedCases)(
    'draws a fenced command in %s as a block whose Copy writes it, cd included',
    async (_, blocks) => {
      const write = vi.fn((_: string) => Promise.resolve())
      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: write } })
      const { container } = render(<Blocks blocks={blocks} />)
      expect(container.querySelector('.md-code pre')?.textContent?.trim()).toBe(fenced)
      fireEvent.click(screen.getByRole('button', { name: 'Copy' }))
      await waitFor(() => expect(write).toHaveBeenCalledWith(fenced))
    },
  )

  it('draws meta as a one-line footer: lead, age, model, tokens, minutes and branch', () => {
    const { container } = render(<Blocks rest lead="message" blocks={{ meta: full.meta }} />)
    expect(container.textContent).toBe('message · 57m · opus · 41k · 12m · steward-i1387')
    expect(container.querySelector('.whitespace-nowrap')).toBeTruthy()
    expect(container.querySelector('.truncate')?.textContent).toContain('steward-i1387')
  })

  it('leaves the time out of the footer when the row head shows it', () => {
    const { container } = render(<Blocks time={false} lead="message" blocks={{ meta: full.meta }} />)
    expect(container.textContent).toBe('message · opus · 41k · 12m · steward-i1387')
  })

  it('shows the files as one +N files chip with every file in its popover', async () => {
    const files = ['app/a.go', 'app/b.go', 'app/c.go', 'app/d.go', 'ui/e.tsx', 'ui/f.tsx']
    render(<Blocks blocks={{ meta: { files } }} />)
    const more = screen.getByRole('button', { name: '+6 files' })
    act(() => more.focus())
    const card = await screen.findByRole('tooltip')
    for (const f of files) expect(card.textContent).toContain(f)
  })

  it('leaves the text and the question to the row with rest', () => {
    render(<Blocks rest blocks={full} />)
    expect(screen.queryByText('Tag now?')).toBeNull()
    expect(screen.queryByText('five')).toBeNull()
    expect(screen.getByText('pruned')).toBeTruthy()
  })

  it('shows the fallback for a body with no blocks', () => {
    render(<Blocks blocks={{}} fallback="plain body" />)
    expect(screen.getByText('plain body')).toBeTruthy()
  })
})

describe('QuestionAnswer', () => {
  const reply: QuestionBlock = {
    text: 'Why?',
    options: [
      { key: 'ok', label: 'Fine' },
      { key: 'say', label: 'Say why', action: 'reply' },
    ],
  }

  it('sends the key of a plain option', async () => {
    const send = vi.fn(() => Promise.resolve(true))
    render(<QuestionAnswer question={reply} send={send} />)
    fireEvent.click(screen.getByRole('button', { name: 'Fine' }))
    await waitFor(() => expect(send).toHaveBeenCalledWith('ok', ''))
  })

  it('keeps a reply option inert until text is typed', async () => {
    const send = vi.fn(() => Promise.resolve(true))
    render(<QuestionAnswer question={reply} send={send} />)
    const say = screen.getByRole('button', { name: /^Say why/ })
    expect(say.getAttribute('aria-disabled')).toBe('true')
    fireEvent.click(say)
    expect(send).not.toHaveBeenCalled()
    fireEvent.change(screen.getByLabelText('Answer'), { target: { value: 'because' } })
    expect(say.getAttribute('aria-disabled')).toBeNull()
    fireEvent.click(say)
    await waitFor(() => expect(send).toHaveBeenCalledWith('say', 'because'))
  })

  it('keeps Send of a free question inert until text is typed', async () => {
    const send = vi.fn(() => Promise.resolve(true))
    render(<QuestionAnswer question={{ text: 'Anything?', free: true }} send={send} />)
    const btn = screen.getByRole('button', { name: /^Send/ })
    expect(btn.getAttribute('aria-disabled')).toBe('true')
    fireEvent.click(btn)
    expect(send).not.toHaveBeenCalled()
    fireEvent.change(screen.getByLabelText('Answer'), { target: { value: 'yes' } })
    fireEvent.click(btn)
    await waitFor(() => expect(send).toHaveBeenCalledWith('', 'yes'))
  })

  it('keeps the own answer over a remount and clears it once sent', async () => {
    const send = vi.fn(() => Promise.resolve(true))
    const open = () => render(<QuestionAnswer ask={4} question={{ text: 'Anything?', free: true }} send={send} />)
    const field = () => screen.getByLabelText<HTMLInputElement>('Answer')
    open()
    fireEvent.change(field(), { target: { value: 'half' } })
    cleanup()
    open()
    expect(field().value).toBe('half')
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /^Send/ }))
    })
    cleanup()
    dropLocks('')
    open()
    expect(field().value).toBe('')
  })

  it('draws no text field for a question of plain options', () => {
    render(<QuestionAnswer question={{ text: 'Go?', options: [{ key: 'a', label: 'Go' }] }} send={vi.fn()} />)
    expect(screen.queryByLabelText('Answer')).toBeNull()
  })

  it.each([
    ['holds after ok', true, 'true'],
    ['frees on a failure', false, null],
  ])('%s with the text kept', async (_, ok, disabled) => {
    const send = vi.fn(() => Promise.resolve(ok))
    render(<QuestionAnswer ask={3} question={{ ...reply, free: true }} send={send} />)
    const input = screen.getByLabelText<HTMLInputElement>('Answer')
    fireEvent.change(input, { target: { value: 'because' } })
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Fine' }))
    })
    expect(input.value).toBe('because')
    expect(input.readOnly).toBe(ok)
    for (const b of screen.getAllByRole('button')) expect(b.getAttribute('aria-disabled')).toBe(disabled)
  })

  it.each([
    ['part', 'drop', 2],
    ['part', 'land', 2],
    ['issue', 'drop', 2],
    ['issue', 'land', 1],
    ['review', 'drop', 1],
  ])('sends a %s %s option on press %i', async (kind, action, presses) => {
    const send = vi.fn(() => Promise.resolve(true))
    render(
      <QuestionAnswer
        kind={kind}
        question={{ text: 'Go?', options: [{ key: 'a', label: 'Go', action }] }}
        send={send}
      />,
    )
    for (let n = 1; n <= presses; n++) {
      expect(send).not.toHaveBeenCalled()
      await act(async () => {
        fireEvent.click(screen.getByRole('button'))
      })
    }
    expect(send).toHaveBeenCalledWith('a', '')
  })

  it.each([
    ['Bridge', false, undefined, 1],
    ['the panel', true, undefined, 0],
    ['a menu in Bridge', false, 'menu', 0],
  ])('passes its keys to the page in Bridge only: %s', (_, panel, role, reached) => {
    const onKey = vi.fn()
    render(
      <PanelContext value={panel}>
        <div role={role} onKeyDown={onKey}>
          <QuestionAnswer question={reply} send={vi.fn()} />
        </div>
      </PanelContext>,
    )
    fireEvent.keyDown(screen.getByRole('button', { name: 'Fine' }), { key: 'ArrowRight', code: 'ArrowRight' })
    expect(onKey).toHaveBeenCalledTimes(reached)
  })

  it('makes every control inert while locked', () => {
    render(<QuestionAnswer question={reply} send={vi.fn()} locked="chat is open" />)
    expect(screen.getByRole('button', { name: /^Fine/ }).getAttribute('aria-disabled')).toBe('true')
  })
})
