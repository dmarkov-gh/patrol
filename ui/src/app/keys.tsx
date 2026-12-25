import type { ReactNode } from 'react'

import { Command } from 'cmdk'
import { useEffect } from 'react'

import { useShortWindow } from '../lib/route'
import { keyHintsOn } from './hooks'
import { NAV, navLabel } from './nav'

import type { DeskPage } from './walk'

const KEYS: [string, string][] = [
  ['j / k', 'Next / previous row'],
  ['⇧J / ⇧K', 'Next / previous block'],
  ['Enter', 'Open the row, fold or unfold the block'],
  ['o', 'Open the block alone'],
  ['Esc', 'Close or clear, else back'],
  ...NAV.slice(0, 4).map((n, i): [string, string] => [String(i + 1), navLabel(n)]),
  ['/', 'Filter tasks'],
  ['⌘K', 'Command palette'],
  ['?', 'This list'],
]

const HEADER_KEYS: [string, string][] = [
  ['m', 'Your move'],
  ['a', 'Apply a recommended setting in Your move, on the second press'],
  ['r', 'Reject a recommended setting in Your move, on the second press'],
  ['u', 'Updates'],
  ['y', 'Next item that waits for you'],
  ['⇧Y', 'Previous item that waits for you'],
  ['esc', 'Back to where the walk began'],
]

const UP = 'Close or clear, else one level up'

const BLOCK_KEYS: [string, string][] = [
  ['c', 'Go to the crew'],
  ['↑ ↓ ← →', 'Nearest block on that side, inside a block the nearest control or agent'],
  ['Enter', 'Go inside the block; there: press, open or turn what is selected'],
  ['Space', 'Actions of the hero or an agent, settings of the crew; presses nothing'],
  ['Esc', 'From inside a block to its frame, from the page to the list'],
]

// The panel of the spots or the crew a folded hero opens.
const PANEL_KEYS: [string, string][] = [
  ['Enter', 'On +N of the spots or the crew: open their panel'],
  ['Space o', 'On the frame of the folded hero or its crew: open the panel'],
  ['↑ ↓ ← →', 'In the panel: the nearest one on that side'],
  ['Enter', 'In the panel: open the spot or the agent'],
  ['Space', 'In the panel: actions or details; presses nothing'],
  ['z or Esc', 'Fold the panel'],
]

// The keys of a page without a desk.
const SUB_BLOCK_KEYS: [string, string][] = [
  ...BLOCK_KEYS.filter(([key]) => key !== 'Space' && key !== 'Esc'),
  ['Space', 'Actions of the block and the page, settings of the crew; presses nothing'],
  ['⇧ + arrow', 'In the pins edit mode: move the selected widget'],
  [':', 'All actions'],
  ['Esc', 'From inside a block to its frame, from the frame to the section'],
]

const DESK_KEYS: [string, string][] = [
  ['↑ ↓ ← →', 'Nearest row or control on that side; never to another level'],
  ['j / k', 'Next / previous row'],
  ['⇧J / ⇧K', 'Next / previous group of the list'],
  ['Enter', 'From the list: into the record, on its main action. There: press it, twice for an outward one'],
  ['Space', 'Open actions or details; presses nothing'],
  ['Esc', 'One level up: record to list'],
  ['[ / ]', 'Previous / next view'],
  ['=', 'The views that do not fit'],
]

const RECORD_KEYS: [string, string][] = [
  ['w', 'The now tab'],
  ['d', 'The diff tab, or back to now'],
  ['x', 'Stop what runs, on the second press'],
]

const HEALTH_KEY: [string, string] = ['h', 'All findings of the board’s health']

const NEXT_KEYS: [string, string][] = [
  ['g', 'Done on the focused Next item, twice for a rollout item'],
  ['h', 'Drop the focused Next item, twice for a rollout item'],
]

const DESK_PAGE_KEYS: Record<DeskPage, [string, string][]> = {
  tasks: [
    ...RECORD_KEYS,
    ...NEXT_KEYS,
    ['e', 'Group Jira tasks by epic'],
    ['a', 'Start the epic’s ready tasks'],
    ['n', 'Start a chat or a command'],
    HEALTH_KEY,
  ],
  issues: [
    ...RECORD_KEYS,
    ['p', 'The deputy'],
    ['n', 'New issue'],
    ['n', 'In the deputy view: a new rule of yours'],
    ['x', 'In the deputy view: delete your rule, on the second press'],
    HEALTH_KEY,
  ],
  reviews: [
    ...RECORD_KEYS,
    [', .', 'In the diff tab: previous / next file'],
    ['f', 'Findings: the next severity, Enter picks it'],
    ['r', 'Rules'],
    HEALTH_KEY,
  ],
  patrol: [
    ['x', 'Dismiss the row, unpin a pin'],
    ['a', 'Ask the mechanic about a Garage row'],
    ['s', 'Mark all seen in Garage, the next size of a pin'],
    ['⇧↑ / ⇧↓', 'Move a pin'],
    ['n', 'Instructions: new instruction'],
    ['g', 'Critters: gallery or list'],
  ],
}

