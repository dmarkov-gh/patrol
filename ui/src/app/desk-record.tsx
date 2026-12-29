import type { ReactNode } from 'react'

import clsx from 'clsx'

import { Meta, ToneText } from '../rows/parts'
import { Md } from '../ui/chat'
import { OutwardConfirm } from '../ui/cmd'
import { DeskMenu, DeskPane, DeskTabs, recordKey } from '../ui/desk'
import { Age } from '../ui/marks'
import { HEALTH_STOP } from './desk-list'
import { TABS } from './use-desk'

import type { AskChoice, LiveAsk } from '../pages/task/planner-ask'
import type { DeskAct, DeskEnter } from '../ui/desk'
import type { DeskAsker, DeskItem } from './desk-shell'
import type { RecordTab } from './use-desk'

const TAB_KEYS: Record<RecordTab, string> = { now: 'w', activity: 'v', diff: 'd' }

// The picked record's frame: its ref and title in the border, its tabs on the right when it has them. `fill` takes the
// whole height, else as much as its content needs.
export function DeskRecord({
  item,
  hot,
  tab,
  onTab,
  fill,
  paper,
  children,
}: {
  item: DeskItem
  hot: boolean
  tab?: RecordTab
  onTab?: (t: RecordTab) => void
  fill?: boolean
  paper?: boolean
  children: ReactNode
}) {
  return (
    <DeskPane
      block="record"
      paper={paper}
      tip={`${item.ref} ${item.title}`.trim()}
      title={
        <>
          <span className="text-accent">{item.ref}</span> {item.title}
        </>
      }
      on={hot}
      right={
        onTab && (
          <DeskTabs
            label="Record"
            tabs={TABS.map(id => ({ id, label: id, keys: TAB_KEYS[id] }))}
            value={tab ?? 'now'}
            onPick={id => onTab(TABS.find(x => x === id) ?? 'now')}
          />
        )
      }
      className={clsx(
        'min-h-0 [@container_detail_(max-height:24rem)]:min-h-40',
        onTab && 'pt-5! [clip-path:inset(-0.75rem_0_0)]',
        fill ? 'flex-1' : 'flex-initial',
      )}
    >
      {children}
    </DeskPane>
  )
}

// The record's questions: their outward buttons ask for a second press, and `onAnswer` hears each press and ⌘↵.
export function DeskAskBox({ onAnswer, children }: { onAnswer: () => void; children: ReactNode }) {
  return (
    <OutwardConfirm.Provider value>
      <div
        data-desk-ask
        role="presentation"
        onClickCapture={e => {
          if (e.target instanceof Element && e.target.closest('button')) onAnswer()
        }}
        onKeyDownCapture={e => {
          if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) onAnswer()
        }}
        className="flex-none px-3 empty:hidden"
      >
        {children}
      </div>
    </OutwardConfirm.Provider>
  )
}

// The question as the menu opened with it, of the row `key`; `fresh`: an answer to another one opened it.
export type Asked = DeskAsker & { id: string; key: string; title: string; live: LiveAsk; fresh?: boolean }

// An answer's letter is its place, as its label may hold no Latin one; `w` is the own words', `y` the walk's.
const CHOICE_LETTERS = 'abcdefghijklmnopqrstuvxz'

// Which answers the card's draft goes with.
function draftNote({ draft, choices: all }: LiveAsk): string {
  const choices = all.filter(c => !c.leads)
  const takers = choices.filter(c => !c.off && !c.textless)
  if (takers.length === choices.length) return `Your draft goes along: ${draft}`
  if (!takers.length) return `Your draft stays in the card: ${draft}`
  return `Your draft goes along with ${takers.map(c => c.label).join(', ')} only: ${draft}`
}

export function QuestionMenu({
  asked: { title, from, at, live, fresh },
  near,
  onChoose,
  onWrite,
  onClose,
  onBlocked,
  onEnter,
}: {
  asked: Asked
  near?: DOMRect
  onChoose: (c: AskChoice) => void
  onWrite: () => void
  onClose: () => void
  onBlocked: (why: string) => void
  onEnter: (now?: DeskEnter) => void
}) {
  const answers = live.choices.filter(c => !c.leads)
  const letters = [...CHOICE_LETTERS].filter(l => !live.choices.some(c => c.leads === l))
  return (
    <DeskMenu
      title={title}
      fresh={fresh}
      meta={
        <Meta
          items={[
            from,
            <ToneText key="asks" tone="you">
              asks you
            </ToneText>,
            at && <Age key="at" epoch={at} />,
          ]}
        />
      }
      near={near}
      body={
        <>
          <Md breaks className="break-words">
            {live.question}
          </Md>
          {live.draft && <p className="pt-2 text-12 break-words whitespace-pre-wrap text-mute">{draftNote(live)}</p>}
        </>
      }
      items={[
        ...live.choices.map((c): DeskAct => ({
          label: c.label,
          letter: c.leads ?? letters[answers.indexOf(c)],
          first: c.first,
          confirm: c.confirm,
          tone: c.tone,
          safe: c.safe,
          disabled: c.off,
          loading: c.loading,
          sends: !c.write && !c.leads,
          onSelect: () => onChoose(c),
        })),
        !live.wordless && { label: 'Answer in your own words…', letter: 'w', tone: 'idle', onSelect: onWrite },
      ]}
      onClose={onClose}
      onBlocked={onBlocked}
      onEnter={onEnter}
    />
  )
}

// The page's health: a stop over the list that `h`, Enter, Space or a click opens in the record's place.
export type DeskHealth = {
  standing: number
  off?: string // the first figure worse than usual
  better?: string // how many are better beside `off`, else the first one
  back?: () => void // from an open figure to the figures
  body: ReactNode
}

export const HealthMarks = ({ off, better }: Pick<DeskHealth, 'off' | 'better'>) => (
  <>
    {off && <span className="t-fail tone">{off}</span>}
    {off && better && ' · '}
    {better && <span className="t-done tone">{better}</span>}
    {!off && !better && 'last 7 days'}
  </>
)

type HealthRowProps = {
  health: DeskHealth
  on: boolean // open in the record's place
  picked: boolean
  hot: boolean
  onOpen: () => void
}

export function HealthRow({ health, on, picked, hot, onOpen }: HealthRowProps) {
  return (
    <button
      type="button"
      data-desk-row={HEALTH_STOP}
      data-list-block="health"
      aria-current={picked || undefined}
      aria-pressed={on}
      onClick={onOpen}
      className={clsx(
        'flex flex-none cursor-pointer items-center gap-2 rounded-lg border px-3 py-1.5 text-left',
        on ? 'border-accent/60' : 'border-line',
        picked && [
          'shadow-[inset_2px_0_0_var(--color-accent)] outline-none focus-visible:outline-none',
          hot ? 'bg-accent/15' : 'bg-hover',
        ],
        !picked && (on ? 'bg-accent/10' : 'hover:bg-hover'),
      )}
    >
      {recordKey('h')}
      <span className="flex-none font-medium">Health</span>
      <span className="flex-none text-mute">{health.standing} standing</span>
      <span className="ml-auto min-w-0 truncate text-12 text-faint">
        <HealthMarks off={health.off} better={health.better} />
      </span>
    </button>
  )
}
