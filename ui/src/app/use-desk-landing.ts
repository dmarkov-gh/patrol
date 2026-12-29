import { useEffect, useEffectEvent, useLayoutEffect, useRef } from 'react'

import { dropAnchor } from '../lib/route'
import { banterAnchor } from '../pages/leader/conversation'
import { closeLevels, deskLevelOf } from '../ui/desk-keys'
import { focusedBlock, frameBlock } from './blocks'
import { detailOf, revealRow, rowOf } from './desk-list'
import { flashTo, placeSaved } from './hooks'

import type { DeskItem, DeskLanding, DeskOffer, DeskViewRows } from './desk-shell'
import type { Desk } from './use-desk'
import type { DeskPlace, Walk } from './walk'

// Kinds whose `of` may repeat the id of what waits.
const NO_STOP = new Set(['run', 'pull'])

// The row a step landed on, until it is shown and its question is open.
type Landing = { key: string; ask?: string; auto?: boolean; back?: boolean; shown?: boolean }

type DeskLandingArgs<R extends DeskItem, V extends string> = {
  desk: Desk<R, V>
  keys: boolean
  anchor: string
  banterOn: boolean
  q: string
  setQ: (q: string) => void
  views: Record<V, DeskViewRows<R>>
  landOf: (anchor: string) => DeskLanding<V> | undefined
  offer?: DeskOffer
  walk: Walk | null
  waiting: boolean // a key waits for its second press
  added: number // counts the questions that joined the book
  openAsk: (item: R, ask: string, how: { sole?: boolean; fresh?: boolean }) => boolean
  setFinding: (finding: boolean) => void
  closeHealth: () => void
  shutBanter: () => void
  setWidened: (widened: undefined) => void
  foldWide?: () => void // of a record the desk's owner widened
}

