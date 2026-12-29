import {
  createContext,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react'
import { toast } from 'sonner'

import { run } from '../lib/api'
import { fullPhone } from '../lib/entry'
import { dropAnchor, go, href, useAnchor } from '../lib/route'
import { setFold } from '../lib/fold'
import { routeOf } from '../lib/hash'
import { keepForEntry } from '../lib/history-store'
import { usePersistent } from '../lib/store'
import { textScale } from '../lib/text-size'
import { applyTheme, isDark, parseTheme, type Theme } from '../lib/theme'
import { CRITTERS_ROUTE } from '../pages/patrol/feature-pages'
import { disarmDrawn } from '../ui/cmd'
import { focusRow } from '../ui/peek'
import { echoDrawn, edge, missed, unavailable } from './key-echo'

import type { Board } from '../lib/types'

const darkQuery = '(prefers-color-scheme: dark)'

// Opens the list of the keys.
export const KeyListContext = createContext<() => void>(() => {})

// Opens the command palette from a footer; unset where the header has its own button.
export const PaletteContext = createContext<(() => void) | undefined>(undefined)

export function useTheme(): [Theme, (t: Theme) => void, boolean] {
  const [stored, setTheme] = usePersistent<unknown>('theme', 'system')
  const theme = parseTheme(stored)
  const [sysDark, setSysDark] = useState(matchMedia(darkQuery).matches)
  useEffect(() => {
    const m = matchMedia(darkQuery)
    const l = () => setSysDark(m.matches)
    m.addEventListener('change', l)
    return () => m.removeEventListener('change', l)
  }, [])
  const dark = isDark(theme, sysDark)
  useEffect(() => {
    applyTheme(dark)
  }, [dark])
  return [theme, setTheme, dark]
}

export function useTextSize(b: Board | null) {
  const scale = b ? textScale(b.text_size?.size) : null
  useEffect(() => {
    if (scale !== null) document.documentElement.style.setProperty('--text-scale', String(scale))
  }, [scale])
}

const focusRoute = (f?: string) => (f ?? '').split('/').filter(Boolean)

const onCritters = (route: string[]) =>
  route.length === CRITTERS_ROUTE.length && CRITTERS_ROUTE.every((part, i) => route[i] === part)

// Acts only on a focus_seq newer than the one seen when following began, so opening `#/` never lands on a task;
// a lower one is a restarted patrol, whose empty focus must not send the page home.
export function useFollowFocus(b: Board | null, route: string[], follows: boolean) {
  const loaded = !!b
  const focus = b?.focus
  const seq = b?.focus_seq ?? 0
  const exact = !!b?.focus_exact
  const seen = useRef<number | null>(null)
  const follow = useEffectEvent(() => {
    if (!loaded) return
    if (seen.current === null) {
      seen.current = seq
      return
    }
    if (!follows || seq === seen.current) return
    const was = seen.current
    seen.current = seq
    if (seq < was) return
    if (onCritters(route)) return
    const to = focusRoute(focus)
    const onFocus = to.every((seg, i) => route[i] === seg) && (!exact || to.length === route.length)
    if (to.length ? !onFocus : route.length > 0) go(...to)
  })
  useEffect(() => {
    follow()
  }, [loaded, follows, focus, seq])
}

export function useCmuxLinks(inCmux: boolean) {
  useEffect(() => {
    if (!inCmux) return
    const open = (e: MouseEvent) => {
      if (e.type === 'auxclick' && e.button !== 1) return
      const a = e.target instanceof Element ? e.target.closest<HTMLAnchorElement>('a[href]') : null
      if (!a || a.hasAttribute('download')) return
      let u: URL
      try {
        u = new URL(a.href, location.href)
      } catch {
        return
      }
      if (!/^https?:$/.test(u.protocol) || u.host === location.host) return
      if (['localhost', '127.0.0.1', '[::1]'].includes(u.hostname)) return
      e.preventDefault()
      void run('open', { url: u.href })
      if (a.closest('[role="menuitem"]'))
        document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    }
    document.addEventListener('click', open, true)
    document.addEventListener('auxclick', open, true)
    return () => {
      document.removeEventListener('click', open, true)
      document.removeEventListener('auxclick', open, true)
    }
  }, [inCmux])
}

export function useToastDismiss() {
  useEffect(() => {
    const onClick = (e: MouseEvent) => {
      if (e.target instanceof Element && e.target.closest('[data-sonner-toast]')) toast.dismiss()
    }
    addEventListener('click', onClick)
    return () => removeEventListener('click', onClick)
  }, [])
}

const SCROLL = 'scroll:'

function onEntry(l: () => void) {
  addEventListener('hashchange', l)
  addEventListener('popstate', l)
  return () => {
    removeEventListener('hashchange', l)
    removeEventListener('popstate', l)
  }
}

// The history entry the page shows: Back and a reload keep it.
export const useEntry = () => useSyncExternalStore(onEntry, entryId)

export function entryId(): string {
  if (typeof NavigateEvent !== 'undefined') return navigation.currentEntry?.key ?? ''
  const st: unknown = history.state
  const old = st && typeof st === 'object' ? st : {}
  if ('sid' in old && typeof old.sid === 'string') return old.sid
  const sid = Math.random().toString(36).slice(2)
  history.replaceState({ ...old, sid }, '')
  return sid
}

export const HOLD_MS = 2_000
export const USER_MOVES = ['wheel', 'touchstart', 'pointerdown', 'keydown'] as const

// Puts the box at `top` on `place` and on each frame until it is tall enough or the user moves.
function settleAt(el: HTMLElement, top: number, onStop?: () => void) {
  const until = performance.now() + HOLD_MS
  let raf = 0
  const stop = () => {
    cancelAnimationFrame(raf)
    for (const type of USER_MOVES) removeEventListener(type, stop, true)
    onStop?.()
  }
  const place = () => {
    cancelAnimationFrame(raf)
    el.scrollTop = top
    if (Math.abs(el.scrollTop - top) > 1 && performance.now() < until) raf = requestAnimationFrame(place)
    else stop()
  }
  for (const type of USER_MOVES) addEventListener(type, stop, true)
  raf = requestAnimationFrame(place)
  return { place, stop }
}

let placing: (() => void) | undefined

// Scrolls to the place a Back still waits for, now that the caller has drawn the page.
export const placeSaved = () => placing?.()

// Hash Back/Forward restore the saved place, once the page is tall enough for it and unless the user moves first; any
// other navigation starts at the top.
export function useScrollTop(route: string[]) {
  const ref = useRef<HTMLElement>(null)
  const entry = entryId()
  const key = entry + ':' + route.slice(0, 3).join('/')
  const traversed = useRef(false)
  useEffect(() => {
    const mark = (e: Event) => {
      traversed.current = e.type === 'popstate' || (e instanceof NavigateEvent && e.navigationType === 'traverse')
    }
    const nav = typeof NavigateEvent === 'undefined' ? window : navigation
    const type = nav === window ? 'popstate' : 'navigate'
    nav.addEventListener(type, mark)
    return () => nav.removeEventListener(type, mark)
  }, [])
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const back = traversed.current
    traversed.current = false
    const saved = Number(sessionStorage.getItem(SCROLL + key)) || 0
    const held = back
      ? settleAt(el, saved, () => {
          if (placing === held?.place) placing = undefined
        })
      : undefined
    if (held) placing = held.place
    else el.scrollTo(0, 0)
    let w = 0
    const onScroll = () => {
      if (w) return
      w = requestAnimationFrame(() => {
        w = 0
        keepForEntry(entry, SCROLL + key, String(el.scrollTop))
      })
    }
    el.addEventListener('scroll', onScroll)
    return () => {
      el.removeEventListener('scroll', onScroll)
      held?.stop()
      cancelAnimationFrame(w)
    }
  }, [entry, key])
  return ref
}