const DESK_MORE_KEYS: [string, string][] = [
  ['t', 'Open the terminal'],
  ['v', 'The activity, or back to now'],
  ['z', 'Fold or unfold the hero'],
  ['/', 'Find a row'],
  [':', 'Run a command'],
]

const COLUMN_KEYS: [string, string][] = [
  ['↑ ↓ ← →', 'Nearest row or control on that side; never to another column'],
  ['j / k', 'Next / previous row'],
  ['Enter', 'Open the row in the next column'],
  ['Esc', 'Back to the previous column'],
  ['Space', 'Open the actions of the row; presses nothing'],
]

const FOLD_KEY: [string, string] = ['z', 'Fold or unfold the hero']

// The keys of each path of columns: from Critters to an agent's content, from a feature to a job's run, from a task to
// a part's diff.
const PATH_KEYS: Record<'critters' | 'feature' | 'task', [string, string][]> = {
  critters: [
    ...COLUMN_KEYS,
    ['g', 'Critters: gallery or list'],
    ['i', 'Write to the agent'],
    ['t', 'Open a chat with the agent'],
    ['d', 'Start a sketch'],
    FOLD_KEY,
    ['/', 'Critters: find an agent'],
  ],
  feature: [
    ...COLUMN_KEYS,
    ['r', 'Refresh the job'],
    ['x', 'Turn the feature off, on the second press, or on'],
    ['o', 'Open the record of the run'],
    ['p', 'Update the plugin marketplaces'],
    FOLD_KEY,
  ],
  task: [...COLUMN_KEYS, ['d', 'The part’s diff'], [', .', 'In a diff: previous / next file'], ...NEXT_KEYS, FOLD_KEY],
}

const DESK_OWN = new Set(['j / k', '⇧J / ⇧K', 'Enter', 'Esc', '/'])

const HINT_KEYS: [string, string][] = [
  ['hold ⌥', 'Show keys on the page'],
  ['⌥⇧ + letter', 'Open the block'],
]

type KeyRow = [ReactNode, string]

function Keys({ keys }: { keys: KeyRow[] }) {
  return (
    <dl className="grid grid-cols-[7rem_minmax(0,1fr)] gap-x-4 gap-y-1.5 text-body">
      {keys.map(([key, what], n) => (
        <div key={n} className="contents">
          <dt className="min-w-0 font-mono whitespace-nowrap text-mute">{key}</dt>
          <dd className="break-words">{what}</dd>
        </div>
      ))}
    </dl>
  )
}

export function KeySection({ title, keys }: { title: string; keys: KeyRow[] }) {
  return (
    <section className="mt-3 border-t border-line pt-3">
      <h2 className="mb-1.5 text-12 text-mute">{title}</h2>
      <Keys keys={keys} />
    </section>
  )
}

type KeyListProps = {
  open: boolean
  setOpen: (o: boolean) => void
  desk?: DeskPage | false // the page whose desk is open: its keys, which the page's own rows and filter give way to
  path?: keyof typeof PATH_KEYS // the page is drawn as columns, whose keys take the place of the page's
  bridge?: boolean // the header's keys
  main?: boolean // the keys of the page blocks
  children?: ReactNode // the page's actions
}

export function KeyList({ open, setOpen, desk, path, bridge, main, children }: KeyListProps) {
  const own = desk || path ? KEYS.filter(([key]) => !DESK_OWN.has(key)) : KEYS
  const named = (key: string, what: string) => {
    if (main && key === 'Esc') return UP
    return main && !desk && !path && key === '/' ? 'Find on the page' : what
  }
  const page = [...own.map(([key, what]): [string, string] => [key, named(key, what)]), ...(bridge ? HEADER_KEYS : [])]
  const keys = keyHintsOn() ? [...page, ...HINT_KEYS] : page
  const short = useShortWindow()
  const foldable = (all: [string, string][]) => (short ? all.filter(([key]) => key !== 'z') : all)
  const blocks = desk || path ? [...BLOCK_KEYS, ...PANEL_KEYS] : SUB_BLOCK_KEYS
  useEffect(() => {
    if (!open) return
    const from = document.activeElement
    // Radix refocuses on its own timer when the dialog unmounts; this runs after it.
    return () =>
      void setTimeout(() => {
        if (from instanceof HTMLElement && from.isConnected) from.focus({ preventScroll: true })
      })
  }, [open])
  return (
    <Command.Dialog
      open={open}
      onOpenChange={setOpen}
      label="Keyboard keys"
      overlayClassName="fixed inset-0 z-50 bg-black/30 backdrop-blur-[2px]"
      contentClassName="fixed top-[10vh] left-1/2 z-50 max-h-[80vh] overflow-y-auto w-[min(22rem,calc(100vw-1rem))] -translate-x-1/2 rounded-xl border border-line bg-panel p-4 shadow-2xl shadow-black/20"
    >
      <Keys keys={keys} />
      {main && <KeySection title="Blocks" keys={blocks} />}
      {desk && <KeySection title="Desk" keys={[...DESK_KEYS, ...DESK_PAGE_KEYS[desk], ...foldable(DESK_MORE_KEYS)]} />}
      {path && <KeySection title="Columns" keys={foldable(PATH_KEYS[path])} />}
      {children}
    </Command.Dialog>
  )
}
