import { cleanup, render } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { Md } from './chat'

const TEMPLATE = String.fromCharCode(0x2063)
const LEAD = String.fromCharCode(0x2064)

afterEach(cleanup)

describe('Md template phrases', () => {
  const text =
    `${LEAD}This change needs your decision.${LEAD}\n\n` +
    `${TEMPLATE}The last step reports:${TEMPLATE}\n\n` +
    '## Agent heading\n\n- first\n- second\n\n```sh\nmake check\n```\n\n' +
    `${TEMPLATE}Commit:${TEMPLATE} the subject`

  it('draws the opening sentence and a label as headings of two levels', () => {
    const { container } = render(<Md breaks>{text}</Md>)
    const lead = container.querySelector('h2.md-template.md-lead')
    const label = container.querySelector('h3.md-template.md-label')
    expect(lead?.textContent).toBe('This change needs your decision.')
    expect(label?.textContent).toBe('The last step reports:')
  })

  it('draws a phrase inside a line as a span', () => {
    const { container } = render(<Md breaks>{text}</Md>)
    const span = container.querySelector('span.md-template')
    expect(span?.textContent).toBe('Commit:')
    expect(span?.parentElement?.textContent).toBe('Commit: the subject')
  })

  it('leaves no mark in the page', () => {
    const { container } = render(<Md breaks>{text}</Md>)
    expect(container.textContent).not.toContain(TEMPLATE)
    expect(container.textContent).not.toContain(LEAD)
  })

  it('keeps the agent heading, list and fenced block as agent markdown', () => {
    const { container, getByRole } = render(<Md breaks>{text}</Md>)
    const agent = [...container.querySelectorAll('h2')].find(h => h.textContent === 'Agent heading')
    expect(agent?.classList.contains('md-template')).toBe(false)
    expect([...container.querySelectorAll('li')].map(li => li.textContent)).toEqual(['first', 'second'])
    expect(container.querySelector('pre')?.textContent).toContain('make check')
    expect(getByRole('button', { name: 'Copy' })).toBeTruthy()
  })

  it('gives a template heading no anchor id', () => {
    const { container } = render(<Md anchors>{`${LEAD}Opening.${LEAD}\n\n## Own rule`}</Md>)
    expect(container.querySelector('h2.md-lead')?.id).toBe('')
    expect(container.querySelector('h2:not(.md-lead)')?.id).not.toBe('')
  })
})

it('keeps the brackets of an IPv6 host in a link', () => {
  const url = 'http://[::1]:7363/patrol/?state=calm#/issues'
  const { getAllByRole } = render(<Md>{`[the row](${url}) and <${url}>`}</Md>)
  expect(getAllByRole('link').map(a => a.getAttribute('href'))).toEqual([url, url])
})

describe('Md message links', () => {
  it('draws a placed Q<id> as a RecordLink and leaves an unplaced one as text', () => {
    const { container, getByRole } = render(
      <Md messageHref={n => (n === 5 ? '#/issues/steward#message-5' : undefined)}>See Q5 and Q6.</Md>,
    )
    const link = getByRole('link', { name: 'Q5' })
    expect(link.getAttribute('href')).toBe('#/issues/steward#message-5')
    expect(link.className).toContain('font-mono')
    expect(link.closest('.z-10')?.className).toContain('relative')
    expect(container.querySelectorAll('a')).toHaveLength(1)
    expect(container.textContent).toBe('See Q5 and Q6.')
  })
})