// The ref of a scrolling box whose place is kept per history entry under `key`; without a key it keeps nothing. A box
// with no kept place starts at its top, or where `onNew` puts it.
export function useKeptScroll(key?: string, onNew?: (el: HTMLElement) => void) {
  const ref = useRef<HTMLDivElement>(null)
  const drawn = useRef<string>(undefined)
  const entry = useEntry()
  const at = key === undefined ? undefined : SCROLL + entry + ':' + key
  const start = useEffectEvent((el: HTMLElement) => {
    el.scrollTop = 0
    onNew?.(el)
  })
  useLayoutEffect(() => {
    const el = ref.current
    if (!el || at === undefined) return
    const kept = sessionStorage.getItem(at)
    const save = () => keepForEntry(entry, at, String(el.scrollTop))
    el.toggleAttribute('data-kept', kept !== null)
    const held = kept === null ? undefined : settleAt(el, Number(kept) || 0)
    held?.place()
    // A new entry of the same box goes on from where it stands.
    if (kept === null) {
      if (drawn.current !== key) start(el)
      save()
    }
    drawn.current = key
    el.addEventListener('scroll', save)
    return () => {
      el.removeEventListener('scroll', save)
      held?.stop()
    }
  }, [key, at, entry])
  return ref
}

type Shortcuts = {
  togglePalette: () => void
  clearFilter: () => boolean // true when there was a filter or a focused field to clear
  focusFilter: () => void
  openPage: (n: number) => void
  toggleKeys: () => void
  back: () => void
  up?: () => void // Esc on a page with levels, instead of `back`
  leaveField?: (el: HTMLElement) => void // Esc in a field on such a page
  blockKey?: (e: KeyboardEvent) => boolean // true when a block took the key
  focusCrew?: () => void
  keysOpen: boolean
  enabled: boolean
}

