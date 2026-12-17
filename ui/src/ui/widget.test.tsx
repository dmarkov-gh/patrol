import { render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import { Section } from './section'
import { WRow, Widget } from './widget'

beforeEach(() => {
  localStorage.clear()
  history.replaceState(null, '', '/?wide')
})
afterEach(() => history.replaceState(null, '', '/'))

describe('card head', () => {
  it('is the same on a Widget and an overview Section', () => {
    const { container } = render(
      <>
        <Widget title="Widget card" count={2} items={[]} />
        <Section id="s" title="Section card" count={2} overview>
          <p>body</p>
        </Section>
      </>,
    )
    const heads = [...container.querySelectorAll('header')]
    expect(heads).toHaveLength(2)
    expect(heads[1].className).toBe(heads[0].className)
    expect(heads[0].className).toContain('h-9')
    expect(heads[0].className).toContain('px-3')
    expect(heads[1].querySelector('h2')?.className).toBe(heads[0].querySelector('h2')?.className)
    expect(heads[1].querySelector('button, svg')).toBeNull()
  })
})

describe('Widget', () => {
  it('carries its id and the anchor flash ring', () => {
    const { container } = render(<Widget id="x" title="T" items={[]} />)
    const el = container.querySelector('section#x')
    expect(el).toBeTruthy()
    expect(el?.className).toContain('data-[flash]:ring-2')
  })

  it('plays the expand animation only as an expanded block', () => {
    const { container } = render(
      <>
        <Widget id="full" title="A" items={[]} mode="full" collapse={['x']} />
        <Widget id="compact" title="B" items={[]} collapse={['x']} />
        <Widget id="plain" title="C" items={[]} mode="full" />
      </>,
    )
    expect(container.querySelector('#full')?.className).toContain('animate-[expand_')
    expect(container.querySelector('#compact')?.className).not.toContain('animate-[expand_')
    expect(container.querySelector('#plain')?.className).not.toContain('animate-[expand_')
  })
})

describe('open icon and See all', () => {
  const rows = (n: number) => Array.from({ length: n }, (_, i) => <WRow key={i} title={'Row ' + i} />)

  it('draws the same icon at the right of a Widget and an overview Section head', () => {
    render(
      <>
        <Widget title="Widget card" items={[]} open={['tasks', 'deploys']} />
        <Section id="s" title="Section card" overview open={['issues', 'all']}>
          <p>body</p>
        </Section>
      </>,
    )
    expect(screen.getByLabelText('Open Widget card').getAttribute('href')).toBe('#/tasks/deploys')
    expect(screen.getByLabelText('Open Section card').getAttribute('href')).toBe('#/issues/all')
  })

  it('encodes a group name in the route', () => {
    render(<Widget title="To Do" items={[]} open={['tasks', 'group', 'To Do']} />)
    expect(screen.getByLabelText('Open To Do').getAttribute('href')).toBe('#/tasks/group/To%20Do')
  })

  it('draws no icon without a target, and no foot link unless seeAll is set', () => {
    render(<Widget title="Plain" items={rows(8)} />)
    expect(screen.queryByLabelText('Open Plain')).toBeNull()
    expect(screen.queryByText(/See all/)).toBeNull()
  })

  it('draws the See all foot link to the same page', () => {
    render(<Widget title="Board" items={rows(2)} open={['issues', 'board']} seeAll={['issues', 'board']} />)
    expect(screen.getByText('See all →').getAttribute('href')).toBe('#/issues/board')
  })

  it('shows every item in full mode, with no fold, icon or foot link, spanning the row', () => {
    const { container } = render(
      <Widget title="Card" items={rows(8)} open={['tasks', 'chats']} seeAll={['tasks', 'chats']} mode="full" />,
    )
    expect(container.querySelectorAll('div[class*="h-[34px]"]')).toHaveLength(8)
    expect(screen.queryByText(/· All/)).toBeNull()
    expect(screen.queryByLabelText('Open Card')).toBeNull()
    expect(screen.queryByText(/See all/)).toBeNull()
    expect(container.querySelector('section')?.className).toContain('[--span:12]')
  })

  it('folds the items past the cap in compact mode', () => {
    render(<Widget title="Card" items={rows(8)} />)
    expect(screen.getByText('+3 · All')).toBeTruthy()
  })
})

describe('WRow', () => {
  it('puts acts beside the link and keeps its id', () => {
    const { container } = render(<WRow id="row-1" to="#a" title="Title" acts={<button type="button">Act</button>} />)
    const link = container.querySelector('a')
    const act = container.querySelector('button')
    expect(link?.contains(act)).toBe(false)
    expect(container.querySelector('#row-1')?.contains(link)).toBe(true)
    expect(container.querySelector('#row-1')?.contains(act)).toBe(true)
  })
})
