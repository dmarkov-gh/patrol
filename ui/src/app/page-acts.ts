import { Minimize2 } from 'lucide-react'
import { createElement } from 'react'

import { run } from '../lib/api'
import { isBridgeTab, routePath } from '../lib/route'
import { oneOf } from '../ui/cmd'
import { FOCUSABLE, recordRowOf } from '../ui/desk-keys'
import { actMenu, type ActList, type MenuItem } from '../ui/menu'
import { blockOf, pageBlocks, type At } from './blocks'
import { TOGGLE, visible } from './hooks'
import { whyOff } from './key-echo'
import { pressControl } from './key-hints'

import type { Tone } from '../lib/types'
import type { DeskAct } from '../ui/desk'

const DIGITS = 9

const nameOf = (el: HTMLElement) => el.getAttribute('aria-label') || el.title || (el.textContent ?? '')

const runs = (it: MenuItem) => !!it.cmd || !!it.onSelect || !!it.href || it.copy !== undefined

// What a page reports as the actions of its title; one that only has a button presses that of `buttons`.
export function itemsOf(
  acts: ActList,
  route: string[],
  buttons: HTMLElement[],
  pressOf: (el: HTMLElement) => () => void = el => () => el.click(),
): DeskAct[] {
  const own = actMenu(acts)
    .filter(it => !it.info)
    .flatMap((it): DeskAct[] => {
      if (runs(it)) return [it]
      const button = buttons.find(el => nameOf(el).startsWith(it.label))
      if (!button) return []
      const arm = it.tone || it.safe ? {} : armLook(button)
      return [{ ...it, ...arm, confirm: it.confirm ?? button.dataset.outward, onSelect: pressOf(button) }]
    })
  if (isBridgeTab())
    own.push({
      label: 'Switch to Lookout',
      icon: createElement(Minimize2, { className: 'size-3.5' }),
      onSelect: () => void run('lookout', { route: routePath(route) }),
    })
  return own
}

// A digit for each of the first items, save those with a letter of their own.
export function numbered(items: DeskAct[]): DeskAct[] {
  const bare = items.filter(it => !it.letter).slice(0, DIGITS)
  return items.map(it => {
    const n = bare.indexOf(it)
    return n < 0 ? it : { ...it, letter: String(n + 1) }
  })
}

// `head`: an action of the page's title, `row`: one of a row in its block.
export type PageAct = MenuItem & { block: string; head?: boolean; row?: boolean }

const FIELD = 'input, textarea, select'
const LABELLED =
  'button[aria-haspopup], button[aria-label]:not([aria-expanded]), [role="presentation"] > button[aria-expanded]'
const MARKED = `[data-page-act], [aria-pressed], [role="switch"], [role="radio"], ${FIELD}`
const NOT_ACTS = '[data-list-row], [data-block-head], [data-crew-agent], [role="tablist"] *'
const UNREAD = '.sr-only, [aria-hidden="true"], kbd, time'

const NAME_MAX = 48

// Whether a part of `root` is no word of its name; an open dialog hides the whole page around it.
function unread(part: Element, root: Element, also = ''): boolean {
  const by = part.closest(UNREAD + also)
  return !!by && by !== root && root.contains(by)
}

// The drawn words of an element, a space between those of different parents; a part that repeats the one before is dropped.
export function wordsOf(el: Element): string {
  const all = document.createTreeWalker(el, NodeFilter.SHOW_TEXT)
  const parts: string[] = []
  let last: Element | null = null
  while (all.nextNode()) {
    const parent = all.currentNode.parentElement
    if (!parent || unread(parent, el)) continue
    const text = all.currentNode.textContent ?? ''
    if (last === parent) parts.push((parts.pop() ?? '') + text)
    else parts.push(text)
    last = parent
  }
  const words = parts.map(p => p.replace(/\s+/g, ' ').trim()).filter(Boolean)
  return words.filter((w, i) => w !== words[i - 1]).join(' ')
}

// The drawn button of the act `label` names; one in a row is the row's own.
export const namedButton = (box: HTMLElement, label?: string) =>
  visible('button:not(:disabled, [aria-disabled="true"])', box).find(
    el => !!label && !recordRowOf(el) && [wordsOf(el), el.title, el.getAttribute('aria-label')].includes(label),
  )

