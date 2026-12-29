import clsx from 'clsx'
import { Command, defaultFilter } from 'cmdk'
import { ChevronDown, HardHat, Settings } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'

import { allTasks, type Link } from '../lib/board'
import { FeatureIcon } from '../pages/patrol/feature-map'
import { pageRoute } from '../pages/patrol/feature-pages'
import { first } from '../pages/steward/shared'
import { go, href, usePanel } from '../lib/route'
import { Dot } from '../ui/marks'
import { BottomFade, TopFade, useEdges } from '../ui/scroll-fade'
import { IntakeDot, NavBadge, StatusDot } from './header'
import { leaveHeld } from './hooks'
import { leaderName } from '../pages/leader/leader'
import { NAV, navIcon, navLabel } from './nav'

import type { Board } from '../lib/types'

const GROUP_HEADING =
  '[&_[cmdk-group-heading]]:px-3 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:pb-1 [&_[cmdk-group-heading]]:text-label [&_[cmdk-group-heading]]:font-semibold [&_[cmdk-group-heading]]:tracking-wide [&_[cmdk-group-heading]]:text-mute [&_[cmdk-group-heading]]:uppercase'
const words = (s: string) => s.toLowerCase().split(/\s+/).filter(Boolean)
const atWordStart = (text: string, w: string) =>
  new RegExp('(^|[^\\p{L}\\p{N}])' + w.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'u').test(text.toLowerCase())
// True when the row's visible label does not fuzzy-match the query.
const hidden = (value: string, search: string) => defaultFilter(value, search) === 0
// Hidden text matches only at a word start; a word-start hit outranks a loose fuzzy label match.
const score = (value: string, search: string, keywords?: string[]) => {
  const have = [value, ...(keywords ?? [])].join(' ')
  const word = words(search).every(w => atWordStart(have, w)) ? 0.5 : 0
  return hidden(value, search) ? word : Math.max(defaultFilter(value, search), word)
}
const ISSUES_SHOWN = 4
// Excerpt words around the first word-start hit, cut at word boundaries.
const around = (text: string, search: string) => {
  const ws = text.split(/\s+/).filter(Boolean)
  const qs = words(search)
  const at = ws.findIndex(w => qs.some(q => atWordStart(w, q)))
  if (at < 0) return null
  let a = at
  let b = at + 1
  const fits = (x: number, y: number) => ws.slice(x, y).join(' ').length <= 70
  for (let grew = true; grew;) {
    grew = false
    if (b < ws.length && fits(a, b + 1)) {
      b++
      grew = true
    }
    if (a > 0 && fits(a - 1, b)) {
      a--
      grew = true
    }
  }
  const [, lead, hit, tail] = /^([^\p{L}\p{N}]*)(.*?)([^\p{L}\p{N}]*)$/u.exec(ws[at]) ?? ['', '', ws[at], '']
  return {
    before: (a > 0 ? '… ' : '') + ws.slice(a, at).join(' ') + ' ' + lead,
    hit,
    after: (tail + ' ' + ws.slice(at + 1, b).join(' ')).trimEnd() + (b < ws.length ? ' …' : ''),
  }
}
const ITEM =
  'flex min-h-9 items-center gap-2.5 px-3 py-2 rounded-lg text-body cursor-pointer data-[selected=true]:bg-hover'