export const overlayOpen = () => !!document.querySelector('[role="dialog"], [role="menu"]')

export const typingIn = (el: Element | null) => !!el?.matches('input, textarea, select, [contenteditable]')

export const TOGGLE = '[type="checkbox"], [type="radio"]'

// WebKit sends the key that ends a composition after compositionend, with the keyCode 229.
export const composing = (e: KeyboardEvent) => e.isComposing || e.keyCode === 229

export const keyHintsOn = () => navigator.userAgent.includes('Macintosh') && !fullPhone()

const ROW_STEP: Partial<Record<string, number>> = { KeyJ: 1, KeyK: -1 }

export const visible = (sel: string, root: ParentNode = document) =>
  [...root.querySelectorAll<HTMLElement>(sel)].filter(r => r.checkVisibility?.() ?? true)

const UNSENT = 'Unsent text: send or cancel it first'

// True, the refusal said, while a drawn field holds unsent text; a `to` on the drawn route leaves nothing.
export function leaveHeld(to?: string): boolean {
  if (to !== undefined && routeOf(to).join('/') === routeOf(location.hash).join('/')) return false
  if (!visible('[data-unsent]').length) return false
  // No footer is read under an overlay.
  if (echoDrawn() && !overlayOpen()) unavailable(UNSENT, 'idle')
  else toast(UNSENT, { id: 'unsent' })
  return true
}

function stepRow(step: number) {
  const rows = visible('main [data-list-row]')
  const at = rows.findIndex(r => r === document.activeElement)
  const next = rows[at < 0 ? 0 : at + step]
  if (!next) return edge(rows[at])
  focusRow(next)
  next.scrollIntoView({ block: 'nearest' })
}

// A field with no caret position, as a number's, keeps its arrows.
export function atEdge(el: Element, code: 'ArrowUp' | 'ArrowDown'): boolean {
  if (!(el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement)) return false
  const { selectionStart: from, selectionEnd: to } = el
  if (from === null || from !== to) return false
  return from === (code === 'ArrowUp' ? 0 : el.value.length)
}

// The first found row after a search field.
const rowAfter = (field: Element) =>
  visible('main [data-list-row]').find(r => field.compareDocumentPosition(r) & Node.DOCUMENT_POSITION_FOLLOWING)

// Focuses the next or previous block head, from the block that holds focus.
function stepBlock(step: number) {
  const heads = visible('main [data-block-head]')
  const root = document.activeElement?.closest('[data-block-root]')
  const at = heads.findIndex(h => h === document.activeElement || h.closest('[data-block-root]') === root)
  const first = step > 0 ? 0 : heads.length - 1
  const next = heads[at < 0 ? first : at + step]
  if (!next) return edge(heads[at])
  next.focus()
  next.scrollIntoView({ block: 'nearest' })
}

// Follows the open link of the block that holds focus; false without one.
export function openBlock(): boolean {
  const root = document.activeElement?.closest('[data-block-root]')
  const link = root?.querySelector<HTMLElement>(':scope > header [data-block-open]')
  link?.click()
  return !!link
}

// The page a digit key opens: by its place in the top row, on the numpad by what it types.
const pageOf = (e: KeyboardEvent) =>
  Number(/^Digit([1-4])$/.exec(e.code)?.[1] ?? (e.code.startsWith('Numpad') && /^[1-4]$/.exec(e.key)?.[0])) || 0

