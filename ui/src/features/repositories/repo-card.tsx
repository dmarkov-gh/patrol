import type { ReactNode } from 'react'

import clsx from 'clsx'
import { Check, Copy, Eye, FolderGit2, GitBranch, GitPullRequest, RefreshCw, Sparkles } from 'lucide-react'
import { createContext, useContext } from 'react'

import {
  Age,
  Cmd,
  COLUMNS,
  copyToClipboard,
  Empty,
  HeadChips,
  href,
  Md,
  mrIid,
  mrRef,
  PageHead,
  pageRoute,
  reposOf,
  reviewCard,
  Tag,
  ToneText,
  useBoard,
  useCopied,
  usePanel,
} from '../../sdk'
import { emptyEntry, repoHref, repoWork, syncParts, syncTone } from './repos'

import type { Board, InstructionRow, ItemView, MRRow, RepoFact, WorktreeFact, WorktreeSetupFact } from '../../sdk'

const DASH = '—'
const SPACE = /\s/

// Blocks in a column: no cards, a line between them, tighter rows.
const Flat = createContext(false)

const useRowPad = () => (useContext(Flat) ? 'py-1' : 'py-2')

function Block({ title, count, children }: { title: string; count?: number; children: ReactNode }) {
  const panel = usePanel()
  const flat = useContext(Flat)
  return (
    <section
      data-sub-block={title}
      className={clsx(
        'flex min-w-0 flex-col',
        !panel && !flat && 'card overflow-hidden',
        flat && 'border-b border-line last:border-b-0',
      )}
    >
      <h2
        className={clsx(
          'border-b border-line px-3 text-label font-semibold tracking-wide text-mute uppercase',
          flat ? 'py-1' : 'pt-3 pb-1.5',
        )}
      >
        {title}
        {count !== undefined && <span className="ml-2 normal-case tabular-nums">{count}</span>}
      </h2>
      {children}
    </section>
  )
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  const pad = useRowPad()
  return (
    <div className={clsx('flex min-w-0 gap-3 border-b border-line px-3 text-body last:border-b-0', pad)}>
      <div className="w-24 flex-none text-mute">{label}</div>
      <div className="min-w-0 flex-1 break-words">{children}</div>
    </div>
  )
}

const Mono = ({ children }: { children: ReactNode }) => <span className="font-mono">{children}</span>

function CopyError({ text }: { text: string }) {
  const [copied, flash] = useCopied()
  return (
    <button
      type="button"
      aria-label="Copy"
      data-page-act
      onClick={() => void copyToClipboard(text, flash)}
      className="inline-flex h-7 flex-none cursor-pointer items-center gap-1.5 rounded-lg border border-line bg-panel px-2.5 text-12 hover:bg-hover"
    >
      {copied ? <Check className="size-3.5 text-done" /> : <Copy className="size-3.5" />}
      {copied ? 'Copied' : 'Copy'}
    </button>
  )
}

function Checkout({ f }: { f: RepoFact }) {
  const broken = !!f.error
  const none = broken || f.no_checkout
  return (
    <Block title="Checkout">
      <Field label="Default">{none || !f.default ? DASH : <Mono>{f.default}</Mono>}</Field>
      <Field label="Current">{none || !f.branch ? DASH : <Mono>{f.branch}</Mono>}</Field>
      <Field label="Sync">
        <span className="flex flex-wrap gap-1.5">
          {syncParts(f).map(s => (
            <Tag key={s} tone={syncTone(s)}>
              {s}
            </Tag>
          ))}
        </span>
      </Field>
      <Field label="Path">
        <Mono>{f.path}</Mono>
        {f.no_checkout && <span className="text-mute"> missing</span>}
      </Field>
      {broken && (
        <div
          role="alert"
          className="t-fail m-3 flex items-start gap-3 rounded-lg border border-[var(--t)]/40 px-3 py-2 text-12"
        >
          <span className="min-w-0 flex-1 font-mono break-words">
            <span className="font-sans font-medium text-[var(--t)]">Error</span> · {f.error}
          </span>
          <CopyError text={f.error ?? ''} />
        </div>
      )}
    </Block>
  )
}

function Chips({ items, mono }: { items: string[]; mono?: boolean }) {
  return (
    <span className="flex flex-wrap gap-1.5">
      {items.map(i => (
        <Tag key={i} mono={mono}>
          {i}
        </Tag>
      ))}
    </span>
  )
}

