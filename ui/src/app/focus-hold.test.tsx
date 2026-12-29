import { fireEvent } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import { holdFocus } from './focus-hold'

// The observer runs first, then the frame it asks for.
const settled = () => new Promise(done => setTimeout(() => requestAnimationFrame(done)))

const at = (id: string) => document.querySelector<HTMLElement>('#' + id) ?? document.body
const draw = (html: string) => {
  document.body.innerHTML = html
  at('b').focus()
}
const remove = () => at('gone').remove()
const hide = () => (at('gone').hidden = true)

let release: () => void

beforeEach(() => {
  release = holdFocus()
})

afterEach(() => {
  release()
  document.body.innerHTML = ''
  location.hash = ''
})

const ROW = '<div data-desk><div data-page-block="list"><div data-record-row tabindex="-1" id="box">'
const BUTTON = '<button id="b">act</button>'

describe('holdFocus', () => {
  it.each([
    ['a button of a row', `${ROW}<span id="gone">${BUTTON}</span></div></div></div>`, remove],
    [
      'a hidden form',
      `<div data-desk><div data-desk-detail id="box"><form id="gone">${BUTTON}</form></div></div>`,
      hide,
    ],
    [
      'a button of a setting',
      `<div data-setting-group><div data-setting id="box"><span id="gone">${BUTTON}</span></div></div>`,
      remove,
    ],
    [
      'a form of a record block',
      `<div data-desk><div data-desk-detail id="box"><section data-page-block="record"><form id="gone">${BUTTON}</form></section></div></div>`,
      remove,
    ],
    ['a panel in a dialog', `<div role="dialog" id="box"><div id="gone">${BUTTON}</div></div>`, remove],
    ['a button of a block on a page', `<section data-block-root id="box"><p id="gone">${BUTTON}</p></section>`, remove],
  ])('passes the focus of %s to the box around it', async (_, html, take) => {
    draw(html + '<button id="other">other</button>')
    const own = at('box').getAttribute('tabindex')
    take()
    await settled()
    expect(document.activeElement).toBe(at('box'))
    expect(at('box').hasAttribute('data-focus-held')).toBe(true)
    at('other').focus()
    expect(at('box').hasAttribute('data-focus-held')).toBe(false)
    expect(at('box').getAttribute('tabindex')).toBe(own)
  })

  it('passes on the focus of a pressed button that took none', async () => {
    document.body.innerHTML = `${ROW}<span id="gone">${BUTTON}</span></div></div></div>`
    fireEvent.pointerDown(at('b'))
    remove()
    await settled()
    expect(document.activeElement).toBe(at('box'))
  })

  it('frames a block for the keys, not for a press', async () => {
    const html = `<section data-block-root id="box"><p id="gone">${BUTTON}</p></section>`
    draw(html)
    fireEvent.pointerDown(at('b'))
    remove()
    await settled()
    expect(document.activeElement).toBe(at('box'))
    expect(at('box').hasAttribute('data-framed')).toBe(false)

    draw(html)
    fireEvent.keyDown(at('b'), { key: 'Enter' })
    remove()
    await settled()
    expect(at('box').hasAttribute('data-framed')).toBe(true)
  })

  it('holds a focus that was there before it', async () => {
    release()
    draw(`${ROW}<span id="gone">${BUTTON}</span></div></div></div>`)
    release = holdFocus()
    remove()
    await settled()
    expect(document.activeElement).toBe(at('box'))
  })

  const BOXED = `<div data-record-row id="box"><p id="text">text</p><span id="gone">${BUTTON}</span></div>`
  it.each([
    ['a press past the controls', BOXED, () => fireEvent.pointerDown(at('text'))],
    ['a blur', BOXED, () => at('b').blur()],
  ])('moves no focus after %s', async (_, html, leave) => {
    draw(html)
    leave()
    await Promise.resolve()
    remove()
    await settled()
    expect(document.activeElement === document.body || document.activeElement === at('b')).toBe(true)
  })

  it('leaves alone a focus the page moved before the frame', async () => {
    draw(`<div data-record-row><span id="gone">${BUTTON}</span><button id="other">other</button></div>`)
    remove()
    at('other').focus()
    await settled()
    expect(document.activeElement).toBe(at('other'))
  })

  it('gives no focus to the box of a page left behind', async () => {
    draw(`<main><div data-sub-block="page"><section id="gone" data-block-root>${BUTTON}</section></div></main>`)
    location.hash = '#/other'
    remove()
    await settled()
    expect(document.activeElement).toBe(document.body)
  })
})