const cut = (s: string) => (s.length > NAME_MAX ? s.slice(0, NAME_MAX - 1).trimEnd() + '…' : s)

// A path keeps its end.
const cutPath = (s: string) => (s.length > NAME_MAX ? '…' + s.slice(1 - NAME_MAX) : s)

// The path a row carries as its own `data-act-name`, else the words of the part marked so, of its link or its first ones.
function rowNameOf(row: Element): string {
  const mark = row.querySelector('[data-act-name]')
  const path = row.getAttribute('data-act-name') || mark?.getAttribute('data-act-name')
  if (path) return cutPath(path)
  const named = mark ?? row.querySelector('[data-list-row]')
  if (named) return cut(wordsOf(named))
  const first = [...row.querySelectorAll('*')].find(
    el => !unread(el, row, ', button') && [...el.childNodes].some(n => n.nodeType === 3 && n.textContent?.trim()),
  )
  return cut(wordsOf(first ?? row))
}

// `own`: the control's label names what it acts on. An armed button's `aria-label` is its confirm.
function labelOf(el: HTMLElement): { label: string; own: boolean } {
  const field = el.matches(FIELD)
  const seen = field ? wordsOf(el.closest('label') ?? document.createElement('i')) : wordsOf(el)
  const aria = seen && el.matches('[data-armed]') ? null : el.getAttribute('aria-label')
  const label = aria || seen || el.title || el.getAttribute('placeholder') || (field ? 'Field' : 'Button')
  return { label: cut(label), own: !!aria && aria !== seen }
}

function checkedOf(el: HTMLElement): boolean | undefined {
  if (el instanceof HTMLInputElement) return el.matches(TOGGLE) ? el.checked : undefined
  const on = el.getAttribute('aria-pressed') ?? el.getAttribute('aria-checked')
  return on === null ? undefined : on === 'true'
}

// Presses the control once the menu has closed and given the focus back, unless it changed since the menu opened.
function pressOf(el: HTMLElement): () => void {
  const { label } = labelOf(el)
  const { outward } = el.dataset
  return () =>
    void requestAnimationFrame(() => {
      if (!el.isConnected || labelOf(el).label !== label || el.dataset.outward !== outward) return
      if (el.matches(FIELD) && !el.matches(TOGGLE)) el.focus()
      else pressControl(el, outward !== undefined)
    })
}

const ITEM_TONES: readonly Tone[] = ['work', 'done', 'claude', 'team', 'idle', 'accent']

// What a menu item of a drawn button needs to arm in the button's tone.
function armLook(el: HTMLElement): Pick<MenuItem, 'tone' | 'safe'> {
  const arm = el.dataset.armTone
  if (arm === 'you') return { safe: true }
  const tone = arm ? oneOf(ITEM_TONES, arm) : undefined
  return tone ? { tone } : {}
}

function itemOf(el: HTMLElement, label: string): MenuItem {
  const off = el.matches(':disabled, [aria-disabled="true"]')
  const href = el instanceof HTMLAnchorElement ? el.getAttribute('href') : null
  return {
    label,
    checked: checkedOf(el),
    disabled: off ? whyOff(el) : undefined,
    confirm: el.dataset.outward,
    ...armLook(el),
    ...(href ? { href } : { onSelect: pressOf(el) }),
  }
}

function headActs(head: HTMLElement | undefined, acts: ActList, route: string[]): MenuItem[] {
  const buttons = head ? visible(`[data-key-acts] :is(${FOCUSABLE})`, head).filter(el => blockOf(el) === head) : []
  const labels = new Set<string>()
  const told = itemsOf(acts, route, buttons, pressOf).filter(it => !labels.has(it.label) && labels.add(it.label))
  const drawn = buttons.filter(
    el => !(el.title === 'More' && el.ariaHasPopup) && !told.some(it => nameOf(el).startsWith(it.label)),
  )
  return [...drawn.map(el => itemOf(el, labelOf(el).label)), ...told]
}