function About({ f }: { f: RepoFact }) {
  return (
    <Block title="About">
      <Field label="Kind">{f.kind || DASH}</Field>
      <Field label="Tags">{f.tags.length ? <Chips items={f.tags} /> : 'none'}</Field>
      {!f.registered && (
        <div className="px-3 py-2 text-body text-mute">
          No entry in <Mono>local/repositories.yaml</Mono>.
        </div>
      )}
      {emptyEntry(f) && (
        <div className="px-3 py-2 text-body text-mute">
          The entry in <Mono>local/repositories.yaml</Mono> is <Mono>{'{}'}</Mono>: no description, kind or limits.
        </div>
      )}
      {f.registered && !emptyEntry(f) && (
        <>
          {f.description && <Field label="Description">{f.description}</Field>}
          <Field label="Depends">
            {f.depends.length ? (
              <span className="flex flex-wrap gap-x-3 gap-y-1">
                {f.depends.map(d => (
                  <a key={d} href={repoHref(d)} className="font-mono text-accent hover:underline">
                    {d}
                  </a>
                ))}
              </span>
            ) : (
              'none'
            )}
          </Field>
          {f.limits.length > 0 && (
            <Field label="Limits">
              <ul className="list-disc pl-4">
                {f.limits.map(l => (
                  <li key={l}>{l}</li>
                ))}
              </ul>
            </Field>
          )}
          {f.notes && (
            <Field label="Notes">
              <Md>{f.notes}</Md>
            </Field>
          )}
        </>
      )}
    </Block>
  )
}

const basename = (path: string) => path.split('/').filter(Boolean).at(-1) ?? path

// Who owns a worktree: the part, issue, review or task, each a link to its page.
function Owner({ b, w }: { b: Board; w: WorktreeFact }) {
  const link = (to: string, text: string) => (
    <a href={to} className="font-mono text-accent hover:underline">
      {text}
    </a>
  )
  const task = w.task ? <> · task {link(href('task', w.task), w.task)}</> : null
  switch (w.owner) {
    case 'part':
      return (
        <>
          part {w.task ? link(href('task', w.task, 'part', w.ref), '#' + w.ref) : '#' + w.ref}
          {task}
        </>
      )
    case 'issue':
      return <>issue {link(href('issues', 'issue', w.ref), '#' + w.ref)}</>
    case 'review': {
      const card = reviewCard(b, w.ref)
      return <>review {link(href('reviews', w.ref), card ? mrRef(card) : '#' + w.ref)}</>
    }
    case 'task':
      return <>task {link(href('task', w.ref), w.ref)}</>
    default:
      return <>no owner</>
  }
}

function Worktrees({ b, f }: { b: Board; f: RepoFact }) {
  const pad = useRowPad()
  return (
    <Block title="Worktrees" count={f.worktrees.length}>
      {f.worktrees.map(w => (
        <div
          key={w.path}
          className={clsx('flex min-w-0 items-start gap-2 border-b border-line px-3 last:border-b-0', pad)}
        >
          <GitBranch className="mt-0.5 size-4 flex-none text-mute" />
          <div className="min-w-0 flex-1">
            <div className="truncate font-mono text-14" title={w.path}>
              {w.branch && w.branch !== 'DETACHED' ? w.branch : basename(w.path)}
            </div>
            <div className="text-12 break-words text-mute">
              <Owner b={b} w={w} />
              {w.devkube && (
                <>
                  {' · devkube '}
                  <Tag tone="work">{w.devkube}</Tag>
                </>
              )}
            </div>
          </div>
        </div>
      ))}
      {!f.worktrees.length && <Empty compact>No worktrees</Empty>}
    </Block>
  )
}

type RowProps = { to: string; icon: ReactNode; title: ReactNode; children: ReactNode }

function Row({ to, icon, title, children }: RowProps) {
  const pad = useRowPad()
  return (
    <a
      href={to}
      className={clsx('flex min-w-0 items-start gap-2 border-b border-line px-3 last:border-b-0 hover:bg-hover', pad)}
    >
      <span className="mt-0.5 flex-none text-mute">{icon}</span>
      <span className="min-w-0 flex-1">
        <span className="block text-14 break-words">{title}</span>
        <span className="block text-12 break-words text-mute">{children}</span>
      </span>
    </a>
  )
}

const mrTitle = (m: MRRow) => `${/^!\d+/.exec(m.name)?.[0] ?? '!' + (mrIid(m.url) ?? '')} ${m.title}`

function Mrs({ b, f }: { b: Board; f: RepoFact }) {
  const { mrs, reviews } = repoWork(b, f.repo)
  const column = (c: ItemView) => COLUMNS.find(([k]) => k === c.column)?.[1].toLowerCase() ?? c.state
  return (
    <Block title="MRs and reviews" count={mrs.length + reviews.length}>
      {mrs.map(m => (
        <Row
          key={m.url}
          to={m.key ? href('task', m.key) : m.url}
          icon={<GitPullRequest className="size-4" />}
          title={mrTitle(m)}
        >
          {m.key && (
            <>
              task <span className="font-mono">{m.key}</span> ·{' '}
            </>
          )}
          <ToneText tone={m.tone}>{m.badge}</ToneText>
        </Row>
      ))}
      {reviews.map(c => (
        <Row
          key={c.id}
          to={href('reviews', String(c.id))}
          icon={<Eye className="size-4" />}
          title={`${mrRef(c)} ${c.title}`}
        >
          review · {column(c)}
        </Row>
      ))}
      {!mrs.length && !reviews.length && <Empty compact>No open MRs or reviews</Empty>}
    </Block>
  )
}

