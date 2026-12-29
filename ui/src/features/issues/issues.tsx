import clsx from 'clsx'
import { ChevronDown, ChevronRight, MessageSquare, Trash2 } from 'lucide-react'

import {
  Age,
  areaOf,
  ChangedNote,
  closed,
  Cmd,
  commentCount,
  controlTip,
  first,
  go,
  href,
  ISSUE_CATEGORIES,
  landedCheck,
  Menu,
  Peek,
  PlanMark,
  planOfIssue,
  REF,
  roleName,
  Section,
  ShowMore,
  Stamp,
  stateLabel,
  stateTone,
  ToneText,
  spanText,
  useBefore,
  useBoardKey,
  useControlTip,
  useLoadedBoard,
  useNow,
  useShown,
  useSteward,
  Who,
  type AreaCard,
  type Board,
  type IssueCategory,
  type IssueRow,
  type LandedCheck,
  type Tone,
} from '../../sdk'
import { IssuePeek } from './peek'

const ageEpoch = (i: IssueRow) => (closed(i) && i.closed_at ? i.closed_at : i.at)

// An author by its registry name: an agent's, a role's, You.
export function authorName(who: string, cards?: AreaCard[]): string {
  const a = areaOf(who, cards)
  if (a) return a.area.name
  return who === 'user' ? 'You' : roleName(who)
}

export function Author({ who }: { who: string }) {
  return authorName(who, useLoadedBoard().areas)
}

// Who checks a landed issue and in how long; `now` in seconds.
function checkText(check: Extract<LandedCheck, { user: false }>, now = Date.now() / 1000): string {
  if (!check.due) return `${check.agent} checks`
  const left = spanText(check.due - now)
  return `${check.agent} checks ${left === 'now' ? left : 'in ' + left}`
}