const isAct = (el: HTMLElement) =>
  !el.matches(NOT_ACTS) &&
  !el.closest('[data-page-bar]') &&
  !(el.closest('[data-hero]') && !el.matches(MARKED)) &&
  !(el instanceof HTMLInputElement && el.type === 'hidden')

// Every action of a page without a desk, its title's first, then block by block. `acts` are what its title reports.
export function pageActs(acts: ActList, route: string[]): PageAct[] {
  const blocks = pageBlocks()
  const top =
    blocks.find(b => b.el.matches('[data-page-block="hero"]')) ??
    blocks.find(b => b.el.matches('[data-page-head]')) ??
    blocks.at(0)
  const all: PageAct[] = headActs(top?.el, acts, route).map(it => ({ ...it, block: top?.name ?? '', head: true }))
  const found = visible(`${MARKED}, ${LABELLED}`, document.querySelector('main') ?? document.body).filter(isAct)
  const drawn = found.flatMap(el => {
    const at = blockOf(el)
    if (at && at === top?.el && el.closest('[data-key-acts]')) return []
    const row = el.closest('[data-act-row], li')
    return [{ el, block: blocks.find(b => b.el === at)?.name ?? '', row, ...labelOf(el) }]
  })
  const inBlock = (block: string) => {
    const here = drawn.filter(x => x.block === block)
    return here.map(x => {
      const named = !x.own || here.some(o => o !== x && o.label === x.label)
      const name = named && x.row ? rowNameOf(x.row) : ''
      const label = name && name !== x.label ? `${x.label} · ${name}` : x.label
      return { ...itemOf(x.el, label), block, row: !!x.row }
    })
  }
  return [...all, ...blocks.flatMap(b => inBlock(b.name)), ...inBlock('')]
}

// A desk record's row: its name and the actions of its drawn controls and links, save those a `data-row-acts` box draws
// from its typed ones and links to where the row's own link goes. A button of the record's questions asks for its second
// press itself. A control keeps the letter its `data-press` names; `noShots` leaves the pictures out.
export function rowActsOf(row: HTMLElement, opts?: { noShots?: boolean }): { name: string; acts: DeskAct[] } {
  const own = row.querySelector('[data-list-row]')?.getAttribute('href')
  const found = visible(`${MARKED}, ${LABELLED}, a[href]`, row).filter(
    el =>
      isAct(el) &&
      !el.closest('[data-row-acts], [data-desk-skip]') &&
      !(own && el.getAttribute('href') === own) &&
      !(opts?.noShots && el.matches('[data-shot]')),
  )
  const acts = found.map(el => {
    const it: DeskAct = {
      ...itemOf(el, labelOf(el).label),
      letter: el.closest<HTMLElement>('[data-press]')?.dataset.press,
    }
    return el.closest('[data-desk-ask]') ? { ...it, confirm: undefined } : it
  })
  return { name: rowNameOf(row), acts }
}

// What Space opens on a block, without one on the page's title: the block's own actions, its rows', the title's.
export function menuOf(all: PageAct[], block?: string): PageAct[] {
  const head = all.filter(a => a.head)
  const here = all.filter(a => !a.head && !!block && a.block === block)
  const own = here.filter(a => !a.row)
  const rows = here.filter(a => a.row)
  const onHead = !block || head.some(a => a.block === block)
  const picked = new Set((onHead ? [...head, ...own, ...rows] : [...own, ...head, ...rows]).slice(0, DIGITS))
  return (onHead ? [...head, ...own, ...rows] : [...own, ...rows, ...head]).filter(a => picked.has(a))
}

// The crew's Space opens its own settings.
const opens = (block: string) => !!block && block !== 'crew'

export type Reach = { block?: string; keys: string }

// The keys that reach an action from where the focus is.
export function reachOf(all: PageAct[], act: PageAct, at?: Pick<At, 'name' | 'framed'>): Reach {
  if (!at || (at.framed && opens(at.name))) {
    const n = menuOf(all, at?.name).indexOf(act)
    if (n >= 0) return { keys: `Space ${n + 1}` }
  }
  if (opens(act.block) && menuOf(all, act.block).includes(act)) return { block: act.block, keys: 'Space' }
  return { keys: ':' }
}