// An instruction is open for the repo while it is not off and the repo's mark is not done.
const openFor = (w: InstructionRow, repo: string) =>
  w.state !== 'off' && !!w.marks?.some(m => m.repo === repo && !m.done)

function Instructions({ b, f }: { b: Board; f: RepoFact }) {
  const list = b.instructions.filter(w => openFor(w, f.repo))
  return (
    <Block title="Instructions" count={list.length}>
      {list.map(w => (
        <Row
          key={w.id}
          to={href(...pageRoute('instructions')) + '#instruction-' + w.id}
          icon={<Sparkles className="size-4" />}
          title={
            <>
              <span className="font-mono text-accent">#{w.id}</span> {w.text}
            </>
          }
        >
          <span className="flex flex-wrap gap-1.5">
            {reposOf(w).map(r => (
              <Tag key={r} mono>
                {r}
              </Tag>
            ))}
          </span>
        </Row>
      ))}
      {!list.length && <Empty compact>No open repo instructions</Empty>}
    </Block>
  )
}

function Source({ from }: { from: string }) {
  return <Tag tone={from === 'repo' ? 'work' : undefined}>{from}</Tag>
}

function Setup({ s }: { s: WorktreeSetupFact }) {
  const none = <span className="text-mute">none</span>
  return (
    <Block title="Worktree setup">
      <Field label="Copy">
        <span className="flex flex-wrap items-center gap-1.5">
          {s.copy.length ? <Chips items={s.copy} mono /> : none}
          <Source from={s.copy_from} />
        </span>
      </Field>
      <Field label="Setup">
        <span className="flex flex-wrap items-center gap-1.5">
          {s.setup.length ? <Tag mono>{s.setup.join(' ')}</Tag> : none}
          <Source from={s.setup_from} />
        </span>
      </Field>
      <Field label="After">
        <span className="flex flex-wrap items-center gap-1.5">
          {s.after ? <Tag mono>{s.after}</Tag> : none}
          <Source from={s.after_from} />
        </span>
      </Field>
    </Block>
  )
}

// Sync runs on the checkout's path, which patrol lists only for a checkout that read.
export function repoSync(f: RepoFact): { can: boolean; why: string } {
  const no = (why: string) => ({ can: false, why })
  if (f.no_checkout) return no('No checkout to sync')
  if (f.error) return no('The checkout did not read')
  if (f.repo === 'patrol') return no('Patrol syncs itself on restart')
  if (SPACE.test(f.path)) return no('A path with a space cannot be synced')
  return { can: true, why: 'Fetch and fast-forward the checkout' }
}

export function SyncButton({ f, cue }: { f: RepoFact; cue?: ReactNode }) {
  const { can, why } = repoSync(f)
  return (
    <Cmd
      cmd="repo-sync"
      args={{ path: f.path }}
      label="Sync"
      icon={<RefreshCw className="size-3.5" />}
      title={why}
      disabled={!can}
      inert={!can}
      cue={cue}
    />
  )
}

// The sync word and the age of the read, beside the repo's name.
export function repoMeta(f: RepoFact): ReactNode[] {
  const [first] = syncParts(f)
  return [
    <ToneText key="s" tone={syncTone(first)}>
      {first}
    </ToneText>,
    f.at > 0 && <Age key="a" epoch={f.at} />,
  ]
}

export function RepoBlocks({ b, f, flat = false }: { b: Board; f: RepoFact; flat?: boolean }) {
  return (
    <Flat.Provider value={flat}>
      <Checkout f={f} />
      <About f={f} />
      <Worktrees b={b} f={f} />
      <Mrs b={b} f={f} />
      <Instructions b={b} f={f} />
      {f.setup && <Setup s={f.setup} />}
    </Flat.Provider>
  )
}

export function RepoCard({ repo }: { repo: string }) {
  const b = useBoard()
  const panel = usePanel()
  if (!b) return null
  const f = (b.repo_facts ?? []).find(x => x.repo === repo)
  if (!f)
    return (
      <div className="flex min-w-0 flex-col">
        <div className={clsx(panel && 'px-3 pt-2')}>
          <PageHead title={repo} icon={FolderGit2} />
        </div>
        <Empty>No such repo.</Empty>
      </div>
    )
  return (
    <div className="flex min-w-0 flex-col">
      <div className={clsx(panel && 'px-3 pt-2')}>
        <PageHead
          title={<span className="font-mono">{f.repo}</span>}
          icon={FolderGit2}
          meta={<HeadChips items={repoMeta(f)} />}
          right={<SyncButton f={f} />}
        />
      </div>
      <div className={clsx('flex min-w-0 flex-col', !panel && 'gap-3')}>
        <RepoBlocks b={b} f={f} />
      </div>
    </div>
  )
}
