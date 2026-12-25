import clsx from 'clsx'
import { ChevronRight, FolderGit2, Search } from 'lucide-react'
import { useState } from 'react'

import {
  Empty,
  HeadChips,
  href,
  Menu,
  MENU_BTN,
  MenuLabel,
  plural,
  PageHead,
  pageLabel,
  pageRoute,
  partOpen,
  reviewCards,
  Tag,
  ToneText,
  useBoard,
  usePanel,
  usePersistent,
} from '../../sdk'

import type { Board, ItemView, MRRow, RepoFact, Tone } from '../../sdk'

export type Sync = 'error' | 'no checkout' | 'dirty' | 'off default' | `behind ${number}` | 'synced'

// What is off with the checkout, the worst first; `synced` when nothing is.
export function syncParts(f: RepoFact): Sync[] {
  if (f.error) return ['error']
  if (f.no_checkout) return ['no checkout']
  const parts: Sync[] = []
  if (f.dirty) parts.push('dirty')
  if (f.off_default) parts.push('off default')
  if (f.behind > 0) parts.push(`behind ${f.behind}`)
  return parts.length ? parts : ['synced']
}

export const syncOf = (f: RepoFact): Sync => syncParts(f)[0]

export const syncTone = (s: Sync): Tone => {
  if (s === 'error') return 'fail'
  if (s === 'dirty' || s === 'off default') return 'you'
  if (s === 'synced') return 'done'
  return 'idle'
}

const toCheck = (f: RepoFact) => !f.error && !f.no_checkout && (f.dirty || f.off_default || f.behind > 0)

const repoPath = (repo: string) => repo.split('/')

export const repoHref = (repo: string) => href(...pageRoute('list', ...repoPath(repo)))

// The open MRs and reviews whose target is the repo.
export function repoWork(b: Board, repo: string): { mrs: MRRow[]; reviews: ItemView[] } {
  return {
    mrs: b.mrs.filter(m => m.repo === repo),
    reviews: reviewCards(b).filter(c => c.repo === repo && partOpen(c)),
  }
}

// A registered repo whose entry holds nothing: `{}`.
export const emptyEntry = (f: RepoFact) =>
  f.registered && !f.kind && !f.tags.length && !f.description && !f.limits.length && !f.depends.length && !f.notes

function brief(facts: RepoFact[]) {
  return { error: facts.filter(f => f.error).length, check: facts.filter(toCheck).length }
}

function branchText(f: RepoFact): string {
  if (f.no_checkout) return 'no checkout'
  if (f.error) return ''
  return f.off_default && f.branch ? `${f.branch} (default ${f.default})` : f.branch
}

function treesText(f: RepoFact): string {
  if (f.worktrees.length) return plural(f.worktrees.length, 'worktree')
  return f.no_checkout ? '' : 'no worktrees'
}

function RepoLine({ f, mrs }: { f: RepoFact; mrs: number }) {
  const panel = usePanel()
  const sync = syncOf(f)
  const line = [
    f.kind || '—',
    branchText(f),
    treesText(f),
    mrs ? plural(mrs, 'MR') : '',
    emptyEntry(f) ? 'no facts' : '',
  ].filter(Boolean)
  return (
    <a
      data-list-row
      href={repoHref(f.repo)}
      className={clsx(
        'flex min-w-0 items-center border-t border-line first:border-t-0 hover:bg-hover',
        panel ? 'gap-2 px-3 py-2' : 'gap-3 px-4 py-2.5',
      )}
    >
      <FolderGit2 className="size-4 flex-none text-mute" />
      <span className="min-w-0 flex-1">
        <span className="block truncate font-mono text-14">{f.repo}</span>
        <span className="block text-12 break-words text-mute">{line.join(' · ')}</span>
      </span>
      <Tag tone={syncTone(sync)}>{sync}</Tag>
      <ChevronRight className="size-3.5 flex-none text-faint" />
    </a>
  )
}

const ALL = '*'
const NO_KIND = '-'
const SYNCS = ['synced', 'dirty', 'off default', 'behind', 'error', 'no checkout']
const SHOWN = 8

const matchSync = (f: RepoFact, sync: string) =>
  sync === ALL || syncParts(f).some(s => (sync === 'behind' ? s.startsWith('behind') : s === sync))

