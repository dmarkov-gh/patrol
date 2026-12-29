import { useEffect, useId, useRef, useSyncExternalStore } from 'react'

import { fixtureState } from '../fixtures/fixture'
import { isDry, run } from '../lib/api'
import { clearDraft } from '../lib/drafts'
import { setPersistent, useBoard, watchBoard } from '../lib/store'

import type { CommandArgs, CommandName } from '../api/manifest'
import type { Reply } from '../api/tracker'
import type { CommandRow } from '../api/web'
import type { Board } from '../lib/types'

// What a held form sent, so every surface of the ask shows it.
export type Kept = {
  text?: string
  files?: File[]
  thumbs?: string[]
  replies?: Reply[]
  picks?: Partial<Record<number, 'fix' | 'accept'>>
  reviewers?: string[]
  draft?: boolean
  chosen?: number[]
  drafts?: Record<number, string>
  mr?: { open?: boolean; subject?: string; description?: string }
}

type Lock = {
  kept?: Kept
  // A command patrol runs after the POST returns; `draft` is cleared on ok and comes back if the command fails.
  command?: { cmd: string; target: string; seen?: number; draft?: string }
  // Asked on a board change: whether what the held form waits for came with its ask unchanged.
  over?: Over
}

export type Over = (b: Board) => Promise<boolean>

// The locks of the pressed asks by key, outside any component: a remount or another surface finds them.
const locks = new Map<string, Lock>()
// The failed row that freed the last lock of a key, until its next press.
const failures = new Map<string, CommandRow>()
const listeners = new Set<() => void>()
const emit = () => listeners.forEach(l => l())

const subscribe = (l: () => void) => {
  listeners.add(l)
  return () => {
    listeners.delete(l)
  }
}

function takeLock(key: string, lock: Lock) {
  if (locks.has(key)) return false
  locks.set(key, lock)
  failures.delete(key)
  emit()
  return true
}

// True when `lock` was still the one held.
function freeLock(key: string, lock: Lock) {
  if (locks.get(key) !== lock) return false
  locks.delete(key)
  emit()
  return true
}

export function dropLocks(prefix: string) {
  const gone = [...locks.keys(), ...failures.keys()].filter(k => k.startsWith(prefix))
  gone.forEach(k => {
    locks.delete(k)
    failures.delete(k)
  })
  if (gone.length) emit()
}

// A new failed row frees one lock and puts its draft back. Asks may share a row, which shows its last run: the lock
// sent last goes, and the others count the row as seen.
function settle(rows: CommandRow[]) {
  for (const row of rows) {
    if (row.state !== 'failed') continue
    const fresh = [...locks].filter(
      ([, { command: c }]) => c?.cmd === row.cmd && c.target === (row.target ?? '') && c.seen !== row.ts,
    )
    const last = fresh.at(-1)
    if (!last) continue
    for (const [, { command }] of fresh) if (command) command.seen = row.ts
    const [key, lock] = last
    failures.set(key, row)
    freeLock(key, lock)
    const draft = lock.command?.draft
    if (draft) setPersistent('draft:' + draft, lock.kept?.text ?? '')
  }
}

const asking = new WeakSet<Lock>()

function expire(b: Board) {
  // The preview's board never moves, so `over` would free a sent form at once.
  if (fixtureState() === 'sent') return
  for (const [key, lock] of locks) {
    if (!lock.over || asking.has(lock)) continue
    asking.add(lock)
    // A failed read asks again on the next change.
    void lock
      .over(b)
      .then(over => over && freeLock(key, lock))
      .catch(() => false)
      .finally(() => asking.delete(lock))
  }
}

// The locks hear the board with their forms closed too: it drops a failed row in time.
let watching = false
function watch() {
  if (watching) return
  watching = true
  watchBoard(b => {
    settle(b.commands ?? [])
    expire(b)
  })
}

const useLock = (key: string) => useSyncExternalStore(subscribe, () => locks.get(key))

// Which of the keys are held now.
export function useHeldKeys(keys: string[]): string[] {
  const held = useSyncExternalStore(subscribe, () => keys.filter(k => locks.has(k)).join('\n'))
  return held ? held.split('\n') : []
}

export type Hold = {
  held: boolean
  kept?: Kept
  send: (go: () => Promise<boolean>, kept?: Kept, over?: Over) => Promise<boolean>
}

// Busy from the call; after an ok send every holder of `ask` stays busy, and with no `ask` it frees.
// A number is the id of an item's ask; any other kind of ask names itself in a string.
export function useHeld(ask: number | string | undefined): Hold {
  const own = useId()
  let key = 'local:' + own
  if (ask !== undefined) key = typeof ask === 'number' ? 'ask:' + ask : ask
  const lock = useLock(key)
  const send = async (go: () => Promise<boolean>, kept?: Kept, over?: Over) => {
    const mine: Lock = { kept, over }
    if (over) watch()
    if (!takeLock(key, mine)) return false
    const ok = await go()
    if (!ok || ask === undefined || isDry()) freeLock(key, mine)
    return ok
  }
  return { held: !!lock, kept: lock?.kept, send }
}

const SEEN_MS = 500

// Each press held back starts the wait again.
function heldBack(till: { current: number }) {
  const now = performance.now()
  if (now >= till.current) return false
  till.current = Math.max(till.current, now + SEEN_MS)
  return true
}

// Presses meant for what was there before never answer a question the user has not seen: `held` until SEEN_MS after
// its first frame, or until `seen`.
export function useUnseen(on: boolean) {
  const till = useRef(on ? Infinity : 0)
  useEffect(() => {
    const frame = requestAnimationFrame(() => {
      if (till.current) till.current = performance.now() + SEEN_MS
    })
    return () => cancelAnimationFrame(frame)
  }, [])
  return {
    held: () => heldBack(till),
    seen: () => {
      till.current = 0
    },
  }
}

type CommandHold = {
  held: boolean
  kept?: Kept
  // The failed row of this key's last press, while the board has it.
  failed?: CommandRow
  // `draft` names the stored draft that holds `kept.text`; `over` as in useHeld.
  send: <C extends CommandName>(
    cmd: C,
    args: CommandArgs[C],
    kept?: Kept,
    draft?: string,
    over?: Over,
  ) => Promise<boolean>
}

// useHeld for a command patrol runs after the POST returns: a new failed row of it on the board frees the hold too.
// `target` is that row's.
export function useHeldCommand(key: string, target: string): CommandHold {
  const rows = useBoard()?.commands
  const lock = useLock(key)
  const freed = useSyncExternalStore(subscribe, () => failures.get(key))
  const failed =
    freed &&
    rows?.find(c => c.state === 'failed' && c.cmd === freed.cmd && c.target === freed.target && c.ts === freed.ts)
  useEffect(() => {
    if (rows) settle(rows)
  }, [rows, lock])
  const send = async <C extends CommandName>(
    cmd: C,
    args: CommandArgs[C],
    kept?: Kept,
    draft?: string,
    over?: Over,
  ) => {
    const seen = rows?.find(c => c.cmd === cmd && (c.target ?? '') === target)?.ts
    const mine: Lock = { kept, command: { cmd, target, seen, draft }, over }
    watch()
    if (!takeLock(key, mine)) return false
    const ok = await run(cmd, args)
    if (ok && draft && locks.get(key) === mine) void clearDraft(draft)
    if (!ok || isDry()) freeLock(key, mine)
    return ok
  }
  return { held: !!lock, kept: lock?.kept, failed, send }
}
