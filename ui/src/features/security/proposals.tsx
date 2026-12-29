import { Check, RotateCw, X } from 'lucide-react'
import { Fragment, lazy, type ReactNode, Suspense } from 'react'

import {
  actorOf,
  Age,
  asCall,
  Cmd,
  DiffCounts as Counts,
  MAC_ONLY,
  patchCounts,
  phoneWhy,
  Skeleton,
  startUpdate,
  Tag,
  useBoard,
  useHeldCommand,
  useRestart,
} from '../../sdk'

import type { Board, CommandRow, Diff, Proposal, TaskDetail } from '../../sdk'
import type { CardProps } from './setting-proposal'

const LazySettingCard = lazy(() => import('./setting-proposal').then(m => ({ default: m.SettingCard })))

// The card of a proposed config.yml, whose code the page's entry leaves out.
export const SettingProposal = (props: CardProps) => (
  <Suspense fallback={<Skeleton />}>
    <LazySettingCard {...props} />
  </Suspense>
)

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

// A config.yml whose changes are read as settings.
export const isConfigFile = (p: Proposal) => !!p.changes

// The keys an applied proposal set that wait for a reload.
export const waitingKeys = (p: Proposal) =>
  p.state === 'applied' ? (p.changes?.rows ?? []).filter(r => r.pending) : []

const waitsReload = (p: Proposal) => waitingKeys(p).length > 0

export const isOpen = (p: Proposal) => p.state === 'open'

// The user applied it, and the reload to a build that takes it writes it.
export const isAgreed = (p: Proposal) => isOpen(p) && !!p.agreed

// The keys a reload writes or starts to use.
export const reloadKeys = (p: Proposal) => (isAgreed(p) ? (p.changes?.rows ?? []) : waitingKeys(p))

export const openProposals = (detail?: TaskDetail | null) => (detail?.proposals ?? []).filter(isOpen)

export const boardProposals = (b?: Board | null, owner?: string) =>
  (b?.proposals ?? []).filter(p => !owner || p.owner === owner)

const repoName = (repo: string) => repo.slice(repo.lastIndexOf('/') + 1)

