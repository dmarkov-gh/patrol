import type { ReactNode } from 'react'

import { Command } from 'cmdk'
import { useEffect } from 'react'

import { agentName } from '../lib/names'
import { isBridgeTab, useShortWindow } from '../lib/route'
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
  ['a', 'Apply a proposed config.yml in Your move, on the second press; Reload one that waits for it'],
  ['r', 'Reject a proposed config.yml in Your move, on the second press'],
  ['a / r', 'Turn on / keep off a new feature in Your move'],
  ['s', 'All settings of a new feature in Your move'],
  ['l', 'Rows or the file of a proposed config.yml in Your move'],
  ['p', 'Open the live page of an issue in Your move, or start it'],
  ['u', 'Updates'],
  ['y', 'Next item that waits for you'],
  ['⇧Y', 'Previous item that waits for you'],
  ['esc', 'Back to where the walk began'],
]

// The keys of an open viewer of grouped shots, which leave the page's own behind it.
const VIEWER_KEYS: [string, string][] = [
  ['← →', 'Previous / next file'],
  ['1 – 9', 'The variant'],
  ['S', 'Side by side'],
  ['V / W', 'Next view / width'],
  ['Enter', 'On a desk: the answers of the picture’s question'],
  ['Esc', 'Close the viewer'],
]

const UP = 'Close or clear, else one level up'

const BLOCK_KEYS: [string, string][] = [
  ['c', 'Go to the crew'],
  ['↑ ↓ ← →', 'Nearest block on that side, inside a block the nearest control or agent'],
  ['Enter', 'Go inside the block; there: press, open or turn what is selected'],
  ['Space', 'Actions of the hero or an agent; presses nothing'],
  ['Esc', 'From inside a block to its frame, from the page to the list'],
]

// The panel of the spots or the crew a folded hero opens.
const PANEL_KEYS: [string, string][] = [
  ['Enter', 'On +N of the spots or the crew: open their panel'],
  ['Space Enter', 'On the frame of the folded hero or its crew: open the panel'],
  ['↑ ↓ ← →', 'In the panel: the nearest one on that side'],
  ['Enter', 'In the panel: open the spot or the agent'],
  ['Space', 'In the panel: actions or details; presses nothing'],
  ['z or Esc', 'Fold the panel'],
]

// The keys of a page without a desk.
const SUB_BLOCK_KEYS: [string, string][] = [
  ...BLOCK_KEYS.filter(([key]) => key !== 'Space' && key !== 'Esc'),
  ['Space', 'Actions of the block and the page; presses nothing'],
  ['⇧ + arrow', 'In the pins edit mode: move the selected widget'],
  [':', 'All actions'],
  ['Esc', 'From inside a block to its frame, from the frame to the section'],
  ['⇧Esc', 'To the top'],
]

const DESK_KEYS: [string, string][] = [
  ['↑ ↓ ← →', 'Nearest row, control or list block that way; same level'],
  ['j / k', 'Next / previous row or block'],
  ['⇧J / ⇧K', 'Next / previous group or block'],
  ['Enter', 'Into a block, row, record; there press, twice if outward'],
  ['Space', 'Open actions or details; presses nothing'],
  ['Esc', 'Out a level: record, row, block, list'],
  ['⇧Esc', 'To the top'],
  ['[ / ]', 'Previous / next view'],
  ['=', 'The views that do not fit'],
  ['1 – 4', 'This page’s key again: the first row of its first view'],
]

// The `x` of a page with the Auto / Stop pair.
const RUN_STOP = 'Pick ■ of a run, then stop what runs on the second press'

const RECORD_KEYS: [string, string][] = [
  ['w', 'The now tab'],
  ['d', 'The diff tab, or back to now'],
  ['o', 'Widen the record, or fold it back'],
  ['p', 'The record’s pictures'],
  ['x', RUN_STOP],
]

const HEALTH_KEY: [string, string] = ['h', 'All findings of the board’s health']

const NEXT_KEYS: [string, string][] = [
  ['g', 'Done on the focused Next item, twice for a rollout item'],
  ['h', 'Drop the focused Next item, twice for a rollout item'],
]

// A key and what it does; a function names an agent once the names are loaded.
type KeyRow = [ReactNode, string | (() => string)]

const SIDE_KEY: KeyRow = ['l', 'In the diff and Files for you: rows or the file of a proposed config.yml']

const KEEP_KEY: KeyRow = ['i', () => `Keep the question: ${agentName('deputy')} stays out`]

const BANTER_KEY: KeyRow = ['b', 'Banter: open its column, Enter writes']

