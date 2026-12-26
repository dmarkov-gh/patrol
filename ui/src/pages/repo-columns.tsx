import { useState } from 'react'

import {
  filterItems,
  RepoBlocks,
  RepoChips,
  RepoFilterMenu,
  repoHref,
  RepoLineBody,
  repoList,
  repoMeta,
  repoSync,
  SyncButton,
  useRepoFilters,
  type RepoFilter,
} from '../features/repositories'
import { href } from '../lib/route'
import { DeskMenu, recordKey } from '../ui/desk'
import { Empty } from '../ui/section'
import { FindField, pressCap, useSearchBack } from './columns-parts'
import { pageLabel, pageRoute } from './patrol/feature-pages'

import type { RepoFact } from '../api/web'
import type { Board } from '../lib/types'
import type { Column, ColumnKey, ColumnPicks } from '../ui/columns'

const LIST_ID = 'repos'
const LIST_REM = 28
const SYNC = { label: 'Sync' }

type Open = { key: string; near?: DOMRect }

const Meta = ({ f }: { f: RepoFact }) => (
  <span className="flex flex-none items-center gap-2 text-12 text-mute">{repoMeta(f)}</span>
)

function cardColumn(b: Board, name: string, f: RepoFact | undefined, keys: ColumnKey[]): Column {
  const base = { id: 'repo:' + name, name: 'repo', title: name, href: repoHref(name), keys }
  if (!f) return { ...base, body: <Empty>No such repo.</Empty> }
  const { can, why } = repoSync(f)
  return {
    ...base,
    main: ['[data-press="r"] button'],
    head: (
      <div className="flex min-w-0 items-center gap-2 px-3 py-2">
        <h2 title={f.repo} className="min-w-0 truncate text-prose font-medium">
          {f.repo}
        </h2>
        <Meta f={f} />
        <span data-press="r" className="ml-auto flex-none font-sans">
          <SyncButton f={f} cue={recordKey('r')} />
        </span>
      </div>
    ),
    body: (
      <div className="font-sans">
        <RepoBlocks key={f.repo} b={b} f={f} flat />
      </div>
    ),
    keys: [{ letter: 'r', label: 'sync', hint: true, run: () => pressCap('r', SYNC, f.repo) }, ...keys],
    acts: [{ ...SYNC, letter: 'r', cmd: 'repo-sync', args: { path: f.path }, disabled: can ? undefined : why }],
    actsOf: f.repo,
  }
}

type Props = { b: Board | null | undefined; opened?: string; picks: ColumnPicks }

// The repo list and the card of the picked repo as columns; `opened` is the repo the address names. `menu` is the
// open filter's.
export function useRepoColumns({ b, opened, picks }: Props) {
  const [q, setQ] = useState('')
  const [open, setOpen] = useState<Open>()
  const filters = useRepoFilters()
  const listHref = href(...pageRoute('list'))
  const search = useSearchBack(listHref, opened)
  const facts = b?.repo_facts ?? []
  // The repo an address opened stays listed past the filters until they or the search change.
  const narrowed = [filters.sync, filters.kind, q].join('\n')
  const [kept, setKept] = useState<{ repo: string; narrowed: string }>()
  if (opened) {
    if (kept?.repo !== opened || kept.narrowed !== narrowed) setKept({ repo: opened, narrowed })
  } else if (kept && kept.narrowed !== narrowed) setKept(undefined)
  const { shown, bySync, byKind } = repoList(facts, q, filters, opened ?? kept?.repo)
  const byKey: Record<string, RepoFilter> = { s: bySync, g: byKind }

  const filterKey = (letter: string, label: string): ColumnKey => ({
    letter,
    label,
    hint: true,
    run: () => {
      const near = document.querySelector(`[data-repo-filter="${letter}"]`)?.getBoundingClientRect()
      setOpen({ key: letter, near })
    },
  })

  const columns = (keys: ColumnKey[]): Column[] => {
    if (!b) return []
    const picked = opened ?? (shown.find(f => f.repo === picks[LIST_ID]) ?? shown.at(0))?.repo
    const list: Column = {
      id: LIST_ID,
      name: 'repos',
      title: pageLabel('list'),
      href: listHref,
      rem: LIST_REM,
      find: { q, setQ },
      keys: [filterKey('s', 'sync state'), filterKey('g', 'kind'), ...keys],
      head: (
        <>
          <div className="flex min-w-0 items-center pr-3">
            <div className="min-w-0 flex-1">
              <FindField q={q} setQ={setQ} label="Search repo or tag" placeholder="Search repo or tag" />
            </div>
            <span className="flex flex-none items-center gap-1.5 font-sans">
              <RepoChips shown={shown} />
            </span>
          </div>
          <div className="flex min-w-0 flex-wrap items-center gap-2 border-t border-line px-3 py-1.5 font-sans">
            {Object.entries(byKey).map(([letter, filter]) => (
              <span key={letter} data-repo-filter={letter} className="flex items-center gap-1">
                {recordKey(letter)}
                <RepoFilterMenu filter={filter} />
              </span>
            ))}
          </div>
        </>
      ),
      rows: shown.map(f => ({
        key: f.repo,
        title: f.repo,
        href: repoHref(f.repo),
        line: (
          <span className="flex min-w-0 items-center gap-2 border-b border-line px-3 py-1 font-sans">
            <RepoLineBody f={f} b={b} />
          </span>
        ),
      })),
      body: !shown.length && <Empty>{facts.length ? 'No repo matches.' : 'No repos read yet.'}</Empty>,
    }
    // Without a second column the list would be the record block, where `/` finds no search.
    if (picked === undefined)
      return [
        list,
        { id: 'repo:', name: 'repo', title: 'Repo', href: '', keys, body: <Empty>Nothing here now.</Empty> },
      ]
    const back: ColumnKey = { letter: '/', label: 'find', hint: true, run: search }
    const f = facts.find(x => x.repo === picked)
    return [list, cardColumn(b, picked, f, [back, ...keys])]
  }

  const filter = open && byKey[open.key]
  const menu = filter && (
    <DeskMenu
      title={filter.name}
      items={filterItems(filter)}
      near={open.near}
      kept="jksg"
      onClose={() => setOpen(undefined)}
    />
  )
  return { columns, menu }
}