// Lands the desk on an anchor, a walk's stop or the row it left.
export function useDeskLanding<R extends DeskItem, V extends string>({
  desk,
  keys,
  anchor,
  banterOn,
  q,
  setQ,
  views,
  landOf,
  offer,
  walk,
  waiting,
  added,
  openAsk,
  setFinding,
  closeHealth,
  shutBanter,
  setWidened,
  foldWide,
}: DeskLandingArgs<R, V>): void {
  const { cur, tab, setSay, setOpen } = desk

  // The Conversation lands an anchor of its own entries.
  const taken = banterOn && !!banterAnchor(anchor)
  // The list under a widened record takes no focus: its keys would fold the record.
  const showAnchored = useEffectEvent((key: string) => {
    const row = revealRow(key, 'still')
    if (!foldWide) row?.focus({ preventScroll: true })
  })
  const land = useEffectEvent(() => {
    if (!keys || !anchor || taken) return
    const to = landOf(anchor)
    if (!to) return
    if ('href' in to) return location.replace(to.href)
    if ('open' in to) return to.open()
    closeHealth()
    setWidened(undefined)
    desk.land(to)
    // A row anchor is not the flashed id, so the flash leaves it in the URL.
    dropAnchor(anchor)
    flashTo(to.flash)
    // In a frame after the flash's own: the picked row stays in sight.
    const { key } = to
    if (key) requestAnimationFrame(() => showAnchored(key))
  })
  // A row the board has not brought yet has no landing.
  const known = keys && !!anchor && !taken && !!landOf(anchor)
  useEffect(() => {
    const frame = requestAnimationFrame(() => land())
    return () => cancelAnimationFrame(frame)
  }, [anchor, known])

  const seat = walk?.seat
  const place = useEffectEvent((): DeskPlace => ({ view: desk.view, mode: desk.mode, key: cur?.key, tab, q }))
  const cancel = useEffectEvent(() => {
    if (waiting) {
      desk.setArmedFor('')
      return true
    }
    const form = deskLevelOf(document.activeElement)
    form?.escape()
    return !!form
  })
  const home = useEffectEvent(() => {
    shutBanter()
    setWidened(undefined)
    desk.home()
  })
  // A layout effect: its cleanup reads the page's scroll before the desk leaves it.
  useLayoutEffect(
    () =>
      seat?.(
        () => place(),
        () => cancel(),
        () => home(),
      ),
    [seat],
  )

  const landing = walk?.landing
  const done = useRef<number>(undefined)
  const landed = useRef<Landing>(undefined)
  const findStop = (of: string): { view: V; key: string; mode?: string } | undefined => {
    const isStop = (r: R) => r.of === of && !NO_STOP.has(r.kind)
    const own = desk.rows.find(isStop)
    if (own) return { view: desk.view, key: own.key }
    const all = desk.views.flatMap(view => {
      const { groups, mode, other } = views[view]
      return [{ groups, mode }, ...(other ? [other] : [])].flatMap(as =>
        as.groups.flatMap(g => g.rows.filter(isStop).map(r => ({ view, mode: as.mode, key: r.key, yours: r.yours }))),
      )
    })
    return all.find(r => r.yours) ?? all.at(0)
  }
  const arrive = useEffectEvent(() => {
    if (!landing || done.current === landing.seq) return
    setFinding(false)
    setOpen(undefined)
    closeHealth()
    shutBanter()
    setWidened(undefined)
    if ('root' in landing) {
      done.current = landing.seq
      landed.current = undefined
      const at = focusedBlock()
      const changes = !!q || banterOn || desk.tab !== 'now' || !!foldWide
      const there = at?.block === 'list' && at.framed && !at.column && !changes
      setQ('')
      desk.setArmedFor('')
      desk.setTab('now')
      const box = detailOf()
      if (box) closeLevels(box)
      desk.setSide('list')
      // Ahead of the frame: a fold focuses the picked row a frame later.
      foldWide?.()
      // Now, while the key can still be told `no action here`; else once the list column is drawn.
      if (there) frameBlock('list')
      else requestAnimationFrame(() => frameBlock('list'))
      return
    }
    if ('back' in landing) {
      done.current = landing.seq
      landed.current = landing.back.key === undefined ? undefined : { key: landing.back.key, back: true }
      return desk.restore(landing.back)
    }
    // Comes again once the views are whole.
    if (q) return setQ('')
    done.current = landing.seq
    const at = findStop(landing.of)
    if (!at) {
      landed.current = undefined
      return setSay({ text: `No row for ${landing.of} here`, tone: 'fail' })
    }
    landed.current = { key: at.key, ask: landing.ask, auto: landing.auto }
    desk.landOn(at.view, at.key, at.mode)
    if (landing.auto) setSay({ text: 'answer sent · next opened', tone: 'done' })
  })
  useLayoutEffect(() => arrive(), [landing?.seq, q])

  // Shows the row, then opens its question, at once or when its record has drawn it; nothing here presses a button.
  const showLanded = useEffectEvent(() => {
    const at = landed.current
    if (!at || cur?.key !== at.key) return
    if (!at.shown) {
      at.shown = true
      if (!at.back) document.querySelector('[data-desk]')?.scrollIntoView?.({ block: 'nearest' })
      // The walk puts the page back itself: only the list scrolls to the row of a return.
      revealRow(at.key, at.back ? 'still' : undefined, at.back)?.focus({ preventScroll: true })
    }
    if (!at.ask) landed.current = undefined
    else if (openAsk(cur, at.ask, { sole: offer?.ask === at.ask && offer.sole, fresh: at.auto }))
      landed.current = undefined
    else detailOf()?.querySelector(`[data-ask="${at.ask}"]`)?.scrollIntoView?.({ block: 'nearest' })
  })
  useEffect(() => {
    const frame = requestAnimationFrame(() => showLanded())
    return () => cancelAnimationFrame(frame)
  }, [landing?.seq, cur?.key, added])

  // Declared after the landing's effects, so a focus they take in the same frame stays.
  const opened = useRef(false)
  const focusOpened = useEffectEvent(() => {
    opened.current = true
    // Focused in this frame: a later one would take a focus moved in between.
    if (keys && cur && !anchor && !banterOn && document.activeElement === document.body)
      rowOf(cur.key)?.focus({ preventScroll: true })
  })
  const there = !!cur
  useEffect(() => {
    if (!there || opened.current) return
    const frame = requestAnimationFrame(() => focusOpened())
    return () => cancelAnimationFrame(frame)
  }, [there])

  // An anchor and a walk landing scroll the page themselves.
  const returned = useEffectEvent(() => !anchor && !desk.landing && (!!desk.path || desk.remembers(desk.mode)))
  const reveal = useEffectEvent(() => cur && revealRow(cur.key, 'down', true))
  // In a frame: useScrollTop, whose effect runs after this one, has then put a fresh page at its top.
  useEffect(() => {
    if (!returned()) return
    const frame = requestAnimationFrame(() => {
      placeSaved()
      reveal()
    })
    return () => cancelAnimationFrame(frame)
  }, [])

  useEffect(() => {
    if (!keys) return
    const drop = () => (landed.current = undefined)
    addEventListener('keydown', drop, true)
    addEventListener('pointerdown', drop, true)
    return () => {
      removeEventListener('keydown', drop, true)
      removeEventListener('pointerdown', drop, true)
    }
  }, [keys])
}