// A landed or closed issue on the Board: `#ID`, title and facts, a closed one with a Delete menu; a landed one says who
// checks it, the check's due in place of its age. Under 480px the facts of a landed one, of a plan's issue, of the
// Compare look and, on a paired phone, of every one drop under the title.
export function IssueLine({ i }: { i: IssueRow }) {
  const landed = i.state === 'landed'
  const drop = landed || !!planOfIssue(i)
  const check = landed ? landedCheck(i) : undefined
  const now = useNow(30_000) / 1000
  const checks = check && (check.user ? <ToneText tone="you">asks you</ToneText> : <span>{checkText(check, now)}</span>)
  const when = check && !check.user && check.due ? null : <Age epoch={ageEpoch(i)} />
  const checked = checks && (
    <>
      {' · '}
      {checks}
    </>
  )
  const c = useSteward()
  const talk = commentCount(i)
  const before = useBefore()
  const board = useLoadedBoard()
  const areas = board.areas
  const tip = controlTip(board.controls, 'issue-delete')
  if (!before)
    return (
      <div
        className={clsx(
          'relative -mx-3 flex h-7 min-w-0 items-center gap-2 rounded-lg px-3 text-12 hover:bg-hover/50',
          drop
            ? '@max-[479px]:h-auto @max-[479px]:flex-wrap @max-[479px]:gap-y-0'
            : 'phone:@max-[479px]:h-auto phone:@max-[479px]:flex-wrap phone:@max-[479px]:gap-y-0',
          i.changed_note && 'h-auto items-start',
        )}
      >
        <span className="relative z-10 flex h-7 flex-none items-center">
          <Peek card={<IssuePeek i={i} />}>
            <a href={href('issues', 'issue', String(i.id))} className={clsx(REF, 'hover:underline')}>
              #{i.id}
            </a>
          </Peek>
        </span>
        <div className="flex min-w-0 flex-1 flex-col">
          <button
            type="button"
            data-list-row
            onClick={() => go('issues', 'issue', String(i.id))}
            className="flex h-7 min-w-0 cursor-pointer items-center text-left after:absolute after:inset-0 after:content-[''] focus-visible:outline-none focus-visible:after:ring-2 focus-visible:after:ring-accent focus-visible:after:ring-inset"
          >
            <span className="min-w-0 flex-1 truncate text-mute">{first(i.text)}</span>
          </button>
          <ChangedNote i={i} muted className="pb-1" />
        </div>
        <span
          className={clsx(
            'flex h-7 flex-none items-center gap-1.5 text-meta whitespace-nowrap text-mute',
            drop
              ? '@max-[479px]:order-last @max-[479px]:h-auto @max-[479px]:basis-full @max-[479px]:pb-1'
              : 'phone:@max-[479px]:order-last phone:@max-[479px]:h-auto phone:@max-[479px]:basis-full phone:@max-[479px]:pb-1',
          )}
        >
          <PlanMark i={i} />
          <span title={authorName(i.source, areas)} className="flex">
            <Who who={i.source} head />
          </span>
          <ToneText tone={stateTone(i)}>{stateLabel(i, c)}</ToneText>
          {checks}
          {when && <Stamp>{when}</Stamp>}
        </span>
        <div className="relative z-10 -mr-1 flex h-7 flex-none items-center">
          <Menu
            triggerClass="size-6 justify-center"
            items={[
              closed(i) && {
                label: 'Delete',
                icon: <Trash2 className="size-3.5" />,
                cmd: 'issue-delete',
                args: { id: i.id },
                title: tip,
                tone: 'fail',
                confirm: `Delete #${i.id}?`,
              },
            ]}
          />
        </div>
      </div>
    )
  return (
    <div className="relative flex min-h-7 min-w-0 flex-wrap items-center gap-x-2 text-12 hover:bg-hover/60">
      <button
        type="button"
        data-list-row
        title={`#${i.id} · ${first(i.text)}`}
        onClick={() => go('issues', 'issue', String(i.id))}
        className={clsx(
          "flex min-h-7 min-w-0 flex-1 basis-0 cursor-pointer gap-2 text-left after:absolute after:inset-0 after:content-[''] focus-visible:outline-none focus-visible:after:ring-2 focus-visible:after:ring-accent focus-visible:after:ring-inset",
          i.changed_note ? 'items-baseline py-1' : 'items-center',
        )}
      >
        <span className="flex-none font-mono text-accent">#{i.id}</span>
        <span className="min-w-0 flex-1">
          <span className="block truncate text-mute">{first(i.text)}</span>
          <ChangedNote i={i} muted />
        </span>
      </button>
      <span className="flex min-w-0 flex-none items-center gap-1.5 text-meta whitespace-nowrap text-mute @max-[479px]:order-last @max-[479px]:basis-full @max-[479px]:pb-1">
        <span className="min-w-0 truncate">
          <Author who={i.source} /> · {i.category} · <ToneText tone={stateTone(i)}>{stateLabel(i, c)}</ToneText>
          {checked} {when && <Stamp>{when}</Stamp>}
        </span>
        {talk > 0 && (
          <span className="inline-flex items-center gap-1 tabular-nums" title={`${talk} comments`}>
            <MessageSquare className="size-3.5" />
            {talk}
          </span>
        )}
      </span>
      <div className="relative z-10 flex flex-none items-center">
        <Menu
          items={[
            closed(i) && {
              label: 'Delete',
              icon: <Trash2 className="size-3.5" />,
              cmd: 'issue-delete',
              args: { id: i.id },
              title: tip,
              tone: 'fail',
              confirm: `Delete #${i.id}?`,
            },
          ]}
        />
      </div>
    </div>
  )
}

// A pending check has no tone: it reads as the meta around it.
const CHECK_TONE: Record<string, Tone> = { running: 'work', passed: 'done', failed: 'fail' }

export type PatrolPull = NonNullable<Board['patrol_pulls']>[number]

const PULL_STEP: Record<string, string> = { review: 'reviewing', code: 'placing on main', checks: 'checking' }

// What a pull request waits for: its GitHub check until it is taken, then the state of its issue.
export function pullState(p: PatrolPull): { text: string; tone?: Tone } {
  if (!p.issue) return { text: `check ${p.check}`, tone: CHECK_TONE[p.check] }
  if (p.stuck) return { text: p.step === 'checks' && p.result === 'failed' ? 'checks failed' : 'stuck', tone: 'fail' }
  if (p.state === 'asking') return { text: 'asks you', tone: 'you' }
  if (p.sha) {
    const done = p.state === 'done'
    return { text: `${done ? 'done' : 'landed'} ${p.sha.slice(0, 7)}`, tone: done ? 'done' : 'work' }
  }
  if (p.state === 'working') return { text: PULL_STEP[p.step ?? ''] ?? 'working', tone: 'work' }
  return { text: 'queued' }
}