export function Palette({
  open,
  setOpen,
  b,
  link,
}: {
  open: boolean
  setOpen: (o: boolean) => void
  b: Board | null
  link: Link
}) {
  const panel = usePanel()
  const [query, setQuery] = useState('')
  const [expanded, setExpanded] = useState(false)
  const [issuesAll, setIssuesAll] = useState(false)
  const everyone = allTasks(b)
  const progress = b?.groups.find(g => g.name === 'In Progress')?.tasks ?? []
  const [sel, setSel] = useState('')
  const q = query.trim().replace(/^#/, '')
  const issues = b?.steward.issues ?? []
  const issueValue = (i: { id: number; text: string }) => '#' + i.id + ' ' + first(i.text)
  const body = (i: { text: string }) => i.text.split('\n').slice(1).join(' ').trim()
  const kw = (i: { text: string }) => (body(i) ? [body(i)] : undefined)
  const order = new Map(issues.map((i, n) => [issueValue(i), n]))
  // Ties between Issues rows follow issue order; the factor keeps positive scores positive.
  const filter = (value: string, search: string, keywords?: string[]) => {
    if (value === 'show all issues') return Number.MIN_VALUE
    const n = score(value, search, keywords)
    const at = order.get(value)
    return n > 0 && at !== undefined ? n * (1 - at * 1e-6) : n
  }
  const matched = query
    ? issues
        .map((i, n) => ({ i, n, s: filter(issueValue(i), query, kw(i)) }))
        .filter(m => m.s > 0 && (!/^\d+$/.test(q) || String(m.i.id).startsWith(q)))
        .sort((x, y) => y.s - x.s || x.n - y.n)
        .map(m => m.i)
    : []
  const shownIssues = issuesAll ? matched : matched.slice(0, ISSUES_SHOWN)
  const short = !query && !expanded
  const tasks = query ? everyone : progress.slice(0, expanded ? undefined : 4)
  const itemValue = (t: { key: string; summary: string }) => (t.key + ' ' + t.summary).trim()
  const { ref, top, bottom } = useEdges()
  const input = useRef<HTMLInputElement>(null)
  useEffect(() => {
    if (!expanded || !progress[4]) return
    // Runs after cmdk's unmount cleanup reselects the first item.
    const id = requestAnimationFrame(() => setSel(itemValue(progress[4])))
    return () => cancelAnimationFrame(id)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [expanded])
  useEffect(() => {
    if (!issuesAll || !matched[ISSUES_SHOWN]) return
    const id = requestAnimationFrame(() => setSel(issueValue(matched[ISSUES_SHOWN])))
    return () => cancelAnimationFrame(id)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [issuesAll])
  useEffect(() => {
    if (!open) return
    const from = document.activeElement
    return () => {
      setQuery('')
      setExpanded(false)
      setIssuesAll(false)
      setSel('')
      // Radix refocuses on its own timer when the dialog unmounts; this runs after it.
      setTimeout(() => {
        if (from instanceof HTMLElement && from.isConnected) from.focus()
      })
    }
  }, [open])
  const pick =
    (...parts: string[]) =>
    () => {
      setOpen(false)
      if (!leaveHeld(href(...parts))) go(...parts)
    }
  return (
    <Command.Dialog
      open={open}
      onOpenChange={setOpen}
      label="Command palette"
      loop
      filter={filter}
      value={sel}
      onValueChange={v => {
        setSel(v)
        requestAnimationFrame(() => {
          const el = document.querySelector<HTMLElement>('[cmdk-item][data-selected=true]')
          const list = el?.closest<HTMLElement>('[cmdk-list]')
          if (el && list && list.querySelector('[cmdk-item]') === el) list.scrollTop = 0
        })
      }}
      overlayClassName="fixed inset-0 z-50 bg-black/30 backdrop-blur-[2px]"
      contentClassName={clsx(
        'fixed top-[14vh] left-1/2 z-50 -translate-x-1/2 overflow-hidden rounded-xl border border-line bg-panel shadow-2xl shadow-black/20',
        panel ? 'w-[min(414px,calc(100vw-1rem))]' : 'w-[38rem] max-w-[calc(100vw-1rem)]',
      )}
    >
      <Command.Input
        ref={input}
        value={query}
        onValueChange={v => {
          setQuery(v)
          setIssuesAll(false)
        }}
        placeholder="Go to a task, a view, or run a command…"
        className="h-12 w-full border-b border-line bg-transparent px-4 text-14 outline-none"
      />
      <Command.List ref={ref} className={(panel ? 'max-h-[60vh]' : 'max-h-[70vh]') + ' scroll-py-8 overflow-auto'}>
        <TopFade show={top} />
        <div className="p-1.5">
          <Command.Empty className="px-3 py-6 text-center text-faint">Nothing found.</Command.Empty>
          <Command.Group heading="Go" className={GROUP_HEADING}>
            {NAV.map(n => {
              const Icon = navIcon(n, b)
              return (
                <Command.Item
                  key={n.id}
                  value={'go ' + navLabel(n) + ' ' + n.id + (n.leader && b ? ' ' + leaderName(b, n.leader) : '')}
                  onSelect={pick(n.id)}
                  className={ITEM}
                >
                  <Icon className="size-4 text-mute" />
                  {navLabel(n)}
                  <span className="ml-auto flex items-center gap-2">
                    {n.leader ? <IntakeDot b={b} leader={n.leader} /> : <StatusDot b={b} id={n.id} link={link} />}
                    <NavBadge b={b} id={n.id} />
                  </span>
                </Command.Item>
              )
            })}
            {query &&
              (b?.features ?? []).map(f => (
                <Command.Item
                  key={f.name}
                  value={'go feature ' + f.name}
                  onSelect={pick('patrol', 'feature', f.name)}
                  className={ITEM}
                >
                  <FeatureIcon f={f} className="size-4 text-mute" />
                  {f.name}
                </Command.Item>
              ))}
          </Command.Group>
          <Command.Group heading="My tasks" className={GROUP_HEADING}>
            {tasks.map(t => (
              <Command.Item key={t.key} value={itemValue(t)} onSelect={pick('task', t.key)} className={ITEM}>
                <span className="flex size-4 flex-none items-center justify-center">
                  <Dot tone={t.tone} />
                </span>
                <span className="flex-none font-mono text-12 whitespace-nowrap text-mute">{t.key}</span>
                <span className="truncate" title={t.summary}>
                  {t.summary}
                </span>
              </Command.Item>
            ))}
            {short && progress.length > 4 && (
              <Command.Item
                value="show all tasks"
                onMouseDown={e => e.preventDefault()}
                onSelect={() => {
                  setExpanded(true)
                  input.current?.focus()
                }}
                className={ITEM}
              >
                <ChevronDown className="size-4 text-mute" />
                Show all {progress.length}
              </Command.Item>
            )}
          </Command.Group>
          {matched.length > 0 && (
            <Command.Group heading="Issues" className={GROUP_HEADING}>
              {shownIssues.map(i => {
                const value = issueValue(i)
                const line = body(i) && !words(query).some(w => atWordStart(value, w)) ? around(body(i), query) : null
                return (
                  <Command.Item
                    key={i.id}
                    value={value}
                    keywords={kw(i)}
                    onSelect={pick('issues', 'issue', String(i.id))}
                    className={ITEM + ' !items-start'}
                  >
                    <span className="flex h-[19px] flex-none items-center">
                      <HardHat className="size-4 text-mute" />
                    </span>
                    <span className="flex h-[19px] min-w-[4ch] flex-none items-center font-mono text-12 whitespace-nowrap text-mute">
                      #{i.id}
                    </span>
                    <span className="min-w-0">
                      <span className="block truncate" title={first(i.text)}>
                        {first(i.text)}
                      </span>
                      {line && (
                        <span className="line-clamp-2 text-meta text-mute">
                          {line.before}
                          <span className="text-fg">{line.hit}</span>
                          {line.after}
                        </span>
                      )}
                    </span>
                  </Command.Item>
                )
              })}
              {!issuesAll && matched.length > ISSUES_SHOWN && (
                <Command.Item
                  value="show all issues"
                  forceMount
                  onMouseDown={e => e.preventDefault()}
                  onSelect={() => {
                    setIssuesAll(true)
                    input.current?.focus()
                  }}
                  className={ITEM}
                >
                  <ChevronDown className="size-4 text-mute" />
                  Show all {matched.length}
                </Command.Item>
              )}
            </Command.Group>
          )}
          <Command.Group heading="Settings" className={GROUP_HEADING}>
            <Command.Item
              value="settings config theme dark light system"
              onSelect={pick(...pageRoute('settings'))}
              className={ITEM}
            >
              <Settings className="size-4 text-mute" />
              Settings
            </Command.Item>
          </Command.Group>
        </div>
        <BottomFade show={bottom} />
      </Command.List>
    </Command.Dialog>
  )
}