const DESK_PAGE_KEYS: Record<DeskPage, KeyRow[]> = {
  tasks: [
    BANTER_KEY,
    ...RECORD_KEYS,
    ...NEXT_KEYS,
    ['e', 'On the jira tab: group tasks by epic'],
    ['a', 'Start the epic’s ready tasks'],
    ['n', 'Start a chat or a command'],
    HEALTH_KEY,
  ],
  issues: [
    BANTER_KEY,
    ...RECORD_KEYS,
    KEEP_KEY,
    SIDE_KEY,
    ['e', 'On the issues tab: open or closed'],
    ['g', 'The plan of the issue'],
    ['f', 'On a Land ask’s findings: Fix all'],
    ['Enter', 'On a finding: turn Fix and Accept'],
    ['n', 'On the issues tab: new issue'],
    ['s', 'In the deputy view: summarize what happened'],
    ['e', 'On an unread summary: mark it read'],
    HEALTH_KEY,
  ],
  reviews: [
    BANTER_KEY,
    ...RECORD_KEYS,
    [', .', 'In the diff tab: previous / next file'],
    ['f', 'Findings: the next severity, Enter picks it'],
    ['r', 'Rules'],
    HEALTH_KEY,
  ],
  patrol: [
    ['e', 'On the engine tab: engine or runtime'],
    ['Enter', 'On an engine row: open the feature’s columns; on Captures: into the list, then open a capture'],
    ['Enter', 'On an activity row: to its first entry; on an entry: open its record'],
    ['x', 'Dismiss the row, unpin a pin, turn a feature off or on, cancel a delivery or a subscription'],
    ['/', 'In the entries of Events and Calls: the list’s own field'],
    ['a', 'Ask the mechanic about a Garage row'],
    ['s', 'Mark all seen in Garage, the next size of a pin'],
    ['⇧↑ / ⇧↓', 'Move a pin'],
    ['o', 'Garage, Engine, Runtime, Instructions, Pins, an activity list: widen, or fold back'],
    ['n', 'Instructions: new instruction'],
    ['g', 'Critters: gallery or list; Settings: all or the set ones only; Engine: list or scheme'],
    ['p', 'Update the plugin marketplaces'],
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
  ['⇧Esc', 'To the top'],
  ['Space', 'Open the actions of the row; presses nothing'],
]

const FOLD_KEY: [string, string] = ['z', 'Fold or unfold the hero']

const WIDEN_KEY: [string, string] = ['o', 'Widen the block, or fold it back']

const FILES_KEY: [string, string] = [', .', 'In a diff: previous / next file']

export type PathName = 'critters' | 'plans' | 'settings' | 'feature' | 'task' | 'issue' | 'review'

// The keys of each path of columns: Critters to an agent's content, Plans to an item, Settings to a feature's settings,
// a feature to a job's run, a task to a part's diff, an issue or a review to a step's run.
const PATH_KEYS: Record<PathName, KeyRow[]> = {
  settings: [
    ...COLUMN_KEYS,
    ['Enter', 'On a switch: the next value; one that asks, on the second press'],
    ['Enter', 'On a folded entry: unfold it, or fold it back'],
    ['e', 'On an editable key: edit its value, Enter saves'],
    ['x', 'On an editable key: back to its default, on the second press'],
    ['g', 'All settings, or the set ones only'],
    ['/', 'Find a setting by its name or description'],
    WIDEN_KEY,
    FOLD_KEY,
  ],
  plans: [...COLUMN_KEYS, FOLD_KEY],
  critters: [
    ...COLUMN_KEYS,
    ['g', 'Critters: gallery or list'],
    ['i', 'Write to the agent'],
    ['t', 'Open a chat with the agent'],
    ['d', 'Start a sketch'],
    ['x', 'Stop what runs, on the second press'],
    FOLD_KEY,
    ['/', 'Critters: find an agent'],
  ],
  feature: [
    ...COLUMN_KEYS,
    ['r', 'Refresh the job; on a repo card, sync the checkout'],
    ['x', 'Turn the feature off, on the second press, or on; on the Settings tab, an editable key back to its default'],
    ['e', 'On the Settings tab: edit an editable key, Enter saves'],
    WIDEN_KEY,
    ['p', 'Update the plugin marketplaces'],
    ['s', 'Stop the running query, on the second press; in the repo list, the Sync filter'],
    ['g', 'In the repo list, the Kind filter'],
    ['/', 'In the repo list or a card, find a repo by name or tag'],
    ['w', 'Close the kept access'],
    FOLD_KEY,
  ],
  task: [
    ...COLUMN_KEYS,
    WIDEN_KEY,
    ['v', 'The activity'],
    ['w', 'What waits now'],
    ['d', 'The part’s diff'],
    FILES_KEY,
    ...NEXT_KEYS,
    ['x', 'Stop what runs, on the second press'],
    FOLD_KEY,
  ],
  issue: [
    ...COLUMN_KEYS,
    WIDEN_KEY,
    ['v', 'The activity'],
    ['d', 'The diff'],
    KEEP_KEY,
    FILES_KEY,
    SIDE_KEY,
    ['g', 'The plan of the issue'],
    ['f', 'On a Land ask’s findings: Fix all'],
    ['x', RUN_STOP],
    FOLD_KEY,
  ],
  review: [
    ...COLUMN_KEYS,
    WIDEN_KEY,
    ['v', 'The activity'],
    ['d', 'The diff'],
    FILES_KEY,
    ['f', 'The findings; there the next severity, Enter picks'],
    ['x', RUN_STOP],
    FOLD_KEY,
  ],
}

const DESK_OWN = new Set(['j / k', '⇧J / ⇧K', 'Enter', 'o', 'Esc', '/'])

const HINT_KEYS: [string, string][] = [
  ['hold ⌥', 'Show keys on the page'],
  ['⌥⇧ + letter', 'Open the block'],
]

function Keys({ keys }: { keys: KeyRow[] }) {
  return (
    <dl className="text-body">
      {keys.map(([key, what], n) => (
        <div key={n} className="grid break-inside-avoid grid-cols-[7rem_minmax(0,1fr)] gap-x-4 pb-1.5">
          <dt className="min-w-0 font-mono whitespace-nowrap text-mute">{key}</dt>
          <dd className="break-words">{typeof what === 'function' ? what() : what}</dd>
        </div>
      ))}
    </dl>
  )
}

export function KeySection({ title, keys }: { title: string; keys: KeyRow[] }) {
  return (
    <section>
      {/* One box, so a column never ends on the title: WebKit ignores `break-after: avoid`. */}
      <div className="break-inside-avoid">
        <h2 className="my-1.5 border-t border-line pt-3 text-12 text-mute">{title}</h2>
        <Keys keys={keys.slice(0, 1)} />
      </div>
      <Keys keys={keys.slice(1)} />
    </section>
  )
}

type KeyListProps = {
  open: boolean
  setOpen: (o: boolean) => void
  desk?: DeskPage | false // the page whose desk is open: its keys, which the page's own rows and filter give way to
  path?: PathName // the page is drawn as columns, whose keys take the place of the page's
  bridge?: boolean // the header's keys
  main?: boolean // the keys of the page blocks
  children?: ReactNode // the page's actions
}

export function KeyList({ open, setOpen, desk, path, bridge, main, children }: KeyListProps) {
  const shared = desk || path ? KEYS.filter(([key]) => !DESK_OWN.has(key)) : KEYS
  // In Bridge `o` only widens.
  const own = bridge ? shared.filter(([key]) => key !== 'o') : shared
  const named = (key: string, what: string) => {
    if (main && key === 'Esc') return UP
    return main && !desk && !path && key === '/' ? 'Find on the page' : what
  }
  const page = [...own.map(([key, what]): [string, string] => [key, named(key, what)]), ...(bridge ? HEADER_KEYS : [])]
  if (bridge && isBridgeTab()) page.push(['⌥z', 'Switch to Lookout'])
  const keys = keyHintsOn() ? [...page, ...HINT_KEYS] : page
  const short = useShortWindow()
  const foldable = (all: KeyRow[]) => (short ? all.filter(([key]) => key !== 'z') : all)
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
  const viewer = open && document.querySelector('[data-viewer]')
  const size =
    bridge && !viewer ? 'max-h-[85vh] w-[min(80rem,calc(100vw-3rem))]' : 'max-h-[80vh] w-[min(22rem,calc(100vw-1rem))]'
  return (
    <Command.Dialog
      open={open}
      onOpenChange={setOpen}
      label="Keyboard keys"
      overlayClassName="fixed inset-0 z-50 bg-black/30 backdrop-blur-[2px]"
      contentClassName={`fixed top-[10vh] left-1/2 z-50 overflow-y-auto ${size} -translate-x-1/2 rounded-xl border border-line bg-panel px-4 pt-4 pb-2.5 shadow-2xl shadow-black/20`}
    >
      {viewer ? (
        <Keys keys={VIEWER_KEYS} />
      ) : (
        <div className="columns-[22rem] gap-10 [column-rule:1px_solid_var(--color-line)]">
          <Keys keys={keys} />
          {main && <KeySection title="Blocks" keys={blocks} />}
          {desk && (
            <KeySection title="Desk" keys={[...DESK_KEYS, ...DESK_PAGE_KEYS[desk], ...foldable(DESK_MORE_KEYS)]} />
          )}
          {path && <KeySection title="Columns" keys={foldable(PATH_KEYS[path])} />}
          {children}
        </div>
      )}
    </Command.Dialog>
  )
}
