import { useEffect, useEffectEvent, useState } from 'react'

import { DeskFooter, DeskMenu, type DeskAct } from '../ui/desk'
import { FOCUSABLE } from '../ui/desk-keys'
import { focusedBlock, pageBlocks, pageKeys, useFocusedBlock, type At } from './blocks'
import { visible } from './hooks'
import { unavailable, useKeyEcho } from './key-echo'
import { KeySection } from './keys'
import { itemsOf, menuOf, numbered, pageActs, reachOf } from './page-acts'
import { topHint, walkEsc, walkHint, type Walk } from './walk'

import type { ActList } from '../ui/menu'

const titleButtons = () => document.querySelector<HTMLElement>('[data-page-block="hero"] [data-key-acts]')

// The framed hero's actions, by its title buttons.
export function HeroMenu({ acts, route, onClose }: { acts: ActList; route: string[]; onClose: () => void }) {
  const [{ items, near }] = useState(() => {
    const bar = titleButtons()
    const buttons = [...(bar?.querySelectorAll<HTMLElement>(FOCUSABLE) ?? [])]
    return { items: numbered(itemsOf(acts, route, buttons)), near: bar?.getBoundingClientRect() }
  })
  return <DeskMenu title="Actions" items={items} near={near} inset={0} onClose={onClose} onBlocked={blocked} />
}

const blocked = (why: string) => unavailable(why)

const STRIP = 36

// The title's buttons, or the visible top of a block.
function nearOf(name?: string): DOMRect | undefined {
  const block = pageBlocks().find(b => b.name === name)?.el
  const main = document.querySelector('main')
  if (!block || block.matches('[data-page-block="hero"], [data-page-head]'))
    return (block ?? main)?.querySelector('[data-key-acts]')?.getBoundingClientRect()
  const box = block.getBoundingClientRect()
  const view = main?.getBoundingClientRect() ?? box
  const top = Math.min(Math.max(box.top, view.top), Math.max(view.top, view.bottom - STRIP))
  return new DOMRect(box.left, top, box.width, STRIP)
}

const NONE: DeskAct = { label: 'No actions here', disabled: 'Nothing on this page can be pressed' }

type PageMenuProps = {
  acts: ActList // what the page's title reports
  route: string[]
  all: boolean // every action of the page, found by its words
  onAll: () => void
  onClose: () => void
}

// The actions of the framed block and of the page's title, on a page without a desk.
export function PageMenu({ acts, route, all, onAll, onClose }: PageMenuProps) {
  const [{ every, items, near }] = useState(() => {
    const at = focusedBlock()
    const found = pageActs(acts, route)
    const menu = menuOf(found, at?.name)
    const twice = (label: string) => found.filter(a => a.label === label).length > 1
    return {
      every: found.map((a): DeskAct => (a.block && twice(a.label) ? { ...a, label: `${a.label} · ${a.block}` } : a)),
      items: numbered(menu),
      near: nearOf(at?.name),
    }
  })
  if (all)
    return (
      <DeskMenu
        key="all"
        title="All actions"
        items={every.length ? every : [NONE]}
        search
        onClose={onClose}
        onBlocked={blocked}
      />
    )
  const more: DeskAct | false = every.length > items.length && { label: 'All actions', letter: ':', onSelect: onAll }
  return (
    <DeskMenu
      key="block"
      title="Actions"
      items={items.length ? [...items, more] : [NONE]}
      near={near}
      inset={0}
      onClose={onClose}
      onBlocked={blocked}
    />
  )
}

type Reported = { acts: () => ActList; route: string[] }

// Whether the page has more actions than the menu of the focused block, and a search.
function useDrawn({ acts, route }: Reported, block?: string) {
  const [more, setMore] = useState(false)
  const [search, setSearch] = useState(false)
  const read = useEffectEvent(() => {
    const all = pageActs(acts(), route)
    setMore(all.length > menuOf(all, block).length)
    setSearch(visible('main [data-page-search]').length > 0)
  })
  useEffect(() => {
    // Not an animation frame: a hidden browser may deliver none.
    let queued = false
    let gone = false
    const look = () => {
      if (queued) return
      queued = true
      queueMicrotask(() => {
        queued = false
        if (!gone) read()
      })
    }
    const drawn = new MutationObserver(look)
    drawn.observe(document.querySelector('main') ?? document.body, { childList: true, subtree: true })
    look()
    return () => {
      drawn.disconnect()
      gone = true
    }
  }, [block])
  return { more, search }
}

type PageFooterProps = Reported & {
  walk: Walk
  page: string
  to: string // where Esc from the top goes
  onActs: (all: boolean) => void
  onUp: () => void
  onKeys: () => void
}

// The last line of a page without a desk.
export function PageFooter({ walk, page, to, onActs, onUp, onKeys, ...reported }: PageFooterProps) {
  const at = useFocusedBlock()
  const drawn = useDrawn(reported, at?.name)
  const keys = pageKeys(at, { ...drawn, to, onActs, onUp })
  const escKeys = walk.on ? [...keys.filter(k => k.keys !== 'esc'), walkEsc(walk)] : keys
  return (
    <div role="presentation" className="px-3 font-mono" onMouseDown={e => e.preventDefault()}>
      <DeskFooter
        block={at?.name ?? page}
        keys={[...escKeys, topHint(walk)]}
        mark={walkHint(walk)}
        echo={useKeyEcho()}
        onKeys={onKeys}
      />
    </div>
  )
}

// Every action of the page with the keys that reach it. `at`: where the focus was before the list opened.
export function PageKeys({ acts, route, at }: Reported & { at?: At }) {
  const [rows] = useState(() => {
    const all = pageActs(acts(), route)
    return all.map(a => ({ label: a.label, ...reachOf(all, a, at) }))
  })
  return (
    <KeySection
      title="Actions"
      keys={rows.map(({ label, block, keys }) => [
        block ? (
          <span key="keys" className="flex gap-1" title={`${block} ${keys}`}>
            <span className="min-w-0 truncate">{block}</span>
            <span className="flex-none">{keys}</span>
          </span>
        ) : (
          keys
        ),
        label,
      ])}
    />
  )
}