// Where the file goes and how it comes back: a commit in a git repo, or a .bak beside a file outside git.
// A switch has no file.
export function targetLabel(p: Proposal): { text: string; tip: string } {
  if (p.setting?.command)
    return { text: 'switch', tip: 'Apply sets the switch, as Settings does; Settings sets it back' }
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

export function ProposalCounts({ p }: { p: Proposal }) {
  const { add, del } = patchCounts(p.patch ?? '')
  return <Counts add={add} del={del} className="flex-none" />
}

function applyConfirm(p: Proposal) {
  // Apply of a setting keeps the file's other edits.
  if (p.setting) return 'Set ' + p.setting.key + ' to ' + p.setting.value + '?'
  if (p.delete) return p.stale ? 'The file changed since; delete ' + p.path + '?' : 'Delete ' + p.path + '?'
  return p.stale ? 'The file changed since; write ' + p.path + ' over it?' : 'Write ' + p.path + '?'
}

// patrol's reason for an Apply or Reject that failed after the POST, until the board drops it.
// The row of a switch's own command names no switch, so `sent` is the one that failed after this card's press.
function ProposalError({ p, sent }: { p: Proposal; sent?: CommandRow }) {
  const row = useBoard()?.commands?.find(
    c => c.state === 'failed' && !!c.error && c.target === String(p.id) && c.cmd.startsWith('proposal-'),
  )
  const failed = sent?.error ? sent : row
  if (!failed) return null
  return (
    <span role="alert" className="tone t-fail min-w-0 text-12h break-words">
      {failed.cmd} failed: {failed.error}
    </span>
  )
}

// The reload that writes an agreed config.yml or puts an applied one in effect.
function ReloadAct({ cue }: { cue?: ReactNode }) {
  const phase = useRestart()
  const why = phoneWhy('reload')
  return (
    <>
      <Cmd
        cmd=""
        onPress={() => startUpdate()}
        busy={!!phase}
        disabled={!!why}
        icon={<RotateCw className="size-3.5" />}
        cue={cue}
        label="Reload"
        title={why ?? 'Rebuild patrol and reload this page'}
      />
      {why && <span className="text-12h text-mute">{why === MAC_ONLY ? 'on the Mac only' : why}</span>}
    </>
  )
}

// Apply sends the hash of the file the page showed, so a file changed since is refused instead of overwritten; of a switch
// its own command. One that waits for a reload has Reload under Apply's cue, one that no longer fits the file only Reject.
export function ProposalActions({ p, cues }: { p: Proposal; cues?: { apply: ReactNode; reject: ReactNode } }) {
  const hold = useHeldCommand('proposal:' + p.id, String(p.id))
  const flip = useHeldCommand('proposal:' + p.id, '')
  if (waitsReload(p)) return <ReloadAct cue={cues?.apply} />
  if (!isOpen(p)) return null
  const own = p.setting?.command
  const call = asCall(own, p.setting?.args)
  const apply = () => {
    if (!own) void hold.send('proposal-apply', { id: p.id, sha256: p.current || '-' })
    else if (call?.args) void flip.send(call.cmd, call.args)
  }
  return (
    <span data-act-row data-act-name={p.path} className="contents">
      {isAgreed(p) && !p.conflict && <ReloadAct cue={cues?.apply} />}
      {!isAgreed(p) && !p.conflict && (
        <Cmd
          cmd=""
          onPress={apply}
          busy={hold.held}
          icon={<Check className="size-3.5" />}
          cue={cues?.apply}
          label="Apply"
          tone="you"
          disabled={!!p.error || p.cut || (!!own && !call)}
          confirm={applyConfirm(p)}
          title={
            p.cut
              ? 'Too long to show whole here: run scripts/patrol proposal apply ' + p.id + ' from the patrol repo root'
              : targetLabel(p).tip
          }
        />
      )}
      <Cmd
        cmd=""
        onPress={() => void hold.send('proposal-reject', { id: p.id })}
        busy={hold.held}
        icon={<X className="size-3.5" />}
        cue={cues?.reject}
        label="Reject"
        tone="fail"
        confirm={'Reject ' + (p.setting ? p.setting.key + ' → ' + p.setting.value : p.path) + '?'}
        title="Drop the proposal and tell its author"
      />
      <ProposalError p={p} sent={own ? flip.failed : undefined} />
    </span>
  )
}

// One line of the proposal: where it goes, the file, why and its state.
export function ProposalSummary({ p }: { p: Proposal }) {
  return (
    <span className="flex min-w-0 flex-wrap items-baseline gap-x-1.5 gap-y-1 text-body">
      <TargetTag p={p} />
      <span className="font-mono">{p.path}</span>
      {p.delete && <Tag tone="fail">delete</Tag>}
      <span className="text-mute">{p.why}</span>
      {p.stale && <Tag tone="you">changed since</Tag>}
      {p.error && !p.conflict && <Tag tone="fail">{p.error}</Tag>}
    </span>
  )
}

const repoTags: Record<string, string> = { lane: 'patrol', local: 'local/' }

const repoTag = (p: Proposal) => repoTags[p.target] ?? 'no git'

const siteConfig = (p: Proposal) => p.target === 'file' && /(^|\/)config\.yml$/.test(p.path)

function StateText({ p }: { p: Proposal }) {
  if (p.state === 'applied') return <span className="tone t-done">{p.target === 'file' ? 'applied' : 'landed'}</span>
  if (isAgreed(p)) return <span>you applied it</span>
  if (p.card && p.state === 'open')
    return <span className="tone t-you">{p.conflict ? 'waits for your Reject' : 'waits for your Apply'}</span>
  if (p.card) return <span>stays for you after the land</span>
  if (p.state === 'open') return <span className="tone t-fail">the land did not write it</span>
  if (p.delete) return <span>deletes at land</span>
  return <span>writes at land{siteConfig(p) && ', after the landed build accepts it'}</span>
}

// What the land did or will do with the file, as the strip under its path reads it, then why it may not; the card of a
// conflict says its own reason.
export function MarkState({ p }: { p: Proposal }) {
  const why = [
    p.state === 'open' && p.failed,
    p.state !== 'applied' && p.stale && 'the file changed since',
    !p.conflict && p.error,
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
export const authorLabel = (p: Proposal) => {
  const m = itemAuthor.exec(p.author)
  return m ? m[2] + ' #' + m[1] : actorOf(p.author, '', '').label
}

// A proposed file's strip in an issue's Changes: where it lands, why, who proposed it and what became of it.
export function ProposalMark({ p }: { p: Proposal }) {
  return (
    <div
      id={'proposal-' + p.id}
      className="t-claude flex min-w-0 flex-col gap-1 border-l-2 border-[var(--t)] py-1 pl-2.5 text-12h"
    >
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-1.5 gap-y-1">
        <Tag tone="claude">proposed</Tag>
        <Tag mono title={targetLabel(p).tip}>
          {repoTag(p)}
        </Tag>
        <span className="min-w-0 break-words text-mute">{p.why}</span>
      </div>
      {p.changes && <SettingProposal p={p} keyed />}
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-1.5 gap-y-1 text-meta text-mute">
        <MarkState p={p} />
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1 text-meta text-mute">
        <span>{authorLabel(p)}</span>
        <span>·</span>
        <Age epoch={p.at} className="text-faint" />
        <span className="flex-1" />
        <ProposalActions p={p} />
      </div>
    </div>
  )
}
