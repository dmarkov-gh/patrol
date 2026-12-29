import { cleanup, fireEvent, render, waitFor } from '@testing-library/react'
import { Box } from 'lucide-react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PageHead } from '../ui/page-head'
import { Section } from '../ui/section'
import { KeyHints } from './key-hints'
import { NavRow } from './nav-row'

const phone = vi.hoisted(() => ({ on: false }))
vi.mock('../lib/entry', async orig => ({
  ...(await orig<typeof import('../lib/entry')>()),
  fullPhone: () => phone.on,
}))

const restart = vi.fn()
const openPage = vi.fn()
const opened = vi.fn((e: Event) => e.preventDefault())
const followed = vi.fn((e: Event) => e.preventDefault())

const Page = ({ extra, capped }: { extra?: boolean; capped?: boolean }) => (
  <>
    <header>
      <nav>
        <a href="#/patrol">Patrol</a>
        <a href="#/issues">{capped && <kbd>2</kbd>}Issues</a>
      </nav>
    </header>
    <main>
      <PageHead
        title="Head"
        acts={[
          { label: 'Restart', button: <button onClick={restart}>Restart</button> },
          { label: 'Settings', href: '#/settings' },
          { label: 'Chat', anchor: <button aria-hidden="true">Chat</button> },
        ]}
      />
      {extra && (
        <Section id="k-new" title="Gadgets">
          new
        </Section>
      )}
      <Section
        id="k-garage"
        title="Garage"
        right={
          <a data-block-open href="#/garage">
            Open
          </a>
        }
      >
        rows
      </Section>
      <Section id="k-gears" title="Gears">
        rows
      </Section>
      <NavRow to={['rules']} icon={Box} label="Rules" note="18" />
      <textarea />
    </main>
    <KeyHints enabled openPage={openPage} />
  </>
)

const caps = () => [...document.querySelectorAll('kbd')].map(k => k.textContent).join(' ')
const hold = (target: Element = document.body) => fireEvent.keyDown(target, { key: 'Alt', altKey: true })
const press = (code: string, shiftKey = false) =>
  fireEvent.keyDown(document.body, { key: 'ß', code, altKey: true, shiftKey })
const head = (name: string) =>
  [...document.querySelectorAll<HTMLElement>('[data-block-head]')].find(h => h.textContent === name)

beforeEach(() => {
  phone.on = false
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 (Macintosh)')
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue(new DOMRect(10, 10, 20, 20))
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.clearAllMocks()
})

describe('KeyHints', () => {
  it('keeps a keycap off the title of a flush head and off the icon of a row at the edge', () => {
    render(
      <>
        <main>
          <Section id="k-pins" title="Pins" fixed flush>
            rows
          </Section>
          <NavRow to={['rules']} icon={Box} label="Rules" note="18" />
        </main>
        <KeyHints enabled openPage={openPage} />
      </>,
    )
    hold()
    expect([...document.querySelectorAll('kbd')].map(k => k.style.left)).toEqual(['44px', '10px'])
  })

  it('marks tabs with digits and heads, rows and head buttons with unique letters', () => {
    render(<Page />)
    hold()
    // Garage, Gears, Rules, then Restart and More.
    expect(caps()).toBe('1 2 G E R S M')
  })

  it('gives no target Z, which ⌥z leaves to the header', () => {
    render(
      <>
        <main>
          <Section id="k-zoo" title="Zoo">
            rows
          </Section>
        </main>
        <KeyHints enabled openPage={openPage} />
      </>,
    )
    hold()
    expect(caps()).toBe('O')
  })

  it('draws no second digit on a tab that shows its own, which ⌥ still opens', () => {
    render(<Page capped />)
    hold()
    expect(caps()).toBe('2 1 G E R S M')
    press('Digit2')
    expect(openPage).toHaveBeenCalledWith(2)
  })

  const none = () => undefined
  it.each([
    ['off a Mac', () => vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 (X11)'), none],
    ['on a paired phone', () => (phone.on = true), none],
    ['in a text field', none, () => document.querySelector('textarea')?.focus()],
    ['under a dialog', none, () => document.querySelector('main')?.setAttribute('role', 'dialog')],
  ])('shows and does nothing %s', (_, device, page) => {
    device()
    render(<Page />)
    page()
    hold()
    press('Digit1')
    expect(caps()).toBe('')
    expect(openPage).not.toHaveBeenCalled()
  })

  it('acts by e.code on a tab, a block, its open link, a row and a hero button', async () => {
    render(<Page />)
    document.querySelector('[data-block-open]')?.addEventListener('click', opened)
    document.querySelector('[data-key-row]')?.addEventListener('click', followed)
    hold()
    press('Digit2')
    expect(openPage).toHaveBeenCalledWith(2)
    press('KeyG')
    expect(head('Garage')?.getAttribute('aria-expanded')).toBe('true')
    expect(document.activeElement).toBe(head('Garage'))
    press('KeyG', true)
    expect(opened).toHaveBeenCalledOnce()
    press('KeyR')
    expect(followed).toHaveBeenCalledOnce()
    press('KeyE', true)
    expect(head('Gears')?.getAttribute('aria-expanded')).toBe('true')
    press('KeyE', true)
    expect(head('Gears')?.getAttribute('aria-expanded')).toBe('true')
    press('KeyS')
    fireEvent.keyDown(document.body, { key: 'ß', code: 'KeyS', altKey: true, repeat: true })
    expect(restart).toHaveBeenCalledOnce()
    press('KeyM')
    await waitFor(() => expect(document.querySelector('[role="menu"]')).not.toBeNull())
  })

  it('follows a changed view, keeps its letters and goes on keyup and blur', async () => {
    const { rerender } = render(<Page />)
    hold()
    rerender(<Page extra />)
    await waitFor(() => expect(caps()).toBe('1 2 A G E R S M'))
    fireEvent.keyUp(document.body, { key: 'Alt' })
    expect(caps()).toBe('')
    hold()
    expect(caps()).not.toBe('')
    fireEvent.blur(window)
    expect(caps()).toBe('')
  })
})
