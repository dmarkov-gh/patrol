import { afterEach, describe, expect, it, vi } from 'vitest'

import { installReducedMotion } from './motion'

const add = <K extends 'meta' | 'style'>(tag: K, set: (el: HTMLElementTagNameMap[K]) => void) => {
  const el = document.createElement(tag)
  set(el)
  document.head.appendChild(el)
  return el
}

const sheet = () =>
  add('style', s => {
    s.textContent =
      '@media (prefers-reduced-motion: reduce) { a { color: red } }' +
      '@media screen { @media (prefers-reduced-motion: no-preference) { a { color: blue } } }' +
      '@media (prefers-reduced-motion) { a { color: green } }'
  })

const queries = (rules?: CSSRuleList): string[] =>
  Array.from(rules ?? []).flatMap(r => (r instanceof CSSMediaRule ? [r.media.mediaText, ...queries(r.cssRules)] : []))

const media = (s: HTMLStyleElement) => queries(s.sheet?.cssRules).filter(q => q !== 'screen')

const stub = () => vi.stubGlobal('matchMedia', (q: string) => Object.create({ matches: q === '(other)' }))

describe('reduced motion on a preview page', () => {
  afterEach(() => {
    document.head.innerHTML = ''
    history.replaceState(null, '', '/')
    vi.unstubAllGlobals()
  })

  it('leaves the page as it is without the fixture meta', () => {
    stub()
    history.replaceState(null, '', '/patrol?motion=reduce')
    const s = sheet()

    installReducedMotion()

    expect(matchMedia('(prefers-reduced-motion)').matches).toBe(false)
    expect(media(s)).toEqual([
      '(prefers-reduced-motion: reduce)',
      '(prefers-reduced-motion: no-preference)',
      '(prefers-reduced-motion)',
    ])
  })

  it('answers as reduced with ?motion=reduce, in scripts and in style sheets', async () => {
    stub()
    add('meta', m => (m.name = 'patrol-fixture'))
    history.replaceState(null, '', '/patrol?motion=reduce')
    const before = sheet()

    installReducedMotion()
    const after = sheet()

    expect(matchMedia('(prefers-reduced-motion)').matches).toBe(true)
    expect(matchMedia('(prefers-reduced-motion: no-preference)').matches).toBe(false)
    expect(matchMedia('(other)').matches).toBe(true)
    const reduced = ['(min-width: 0px)', '(max-width: 0px)', '(min-width: 0px)']
    expect(media(before)).toEqual(reduced)
    await vi.waitFor(() => expect(media(after)).toEqual(reduced))
  })
})
