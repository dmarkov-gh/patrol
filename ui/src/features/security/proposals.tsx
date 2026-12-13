import { Check, X } from 'lucide-react'
import { Fragment } from 'react'

import { actorOf, Age, Cmd, patchCounts, Tag, useBoard, useHeldCommand, DiffCounts as Counts } from '../../sdk'

import type { Board, Diff, Proposal, TaskDetail } from '../../sdk'

export const isOpen = (p: Proposal) => p.state === 'open'

export const openProposals = (detail?: TaskDetail | null) => (detail?.proposals ?? []).filter(isOpen)

export const boardProposals = (b?: Board | null, owner?: string) =>
  (b?.proposals ?? []).filter(p => !owner || p.owner === owner)

const repoName = (repo: string) => repo.slice(repo.lastIndexOf('/') + 1)

// Where the file goes and how it comes back: a commit in a git repo, or a .bak beside a file outside git.
export function targetLabel(p: Proposal): { text: string; tip: string } {
  switch (p.target) {
    case 'repo':
      return { text: 'git · ' + repoName(p.repo ?? '') + ' ⎇ ' + p.branch, tip: 'Apply commits it in the worktree' }
    case 'lane':
      return { text: 'git · patrol', tip: 'Lands with the issue as part of its commit' }
    case 'local':
      return { text: 'git · local', tip: 'Apply commits it in the local/ repo' }
    default:
      return globalFile(p)
        ? { text: 'no git · .bak · global', tip: 'Claude config for every session; Apply keeps the old file as .bak' }
        : { text: 'no git · .bak', tip: 'Apply checks it and keeps the old file as .bak' }
  }
}

const globalFile = (p: Proposal) => p.path.startsWith('~/.claude')

export function TargetTag({ p }: { p: Proposal }) {
  const { text, tip } = targetLabel(p)
  return (
    <Tag mono title={tip} tone={globalFile(p) ? 'fail' : undefined}>
      {text}
    </Tag>
  )
}

export const proposalDiff = (p: Proposal): Diff => ({
  repo: p.repo ?? p.target,
  branch: p.branch ?? '',
  base: '',
  scope: 'branch',
  commits: [],
  dirty: false,
  untracked: [],
  patch: p.patch ?? '',
})

export function ProposalCounts({ p }: { p: Proposal }) {
  const { add, del } = patchCounts(p.patch ?? '')
  return <Counts add={add} del={del} className="flex-none" />
}

function applyConfirm(p: Proposal) {
  if (p.delete) return p.stale ? 'The file changed since; delete ' + p.path + '?' : 'Delete ' + p.path + '?'
  return p.stale ? 'The file changed since; write ' + p.path + ' over it?' : 'Write ' + p.path + '?'
}

// patrol's reason for an Apply or Reject that failed after the POST, until the board drops it.
function ProposalError({ id }: { id: number }) {
  const failed = useBoard()?.commands?.find(
    c => c.state === 'failed' && c.target === String(id) && c.cmd.startsWith('proposal-') && !!c.error,
  )
  if (!failed) return null
  return (
    <span role="alert" className="tone t-fail min-w-0 text-[12.5px] break-words">
      {failed.cmd} failed: {failed.error}
    </span>
  )
}

// Apply sends the hash of the file the page showed, so a file changed since is refused instead of overwritten.
export function ProposalActions({ p }: { p: Proposal }) {
  const hold = useHeldCommand('proposal:' + p.id, String(p.id))
  if (!isOpen(p)) return null
  const apply = { id: p.id, sha256: p.current || '-' }
  return (
    <>
      <Cmd
        cmd=""
        onPress={() => void hold.send('proposal-apply', apply)}
        busy={hold.held}
        icon={<Check className="size-3.5" />}
        label="Apply"
        tone="you"
        disabled={!!p.error || p.cut}
        confirm={applyConfirm(p)}
        title={
          p.cut
            ? 'Too long to show whole here: run scripts/patrol proposal apply ' + p.id + ' from the patrol repo root'
            : targetLabel(p).tip
        }
      />
      <Cmd
        cmd=""
        onPress={() => void hold.send('proposal-reject', { id: p.id })}
        busy={hold.held}
        icon={<X className="size-3.5" />}
        label="Reject"
        tone="fail"
        confirm={'Reject ' + p.path + '?'}
        title="Drop the proposal and tell its author"
      />
      <ProposalError id={p.id} />
    </>
  )
}

// One line of the proposal: where it goes, the file, why and its state.
export function ProposalSummary({ p }: { p: Proposal }) {
  return (
    <span className="flex min-w-0 flex-wrap items-baseline gap-x-1.5 gap-y-1 text-[13px]">
      <TargetTag p={p} />
      <span className="font-mono">{p.path}</span>
      {p.delete && <Tag tone="fail">delete</Tag>}
      <span className="text-mute">{p.why}</span>
      {p.stale && <Tag tone="you">changed since</Tag>}
      {p.error && <Tag tone="fail">{p.error}</Tag>}
    </span>
  )
}

const repoTags: Record<string, string> = { lane: 'patrol', local: 'local/' }

const repoTag = (p: Proposal) => repoTags[p.target] ?? 'no git'

const siteConfig = (p: Proposal) => p.target === 'file' && /(^|\/)config\.yml$/.test(p.path)

function StateText({ p }: { p: Proposal }) {
  if (p.state === 'applied') return <span className="tone t-done">{p.target === 'file' ? 'applied' : 'landed'}</span>
  if (p.state === 'open') return <span className="tone t-fail">the land did not write it</span>
  if (p.delete) return <span>deletes at land</span>
  return <span>writes at land{siteConfig(p) && ', after the landed build accepts it'}</span>
}

// What the land did or will do with the file, as the strip under its path reads it, then why it may not.
function MarkState({ p }: { p: Proposal }) {
  const why = [
    p.state === 'open' && p.failed,
    p.state !== 'applied' && p.stale && 'the file changed since',
    p.error,
  ].filter((w): w is string => !!w)
  return (
    <>
      <StateText p={p} />
      {why.map(w => (
        <Fragment key={w}>
          <span className="text-mute">·</span>
          <span className="tone t-fail min-w-0 break-words">{w}</span>
        </Fragment>
      ))}
    </>
  )
}

const itemAuthor = /^item:(\d+):([\w-]+):\d+$/

// The author as the feed names it: an item's step by its role and item, any other session by its actor label.
const authorLabel = (p: Proposal) => {
  const m = itemAuthor.exec(p.author)
  return m ? m[2] + ' #' + m[1] : actorOf(p.author, '', '').label
}

// A proposed file's strip in an issue's Changes: where it lands, why, who proposed it and what became of it.
export function ProposalMark({ p }: { p: Proposal }) {
  return (
    <div
      id={'proposal-' + p.id}
      className="t-claude flex min-w-0 flex-col gap-1 border-l-2 border-[var(--t)] py-1 pl-2.5 text-[12.5px]"
    >
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-1.5 gap-y-1">
        <Tag tone="claude">proposed</Tag>
        <Tag mono title={targetLabel(p).tip}>
          {repoTag(p)}
        </Tag>
        <span className="min-w-0 break-words text-mute">{p.why}</span>
      </div>
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-1.5 gap-y-1 text-[11.5px] text-mute">
        <MarkState p={p} />
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1 text-[11.5px] text-mute">
        <span>{authorLabel(p)}</span>
        <span>·</span>
        <Age epoch={p.at} className="text-faint" />
        <span className="flex-1" />
        <ProposalActions p={p} />
      </div>
    </div>
  )
}