const matchKind = (f: RepoFact, kind: string) => kind === ALL || (f.kind || NO_KIND) === kind

const matchText = (f: RepoFact, q: string) => {
  const needle = q.trim().toLowerCase()
  return !needle || [f.repo, ...f.tags].some(s => s.toLowerCase().includes(needle))
}

export function ReposList() {
  const b = useBoard()
  const [q, setQ] = useState('')
  const [sync, setSync] = usePersistent<string>('patrol:repos:sync', ALL)
  const [kind, setKind] = usePersistent<string>('patrol:repos:kind', ALL)
  const [more, setMore] = useState(false)
  const panel = usePanel()
  if (!b) return null
  const facts = b.repo_facts ?? []
  const pass = (f: RepoFact, skip?: string) =>
    (skip === 'sync' || matchSync(f, sync)) && (skip === 'kind' || matchKind(f, kind)) && matchText(f, q)
  const shown = facts.filter(f => pass(f))
  const visible = more ? shown : shown.slice(0, SHOWN)
  const { error, check } = brief(shown)
  const kinds = [...new Set(facts.map(f => f.kind || NO_KIND))].sort()
  const menu = (name: string, value: string, set: (v: string) => void, options: [string, string, number][]) => (
    <Menu
      title={name}
      labelled
      align="start"
      triggerClass={clsx(MENU_BTN, 'w-32')}
      trigger={<MenuLabel name={name} value={options.find(o => o[0] === value)?.[1] ?? 'All'} />}
      items={options.map(([v, label, n]) => ({
        label: `${label} ${n}`,
        checked: value === v,
        radio: true,
        onSelect: () => set(v),
      }))}
    />
  )
  return (
    <div id="patrol-repos" className="flex min-w-0 flex-col">
      <div className={clsx(panel && 'px-3 pt-2')}>
        <PageHead
          title={pageLabel('list')}
          meta={
            <HeadChips
              items={[
                error > 0 && (
                  <ToneText key="error" tone="fail">
                    {error} error
                  </ToneText>
                ),
                check > 0 && (
                  <ToneText key="check" tone="you">
                    {check} to check
                  </ToneText>
                ),
                `${shown.length} repos`,
              ]}
            />
          }
        />
      </div>
      <div className="flex min-w-0 flex-col gap-3">
        <div data-sub-block="Filters" className={clsx('flex min-w-0 flex-wrap items-center gap-2', panel && 'px-3')}>
          <div className="relative max-w-60 min-w-32 flex-1">
            <Search className="absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-faint" />
            <input
              value={q}
              onChange={e => setQ(e.target.value)}
              placeholder="Search repo or tag"
              aria-label="Search repo or tag"
              type="search"
              data-page-search
              className="h-7 w-full rounded-lg border border-line bg-panel pr-2 pl-8 text-body outline-none focus:border-accent/60"
            />
          </div>
          {menu('Sync', sync, setSync, [
            [ALL, 'All', facts.filter(f => pass(f, 'sync')).length],
            ...SYNCS.map((s): [string, string, number] => [
              s,
              s,
              facts.filter(f => pass(f, 'sync') && matchSync(f, s)).length,
            ]),
          ])}
          {menu('Kind', kind, setKind, [
            [ALL, 'All', facts.filter(f => pass(f, 'kind')).length],
            ...kinds.map((k): [string, string, number] => [
              k,
              k === NO_KIND ? '—' : k,
              facts.filter(f => pass(f, 'kind') && matchKind(f, k)).length,
            ]),
          ])}
        </div>
        <div data-sub-block="Repos" className={clsx('flex flex-col', !panel && 'card overflow-hidden')}>
          {visible.map(f => (
            <RepoLine key={f.repo} f={f} mrs={Object.values(repoWork(b, f.repo)).reduce((n, l) => n + l.length, 0)} />
          ))}
          {shown.length > visible.length && (
            <button
              type="button"
              onClick={() => setMore(true)}
              className="cursor-pointer border-t border-line px-3 py-2.5 text-left text-body text-accent hover:bg-hover"
            >
              Show more {shown.length - visible.length}
            </button>
          )}
          {shown.length === 0 && <Empty>{facts.length ? 'No repo matches.' : 'No repos read yet.'}</Empty>}
        </div>
      </div>
    </div>
  )
}
