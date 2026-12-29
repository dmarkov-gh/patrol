import { cleanup, createEvent, fireEvent, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { firstStop, pickDesk, stepDesk, useDeskKeys } from './desk-keys'

const run = vi.fn()

beforeEach(() => {
  run.mockClear()
  document.body.innerHTML = '<input><button>b</button><button data-desk-row="r">row</button>'
  renderHook(() =>
    useDeskKeys(
      ['KeyE', 'BracketLeft', 'Slash', 'Semicolon', 'Enter', 'ArrowUp', 'ArrowDown', 'Space'].map(code => ({
        code,
        run: () => run(code),
      })),
      true,
    ),
  )
})
afterEach(() => {
  cleanup()
  document.body.innerHTML = ''
})

function press(init: KeyboardEventInit, target: Element = document.body) {
  const e = createEvent.keyDown(target, init)
  fireEvent(target, e)
  return e.defaultPrevented
}
const at = (sel: string) => document.querySelector(sel) ?? document.body

describe('stepDesk', () => {
  // A header button, then a box of 100px showing 0..100 of 300px with a button at 250px.
  function record() {
    document.body.innerHTML =
      '<div id="d" tabindex="-1"><button id="head">h</button><div data-desk-body><button id="deep">b</button></div></div>'
    const box = at('[data-desk-body]')
    Object.defineProperties(box, { clientHeight: { value: 100 }, scrollHeight: { value: 300 } })
    box.getBoundingClientRect = () => new DOMRect(0, 0, 100, 100)
    at('#deep').getBoundingClientRect = () => new DOMRect(0, 250 - box.scrollTop, 100, 20)
    return { box, detail: document.querySelector<HTMLElement>('#d') ?? document.body }
  }

  it('scrolls the body before moving past it, both ways', () => {
    const { box, detail } = record()
    detail.focus()
    stepDesk(detail, 1)
    expect(document.activeElement?.id).toBe('head')
    for (let n = 0; n < 10 && document.activeElement?.id !== 'deep'; n++) stepDesk(detail, 1)
    expect([document.activeElement?.id, box.scrollTop]).toEqual(['deep', 200])
    for (let n = 0; n < 10 && document.activeElement?.id !== 'head'; n++) stepDesk(detail, -1)
    expect([document.activeElement?.id, box.scrollTop]).toEqual(['head', 0])
  })

  it('puts the caret of a field it enters on the arrow’s far edge', () => {
    document.body.innerHTML = '<div id="d"><button>b</button><textarea>typed</textarea><button>c</button></div>'
    const detail = document.querySelector<HTMLElement>('#d') ?? document.body
    const field = detail.querySelector('textarea')
    detail.querySelector('button')?.focus()
    stepDesk(detail, 1)
    expect(field?.selectionStart).toBe(5)
    stepDesk(detail, 1)
    stepDesk(detail, -1)
    expect(field?.selectionEnd).toBe(0)
  })

  // Two rows, the first with two controls, between a header with keys of its own and a loose button.
  function rows() {
    document.body.innerHTML =
      '<div id="d" tabindex="-1"><div data-desk-skip><button id="stop">s</button></div>' +
      '<div data-desk-body><div id="r1" data-record-row tabindex="-1"><button id="a">a</button><button id="b">b</button></div>' +
      '<div id="r2" data-record-row tabindex="-1"><button>c</button></div><button id="loose">l</button></div></div>'
    return document.querySelector<HTMLElement>('#d') ?? document.body
  }
  const walk = (detail: HTMLElement, d: 1 | -1, n: number) =>
    Array.from({ length: n }, () => {
      stepDesk(detail, d)
      return document.activeElement?.id
    })

  it('steps by rows and past what has keys of its own', () => {
    const detail = rows()
    expect(firstStop(detail)?.id).toBe('r1')
    detail.focus()
    expect(walk(detail, 1, 3)).toEqual(['r1', 'r2', 'loose'])
    expect(walk(detail, -1, 3)).toEqual(['r2', 'r1', 'r1'])
  })

  it('never enters at an aside control, which the arrows still reach', () => {
    document.body.innerHTML = '<div id="d"><button id="aside" data-desk-aside></button><button id="b">b</button></div>'
    const detail = document.querySelector<HTMLElement>('#d') ?? document.body
    expect(firstStop(detail)?.id).toBe('b')
    document.getElementById('b')?.focus()
    expect(walk(detail, -1, 1)).toEqual(['aside'])
  })

  it('walks the controls of a row once inside, then leaves it', () => {
    const detail = rows()
    document.querySelector<HTMLElement>('#a')?.focus()
    expect(walk(detail, 1, 2)).toEqual(['b', 'r2'])
    document.querySelector<HTMLElement>('#b')?.focus()
    expect(walk(detail, -1, 2)).toEqual(['a', 'r1'])
  })

  it('scrolls through a row taller than the body before it leaves', () => {
    const detail = rows()
    const box = at('[data-desk-body]')
    Object.defineProperties(box, { clientHeight: { value: 100 }, scrollHeight: { value: 320 } })
    box.getBoundingClientRect = () => new DOMRect(0, 0, 100, 100)
    at('#r1').getBoundingClientRect = () => new DOMRect(0, -box.scrollTop, 100, 300)
    at('#r2').getBoundingClientRect = () => new DOMRect(0, 300 - box.scrollTop, 100, 20)
    detail.focus()
    expect(walk(detail, 1, 1)).toEqual(['r1'])
    expect(new Set(walk(detail, 1, 5))).toEqual(new Set(['r1']))
    expect(box.scrollTop).toBe(200)
    for (let n = 0; n < 5 && document.activeElement?.id === 'r1'; n++) stepDesk(detail, 1)
    expect(document.activeElement?.id).toBe('r2')
  })

  it('scrolls a body that holds nothing to focus', () => {
    const { box, detail } = record()
    at('#deep').remove()
    at('#head').remove()
    detail.focus()
    stepDesk(detail, 1)
    expect(box.scrollTop).toBe(40)
    stepDesk(detail, -1)
    expect(box.scrollTop).toBe(0)
  })
})

describe('pickDesk', () => {
  // A top bar, three head buttons, two rows side by side, a row with two controls and a loose button under it.
  function record() {
    const place = (id: string, x: number, y: number, w: number, h = 20) =>
      ((document.getElementById(id) ?? document.body).getBoundingClientRect = () => new DOMRect(x, y, w, h))
    document.body.innerHTML =
      '<div id="d" tabindex="-1"><div data-desk-skip data-desk-tabs><button id="tab">t</button></div>' +
      '<div data-desk-skip><button id="anchor" aria-hidden="true"></button><button id="main">m</button><button id="ask">a</button><button id="more">…</button></div>' +
      '<div data-desk-body><div id="l" data-record-row tabindex="-1"></div><div id="r" data-record-row tabindex="-1"></div>' +
      '<div id="row" data-record-row tabindex="-1"><button id="a">a</button><button id="b">b</button></div>' +
      '<button id="low">l</button></div></div>'
    place('tab', 0, -30, 40)
    place('anchor', -10, 0, 0)
    place('main', 0, 0, 40)
    place('ask', 50, 0, 40)
    place('more', 100, 0, 40)
    place('l', 0, 40, 90)
    place('r', 110, 40, 90)
    place('row', 0, 120, 200)
    place('a', 20, 120, 30)
    place('b', 60, 120, 30)
    place('low', 0, 160, 40)
    return document.getElementById('d') ?? document.body
  }
  const from = (detail: HTMLElement, id: string, code: string) => {
    document.getElementById(id)?.focus()
    return pickDesk(detail, code) && document.activeElement?.id
  }

  it.each([
    ['l', 'ArrowRight', 'r'],
    ['r', 'ArrowLeft', 'l'],
    ['r', 'ArrowRight', false],
    ['l', 'ArrowLeft', false],
    ['r', 'ArrowDown', 'row'],
    ['row', 'ArrowDown', 'low'],
    ['row', 'ArrowRight', 'a'],
    ['row', 'ArrowLeft', false],
    ['a', 'ArrowRight', 'b'],
    ['b', 'ArrowRight', false],
    ['b', 'ArrowLeft', 'a'],
    ['a', 'ArrowLeft', 'row'],
    ['b', 'ArrowDown', 'low'],
    ['a', 'ArrowUp', 'l'],
    ['low', 'ArrowDown', false],
    ['l', 'ArrowUp', 'main'],
    ['main', 'ArrowRight', 'ask'],
    ['main', 'ArrowLeft', false],
    ['ask', 'ArrowRight', 'more'],
    ['more', 'ArrowRight', false],
    ['more', 'ArrowLeft', 'ask'],
    ['ask', 'ArrowDown', 'l'],
    ['main', 'ArrowUp', false],
  ])('goes from %s with %s to %s', (id, code, to) => {
    expect(from(record(), id, code)).toBe(to)
  })

  it('reaches the picked main action of a box with keys of its own', () => {
    const detail = record()
    document.getElementById('main')?.setAttribute('data-desk-main', '')
    expect(from(detail, 'l', 'ArrowUp')).toBe('main')
    expect(from(detail, 'main', 'ArrowDown')).toBe('l')
  })

  it('passes over a link below the edge of a clipped text', () => {
    document.body.innerHTML =
      '<div id="d" tabindex="-1"><div data-fold="clipped"><a id="seen" href="#a">a</a><a id="gone" href="#b">b</a></div>' +
      '<button id="all">Show all</button><button id="next">n</button></div>'
    for (const [sel, y, h] of [
      ['[data-fold]', 0, 100],
      ['#seen', 10, 20],
      ['#gone', 150, 20],
      ['#all', 110, 20],
      ['#next', 200, 20],
    ] as const)
      (document.querySelector<HTMLElement>(sel) ?? document.body).getBoundingClientRect = () => new DOMRect(0, y, 40, h)
    const detail = document.getElementById('d') ?? document.body
    expect(from(detail, 'all', 'ArrowDown')).toBe('next')
    expect(from(detail, 'all', 'ArrowUp')).toBe('seen')
  })

  it('walks the steps of a head’s track, never entering the record at one', () => {
    const detail = record()
    document
      .getElementById('main')
      ?.insertAdjacentHTML(
        'beforebegin',
        '<span data-track><span id="s1" role="button" tabindex="0"></span><span id="s2" role="button" tabindex="0"></span></span>',
      )
    for (const [id, x] of [
      ['s1', -60],
      ['s2', -30],
    ] as const)
      (document.getElementById(id) ?? document.body).getBoundingClientRect = () => new DOMRect(x, 0, 12, 20)
    expect(firstStop(detail)?.id).toBe('l')
    expect(from(detail, 's1', 'ArrowRight')).toBe('s2')
    expect(from(detail, 's2', 'ArrowRight')).toBe('main')
    expect(from(detail, 'main', 'ArrowLeft')).toBe('s2')
    expect(from(detail, 's2', 'ArrowDown')).toBe('l')
    document.getElementById('main')?.remove()
    document.getElementById('ask')?.remove()
    document.getElementById('more')?.remove()
    expect(from(detail, 'l', 'ArrowUp')).toBe('s2')
  })

  it('keeps → from a row out of the head', () => {
    const detail = record()
    const ask = document.getElementById('ask') ?? document.body
    ask.getBoundingClientRect = () => new DOMRect(300, 40, 40, 20)
    expect(from(detail, 'r', 'ArrowRight')).toBe(false)
  })

  it('takes → from a tall row to its own controls before a button of the bar under the body', () => {
    const detail = record()
    detail.insertAdjacentHTML('beforeend', '<button id="post">p</button>')
    const post = document.getElementById('post') ?? document.body
    post.getBoundingClientRect = () => new DOMRect(300, 200, 40, 20)
    const row = document.getElementById('row') ?? document.body
    row.getBoundingClientRect = () => new DOMRect(0, 120, 200, 300)
    expect(from(detail, 'row', 'ArrowRight')).toBe('a')
    for (const id of ['a', 'b']) document.getElementById(id)?.remove()
    expect(from(detail, 'row', 'ArrowRight')).toBe('post')
  })

  it('enters a record at its first stop with ↓ alone', () => {
    const detail = record()
    expect(from(detail, 'd', 'ArrowRight')).toBe(false)
    expect(from(detail, 'd', 'ArrowDown')).toBe('l')
  })
})

describe('useDeskKeys', () => {
  it('scrolls the desk before a bound key runs', () => {
    const order: string[] = []
    document.body.insertAdjacentHTML('beforeend', '<div data-desk></div>')
    at('[data-desk]').scrollIntoView = () => order.push('scroll')
    run.mockImplementationOnce(() => order.push('run'))
    press({ code: 'KeyQ' })
    press({ code: 'KeyE' })
    expect(order).toEqual(['scroll', 'run'])
    renderHook(() => useDeskKeys([{ code: 'KeyM', away: true, run: () => void order.push('away') }], true))
    press({ code: 'KeyM' })
    expect(order.slice(2)).toEqual(['away'])
  })

  it('leaves a framed block and a box the keys they own', () => {
    document.body.insertAdjacentHTML(
      'beforeend',
      '<div data-page-block="list" tabindex="-1"><button id="in">b</button></div><div data-own-keys="KeyE"><i></i></div>',
    )
    const list = document.querySelector<HTMLElement>('[data-page-block]') ?? document.body
    list.focus()
    expect(press({ code: 'Enter' }, list)).toBe(false)
    expect(press({ code: 'ArrowDown' }, list)).toBe(false)
    expect(press({ code: 'KeyE' }, list)).toBe(true)
    document.querySelector<HTMLElement>('#in')?.focus()
    expect(press({ code: 'ArrowDown' }, at('#in'))).toBe(true)
    expect(press({ code: 'KeyE' }, at('i'))).toBe(false)
    expect(press({ code: 'Slash' }, at('i'))).toBe(true)
  })

  it('leaves Esc to the open card of a track’s step', () => {
    renderHook(() => useDeskKeys([{ code: 'Escape', run: () => run('Escape') }], true))
    document.body.insertAdjacentHTML(
      'beforeend',
      '<span data-track><span aria-describedby="card"><span role="button" tabindex="0"></span></span></span>',
    )
    expect(press({ code: 'Escape' }, at('[role="button"]'))).toBe(false)
    at('[aria-describedby]').removeAttribute('aria-describedby')
    expect(press({ code: 'Escape' }, at('[role="button"]'))).toBe(true)
    expect(run.mock.calls).toEqual([['Escape']])
  })

  it.each([
    ['e', 'KeyE'],
    ['у', 'KeyE'],
    ['[', 'BracketLeft'],
    ['х', 'BracketLeft'],
    ['/', 'Slash'],
    ['.', 'Slash'],
    [';', 'Semicolon'],
    ['ж', 'Semicolon'],
  ])('runs %s by its code %s', (key, code) => {
    expect(press({ key, code })).toBe(true)
    expect(run.mock.calls).toEqual([[code]])
  })

  it.each([{ metaKey: true }, { ctrlKey: true }, { altKey: true }, { shiftKey: true }])('leaves %o to others', mod => {
    expect(press({ code: 'KeyE', ...mod })).toBe(false)
    expect(run).not.toHaveBeenCalled()
  })

  it('is silent in a field', () => {
    expect(press({ code: 'KeyE' }, at('input'))).toBe(false)
    expect(run).not.toHaveBeenCalled()
  })

  it('takes from a record’s field the arrows it has no use for', () => {
    document.body.insertAdjacentHTML(
      'beforeend',
      '<div data-desk-body><textarea>typed</textarea><input type="checkbox"></div>',
    )
    const field = document.querySelector('textarea')
    field?.setSelectionRange(2, 2)
    expect(press({ code: 'ArrowDown' }, at('input'))).toBe(false)
    expect(press({ code: 'ArrowDown' }, at('textarea'))).toBe(false)
    field?.setSelectionRange(5, 5)
    expect(press({ code: 'ArrowUp' }, at('textarea'))).toBe(false)
    expect(press({ code: 'ArrowDown' }, at('textarea'))).toBe(true)
    expect(press({ code: 'ArrowDown' }, at('[type="checkbox"]'))).toBe(true)
    for (const code of ['Enter', 'KeyE']) {
      expect(press({ code }, at('textarea'))).toBe(false)
      expect(press({ code }, at('[type="checkbox"]'))).toBe(true)
    }
  })

  it('turns a checkbox with Enter, once while held, and never with Space', () => {
    document.body.insertAdjacentHTML('beforeend', '<input type="checkbox">')
    const box = document.querySelector<HTMLInputElement>('[type="checkbox"]')
    press({ code: 'Enter' }, at('[type="checkbox"]'))
    press({ code: 'Enter', repeat: true }, at('[type="checkbox"]'))
    expect([box?.checked, run.mock.calls]).toEqual([true, []])
    expect(press({ code: 'Space' }, at('[type="checkbox"]'))).toBe(true)
    expect([box?.checked, run.mock.calls]).toEqual([true, [['Space']]])
  })

  it.each(['dialog', 'menu'])('is silent over an open %s', role => {
    document.body.insertAdjacentHTML('beforeend', `<div role="${role}"></div>`)
    expect(press({ code: 'KeyE' })).toBe(false)
    expect(run).not.toHaveBeenCalled()
  })

  it('takes Space from a focused button', () => {
    document.body.insertAdjacentHTML('beforeend', '<button data-crew-agent="a">a</button>')
    for (const sel of ['button', '[data-desk-row]']) {
      expect(press({ code: 'Space' }, at(sel))).toBe(true)
      expect(press({ code: 'Space', shiftKey: true }, at(sel))).toBe(true)
      expect(press({ code: 'Space', repeat: true }, at(sel))).toBe(true)
    }
    expect(run).toHaveBeenCalledTimes(4)
    expect(press({ code: 'Space' }, at('[data-crew-agent]'))).toBe(false)
    expect(run).toHaveBeenCalledTimes(4)
  })

  it('leaves Enter to a button and takes it over a row, once while held', () => {
    expect(press({ code: 'Enter' }, at('button'))).toBe(false)
    expect(press({ code: 'Enter', repeat: true }, at('button'))).toBe(true)
    expect(press({ code: 'Enter' }, at('[data-desk-row]'))).toBe(true)
    expect(press({ code: 'Enter', repeat: true }, at('[data-desk-row]'))).toBe(true)
    expect(run).toHaveBeenCalledTimes(1)
  })
})
