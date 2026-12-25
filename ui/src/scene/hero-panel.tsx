import {
  useContext,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from 'react'
import { createPortal } from 'react-dom'
import { motion, useReducedMotion } from 'motion/react'

import { focusOn, frameBlock, holdStops, OVERLAY, PANEL_OPENS, type PanelBlock } from '../app/blocks'
import { KeyListContext, visible } from '../app/hooks'
import { edge } from '../app/key-echo'
import { nearest, STEP } from '../ui/desk-keys'
import { Kbd } from '../ui/marks'
import { BottomFade, TopFade, useEdges } from '../ui/scroll-fade'

const GAP = 5
const EDGE = 8
const INSET = 12
const PRESSES = new Set(['Enter', 'NumpadEnter', 'Space'])

type Place = { left: number; width: number; top: number; maxHeight: number }

// Under the hero's row, as wide as the desk's blocks, down to the desk's footer.
function placeOf(hero: HTMLElement | null): Place | undefined {
  if (!hero) return undefined
  const { left, width } = hero.getBoundingClientRect()
  const under = (hero.querySelector('[data-hero-row]') ?? hero).getBoundingClientRect().bottom
  const foot = document.querySelector('[data-desk] footer')?.getBoundingClientRect().top ?? innerHeight
  return { left: left + INSET, width: width - 2 * INSET, top: under + GAP, maxHeight: foot - under - GAP - EDGE }
}

function usePlace(hero: HTMLElement | null) {
  const [place, setPlace] = useState(() => placeOf(hero))
  useLayoutEffect(() => {
    const again = () => setPlace(placeOf(hero))
    addEventListener('resize', again)
    document.addEventListener('scroll', again, true)
    return () => {
      removeEventListener('resize', again)
      document.removeEventListener('scroll', again, true)
    }
  }, [hero])
  return place
}

// Every item of a group of the folded hero's row, over the desk. `at` is the group in the row, whose `+N` toggles the
// panel; `stops` selects the blocks the arrows walk.
export function HeroPanel({
  block,
  label,
  count,
  stops,
  at,
  onClose,
  children,
}: {
  block: PanelBlock
  label: string
  count: number
  stops: string
  at: HTMLElement
  onClose: () => void
  children: ReactNode
}) {
  const calm = useReducedMotion()
  const openKeys = useContext(KeyListContext)
  const root = useRef<HTMLDivElement>(null)
  const [hero] = useState(() => at.closest<HTMLElement>('[data-hero]'))
  const place = usePlace(hero)
  const { ref: body, top, bottom } = useEdges()
  const close = useEffectEvent(onClose)
  // Before the effect that focuses the first block, else that focus goes unseen and is lost with the block.
  useEffect(
    () =>
      holdStops(
        stops,
        el => (root.current?.contains(el) ? root.current : null),
        () => close(),
      ),
    [stops],
  )
  useEffect(() => {
    const was = document.activeElement
    // A title menu is gone by the time the panel closes: its button stands for it.
    const held = was?.closest(OVERLAY)
      ? hero?.querySelector<HTMLElement>('[data-key-acts] [aria-haspopup="menu"]')
      : was
    const box = root.current
    if (box) focusOn(visible(stops, box).at(0) ?? box)
    const outside = (to: EventTarget | null) => {
      if (!(to instanceof Element) || box?.contains(to)) return
      if (at.querySelector('[aria-haspopup="dialog"]')?.contains(to) || to.closest(`${OVERLAY}, [role="tooltip"]`))
        return
      close()
    }
    const onPress = (e: Event) => outside(e.target)
    document.addEventListener('pointerdown', onPress)
    document.addEventListener('focusin', onPress)
    return () => {
      document.removeEventListener('pointerdown', onPress)
      document.removeEventListener('focusin', onPress)
      // Whatever took the focus keeps it.
      if (document.activeElement !== document.body) return
      if (held instanceof HTMLElement && held !== document.body && held.isConnected) focusOn(held)
      else if (hero?.isConnected)
        void (frameBlock(block === 'crew' ? 'crew' : 'hero', true) || frameBlock('hero', true))
    }
  }, [at, hero, block, stops])
  // Menus and cards are drawn elsewhere, yet their events come here too.
  const own = (to: EventTarget) => to instanceof Element && !!root.current?.contains(to)
  const step = (code: string) => {
    const all = root.current ? visible(stops, root.current) : []
    const from = all.find(el => el === document.activeElement)
    if (!focusOn(from ? nearest(from, all, code) : all.at(0))) edge(from)
  }
  const onKeyDown = (e: KeyboardEvent<HTMLElement>) => {
    if (e.defaultPrevented || !own(e.target) || e.metaKey || e.ctrlKey || e.altKey) return
    if (e.key === '?' || (e.shiftKey && e.code === 'Slash')) openKeys()
    else if (e.shiftKey) return
    else if (STEP[e.code]) step(e.code)
    else if (e.key === 'Escape' || e.code === 'KeyZ') {
      if (!e.repeat) onClose()
    } else if (!PRESSES.has(e.code)) return
    else if (!e.repeat) {
      // A spot is no control: Enter presses the first one in it.
      if (e.code === 'Space' || !(e.target instanceof Element) || !e.target.matches('[data-hero-stop]')) return
      e.target.querySelector<HTMLElement>(PANEL_OPENS)?.click()
    }
    e.preventDefault()
  }
  const onClick = (e: MouseEvent<HTMLElement>) => {
    const link = e.target instanceof Element && own(e.target) && e.target.closest('a[href]')
    if (link && !link.matches('[target="_blank"]') && !e.metaKey && !e.ctrlKey) onClose()
  }
  return createPortal(
    // eslint-disable-next-line jsx-a11y-x/click-events-have-key-events -- the click is a link's own, which Enter presses too
    <motion.div
      ref={root}
      role="dialog"
      aria-label={label}
      data-hero-panel={block}
      tabIndex={-1}
      initial={calm ? { opacity: 0 } : { opacity: 0, y: -6 }}
      animate={calm ? { opacity: 1 } : { opacity: 1, y: 0 }}
      transition={{ duration: 0.14, ease: 'easeOut' }}
      style={place}
      onKeyDown={onKeyDown}
      onClick={onClick}
      className="fixed z-40 flex flex-col rounded-xl border border-line bg-panel shadow-xl shadow-black/40 outline-none"
    >
      <div className="flex flex-none items-center justify-between gap-2 px-3 pt-3">
        <span className="text-label tracking-wide text-mute uppercase">
          {label} <span className="tabular-nums">{count}</span>
        </span>
        <button
          type="button"
          onClick={onClose}
          className="flex h-7 cursor-pointer items-center gap-2 rounded-lg border border-line px-2 text-12 hover:bg-hover focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none"
        >
          <Kbd>z</Kbd> Fold
        </button>
      </div>
      <div
        ref={body}
        className="isolate min-h-0 scroll-py-8 [scrollbar-width:none] overflow-y-auto [&::-webkit-scrollbar]:hidden"
      >
        <TopFade show={top} />
        {/* Under the fades, which have no z-index of their own. */}
        <div className="relative -z-10">{children}</div>
        <BottomFade show={bottom} />
      </div>
    </motion.div>,
    document.body,
  )
}