// `onIssue` opens the issue in place of its page.
export function PullControl({ p, tip, onIssue }: { p: PatrolPull; tip?: string; onIssue?: () => void }) {
  if (p.take)
    return (
      <Cmd
        cmd="pull-take"
        args={{ number: p.number }}
        label="Take"
        title={tip}
        ariaLabel={`Take #${p.number}`}
        className="w-19 flex-none justify-center"
      />
    )
  if (!p.issue) return null
  const answer = p.state === 'asking' && !p.stuck
  return (
    <a
      href={href('issues', 'issue', String(p.issue))}
      aria-label={`${answer ? 'Answer' : 'Open'} #${p.number}`}
      onClick={e => {
        if (!onIssue) return
        e.preventDefault()
        onIssue()
      }}
      className={clsx(
        'inline-flex h-7 w-19 flex-none items-center justify-center gap-1 rounded-lg text-12 font-medium hover:bg-hover',
        answer ? 't-you tone' : 'text-mute hover:text-fg',
      )}
    >
      {answer ? 'Answer' : 'Open'}
      <ChevronRight className="size-3" />
    </a>
  )
}

// The open pull requests of patrol's repository: a fold in the panel, a card at wide; nothing with none.
export function PullRequests() {
  const pulls = useBoardKey(b => b.patrol_pulls)
  const tip = useControlTip('pull-take')
  const { shown, hidden, more } = useShown(pulls ?? [])
  if (!pulls?.length) return null
  const failed = pulls.filter(p => pullState(p).tone === 'fail').length
  return (
    <Section
      id="steward-pulls"
      title="Pull requests"
      overview
      count={
        <>
          {pulls.length}
          {failed > 0 && (
            <>
              {' · '}
              <span className="text-fail">{failed} failed</span>
            </>
          )}
        </>
      }
    >
      {shown.map(p => {
        const { text, tone } = pullState(p)
        return (
          <div
            key={p.number}
            className="flex min-w-0 items-center gap-3 border-t border-line px-3 py-2 first:border-t-0 hover:bg-hover/60 @min-[600px]:py-1"
          >
            <div className="flex min-w-0 flex-1 flex-col gap-x-3 @min-[600px]:flex-row @min-[600px]:items-center">
              <a
                data-list-row
                href={p.url}
                target="_blank"
                rel="noreferrer"
                title={`#${p.number} ${p.title}`}
                className="line-clamp-2 min-w-0 text-title font-medium break-words hover:underline @min-[600px]:line-clamp-1 @min-[600px]:flex-1"
              >
                <span className="font-mono font-normal text-accent">#{p.number}</span> {p.title}
              </a>
              <span className="min-w-0 text-meta break-words text-mute @min-[600px]:flex-none">
                {tone ? <ToneText tone={tone}>{text}</ToneText> : text} · {p.author}
              </span>
            </div>
            <PullControl p={p} tip={tip} />
          </div>
        )
      })}
      <ShowMore hidden={hidden} onShow={more} />
    </Section>
  )
}

export const MENU_BTN =
  'h-7 min-w-0 max-w-full justify-between gap-1.5 border border-line bg-panel px-2.5 text-12 text-fg'

export function MenuLabel({ name, value }: { name: string; value: string }) {
  return (
    <>
      <span className="flex min-w-0 gap-1.5">
        <span className="text-mute">{name}:</span>
        <span className="min-w-0 truncate">{value}</span>
      </span>
      <ChevronDown className="size-3.5 flex-none text-faint" />
    </>
  )
}

// The kinds an issue list narrows to; none picked is every kind.
export function KindMenu({
  kinds,
  onChange,
  count,
}: {
  kinds: IssueCategory[]
  onChange: (k: IssueCategory[]) => void
  count?: (k: IssueCategory) => number
}) {
  const toggle = (k: IssueCategory) => onChange(kinds.includes(k) ? kinds.filter(x => x !== k) : [...kinds, k])
  const all = !kinds.length || kinds.length === ISSUE_CATEGORIES.length
  return (
    <Menu
      title="Kind"
      labelled
      align="start"
      triggerClass={clsx(MENU_BTN, 'h-8 w-28')}
      trigger={<MenuLabel name="Kind" value={all ? 'All' : String(kinds.length)} />}
      items={ISSUE_CATEGORIES.map(k => ({
        label: count ? `${k} ${count(k)}` : k,
        checked: kinds.includes(k),
        keepOpen: true,
        onSelect: () => toggle(k),
      }))}
    />
  )
}
