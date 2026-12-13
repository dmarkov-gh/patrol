import { useEffect, useEffectEvent, useRef, useState } from 'react'
import { toast } from 'sonner'

import { run } from '../lib/api'
import { dropAnchor, go, href, useAnchor } from '../lib/route'
import { setFold } from '../lib/fold'
import { usePersistent } from '../lib/store'
import { applyTheme, isDark, parseTheme, type Theme } from '../lib/theme'
import { CRITTERS_ROUTE } from '../pages/patrol/feature-pages'

import type { Board } from '../lib/types'

const darkQuery = '(prefers-color-scheme: dark)'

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

function entryId(): string {
  if (typeof NavigateEvent !== 'undefined') return navigation.currentEntry?.key ?? ''
  const st: unknown = history.state
  const old = st && typeof st === 'object' ? st : {}
  if ('sid' in old && typeof old.sid === 'string') return old.sid
  const sid = Math.random().toString(36).slice(2)
  history.replaceState({ ...old, sid }, '')
  return sid
}

// Hash Back/Forward restore the saved place; any other navigation starts at the top.
export function useScrollTop(route: string[]) {
  const ref = useRef<HTMLElement>(null)
  const key = entryId() + ':' + route.slice(0, 3).join('/')
  const traversed = useRef(false)
  useEffect(() => {
    const mark = (e: Event) => {
      traversed.current = e instanceof NavigateEvent ? e.navigationType === 'traverse' : true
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
    let raf = 0
    const place = (retry: boolean) => {
      el.scrollTo(0, saved)
      if (retry && saved > 0 && Math.abs(el.scrollTop - saved) > 1) raf = requestAnimationFrame(() => place(false))
    }
    if (back) raf = requestAnimationFrame(() => place(true))
    else el.scrollTo(0, 0)
    let w = 0
    const onScroll = () => {
      if (w) return
      w = requestAnimationFrame(() => {
        w = 0
        sessionStorage.setItem(SCROLL + key, String(el.scrollTop))
      })
    }
    el.addEventListener('scroll', onScroll)
    return () => {
      el.removeEventListener('scroll', onScroll)
      cancelAnimationFrame(raf)
      cancelAnimationFrame(w)
    }
  }, [key])
  return ref
}

type Shortcuts = { togglePalette: () => void; clearFilter: () => void; focusFilter: () => void }

export function useShortcuts(actions: Shortcuts) {
  const act = useEffectEvent(actions.togglePalette)
  const clear = useEffectEvent(actions.clearFilter)
  const focus = useEffectEvent(actions.focusFilter)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const typing = e.target instanceof HTMLElement && e.target.matches('input, textarea, [contenteditable]')
      if ((e.metaKey || e.ctrlKey) && e.key === 'k') {
        e.preventDefault()
        act()
        return
      }
      if (e.key === 'Escape') {
        clear()
        return
      }
      if (typing || e.metaKey || e.ctrlKey || e.altKey) return
      if (e.key === '/') {
        e.preventDefault()
        focus()
        return
      }
    }
    addEventListener('keydown', onKey)
    return () => removeEventListener('keydown', onKey)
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