// The page's keys by physical `code`, so every keyboard layout presses the same ones.
export function useShortcuts(actions: Shortcuts) {
  const onKey = useEffectEvent((e: KeyboardEvent) => {
    const el = e.target instanceof HTMLElement ? e.target : null
    const typing = typingIn(el)
    if ((e.metaKey || e.ctrlKey) && e.key === 'k') {
      e.preventDefault()
      actions.togglePalette()
      return
    }
    if (e.key === 'Escape') {
      if (actions.up && (e.repeat || composing(e))) return
      if (e.defaultPrevented || actions.clearFilter()) return
      if (!actions.enabled || overlayOpen()) return
      if (disarmDrawn()) return e.preventDefault()
      if (actions.up) {
        if (typing && el) actions.leaveField?.(el)
        else actions.up()
      } else if (el === document.body || el?.matches('[data-list-row], [data-focus-held]')) actions.back()
      return
    }
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return
    // The arrows walk the block from a checkbox or a radio, and leave a field at its caret's edge.
    const arrow = e.code === 'ArrowUp' || e.code === 'ArrowDown' ? e.code : undefined
    const walks = actions.leaveField && arrow && el
    const plain = !e.shiftKey && !composing(e)
    const search = !!walks && plain && el.matches('[data-page-search]')
    const offToggle = !!actions.leaveField && e.code.startsWith('Arrow') && !!el?.matches(TOGGLE)
    const stepped = offToggle || (!!walks && plain && (search || atEdge(el, arrow)))
    const row = search && arrow === 'ArrowDown' && actions.enabled && !overlayOpen() ? rowAfter(el) : undefined
    if (row) {
      e.preventDefault()
      focusRow(row)
      row.scrollIntoView({ block: 'nearest' })
      return
    }
    if (typing && !stepped) return actions.enabled ? missed(e) : undefined
    const slash = e.code === 'Slash'
    if (slash && e.shiftKey && actions.keysOpen) {
      e.preventDefault()
      actions.toggleKeys()
      return
    }
    if (overlayOpen()) {
      const digit = actions.enabled && !e.shiftKey && !e.repeat && pageOf(e)
      if (digit && !document.querySelector('[data-viewer]') && leaveHeld()) e.preventDefault()
      return
    }
    if (slash && !e.shiftKey) {
      e.preventDefault()
      actions.focusFilter()
      return
    }
    if (!actions.enabled) return
    const step = ROW_STEP[e.code]
    const page = e.shiftKey ? 0 : pageOf(e)
    // A key held in a menu that closed never acts on the page.
    if (e.repeat && (page || e.code === 'KeyC')) return e.preventDefault()
    if (step) (e.shiftKey ? stepBlock : stepRow)(step)
    else if (e.code === 'KeyO' && !e.shiftKey && !actions.up) {
      if (!openBlock()) return missed(e)
    } else if (page) actions.openPage(page)
    else if (slash) actions.toggleKeys()
    else if (e.code === 'KeyC' && !e.shiftKey && actions.focusCrew) actions.focusCrew()
    else if (!actions.blockKey?.(e)) return missed(e)
    e.preventDefault()
  })
  // A key's click and a script's `.click()` have no `detail`; a mouse press is never held.
  const onClick = useEffectEvent((e: MouseEvent) => {
    if (e.detail !== 0 || e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    const at = e.target instanceof Element ? e.target : null
    // The nearest control: a button inside a row that leaves stays its own.
    const el = at?.closest<HTMLElement>('a[href], button, input, [data-leaves]')
    if (!el?.matches('a[href^="#"], [data-leaves]') || el.closest('[data-column-row], [data-spine]')) return
    if (el instanceof HTMLAnchorElement && el.target && el.target !== '_self') return
    const to = el.dataset.leaves ?? el.getAttribute('href')
    if (to === null || !leaveHeld(to)) return
    e.preventDefault()
    e.stopPropagation()
  })
  useEffect(() => {
    const listen = (e: KeyboardEvent) => onKey(e)
    const click = (e: MouseEvent) => onClick(e)
    addEventListener('keydown', listen)
    addEventListener('click', click, true)
    return () => {
      removeEventListener('keydown', listen)
      removeEventListener('click', click, true)
    }
  }, [])
}

export function useDocumentTitle(title: string) {
  useEffect(() => {
    document.title = title
  }, [title])
}

const FLASH_MS = 1200

// Opens Section `unfold`, then scrolls to and flashes #id, dropping it from the URL unless `keep`; returns the cancel.
export function flashTo(id: string, unfold?: string, keep = false) {
  if (unfold) setFold(unfold, true)
  const frame = requestAnimationFrame(() => {
    const row = document.getElementById(id)
    let block: ScrollLogicalPosition = 'center'
    if (keep) block = 'nearest'
    else if (row?.tagName === 'SECTION') block = 'start'
    row?.scrollIntoView({ block })
    row?.setAttribute('data-flash', '')
    if (!keep) dropAnchor(id)
    setTimeout(() => row?.removeAttribute('data-flash'), FLASH_MS)
  })
  return () => cancelAnimationFrame(frame)
}

// Flashes the element the URL's second `#` names; `unfold` is the Section id opened first, `keep` keeps the anchor.
export function useAnchorFlash(unfold?: string | ((anchor: string) => string | undefined), ready = true, keep = false) {
  const anchor = useAnchor()
  useEffect(() => {
    if (!anchor || !ready) return
    const open = typeof unfold === 'function' ? unfold(anchor) : anchor === unfold && unfold
    return flashTo(anchor, open || undefined, keep)
  }, [anchor, unfold, ready, keep])
}

export function useCanonicalRoute(route: string[], to: string[], anchor?: string) {
  const same = to.join('/') === route.join('/')
  const target = same ? '' : href(...to) + (anchor ? '#' + anchor : '')
  useEffect(() => {
    if (target) location.replace(target)
  }, [target])
}
