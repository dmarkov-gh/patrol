import { armedTone, armedToneOf } from '../ui/cmd'
import { deskLevelOf } from '../ui/desk-keys'
import { blockKeys, useHasCrew, type At } from './blocks'
import { HEALTH_STOP } from './desk-list'
import { leaveHeld } from './hooks'
import { topHint, walkEsc, type Walk } from './walk'

import type { useAvailable } from '../lib/store'
import type { Tone } from '../lib/types'
import type { DeskAct, DeskEnter, DeskHint } from '../ui/desk'
import type { ArmedKey, DeskCmds, DeskItem, DeskOffer, LevelHint, RowPlan, Spot, useDeskArm } from './desk-shell'
import type { Desk, RecordTab } from './use-desk'

const DESK_SIDES = new Set<string>(['list', 'record'])

// An act that sends no command and leaves for no page opens something beside the record.
export const opensBeside = (a: { cmd?: string; href?: string; leaves?: boolean }) => !a.cmd && !a.href && !a.leaves

type Can = ReturnType<typeof useAvailable>
type Arm = ReturnType<typeof useDeskArm>

type DeskHintsArgs<R extends DeskItem, V extends string> = {
  desk: Desk<R, V>
  keys: boolean
  q: string
  grid?: boolean
  tabbed: boolean
  drawn: RecordTab
  cmds: DeskCmds
  offer?: DeskOffer
  path?: { label: string; run: () => void }
  onLeave?: () => void
  rowHints?: (row: HTMLElement) => (DeskHint | false)[]
  ownHints: (DeskHint | false)[]
  armedKey?: ArmedKey
  level?: LevelHint
  spot: Spot
  row?: HTMLElement
  mainButton?: HTMLElement
  plan?: RowPlan
  main?: { label: string; confirm?: string; cmd?: string; href?: string; tone?: Tone; safe?: boolean }
  can: Can
  rowCan: Can
  mainArm: Arm
  rowArm: Arm
  haltArm: Arm
  halt?: DeskAct
  onRow?: object // the halting act is a row's
  menuEnter?: DeskEnter
  rowItems: (DeskAct | false)[]
  widens?: string
  ownWide: boolean
  strip?: object
  inField: boolean
  waiting: boolean
  healthOn: boolean
  banterOn: boolean
  walk: Walk | null
  focused?: At
  enter: () => void
  enterRow: (row: HTMLElement) => void
  clickStop: () => void
  toMain: () => void
  openRow: (row: HTMLElement) => void
  listMenu: () => void
  toggleWide: () => void
  runHalt: () => void
  back: (from?: Element) => void
  move: (d: 1 | -1) => void
  toBanter: () => void
  openFind: () => void
  openKeys: () => void
  pictures?: () => void // set while the record draws pictures
}

// The keys a desk's footer draws, and what it says while one waits for its second press.
export function useDeskHints<R extends DeskItem, V extends string>({
  desk,
  keys,
  q,
  grid,
  tabbed,
  drawn,
  cmds,
  offer,
  path,
  onLeave,
  rowHints,
  ownHints,
  armedKey,
  level,
  spot,
  row,
  mainButton,
  plan,
  main,
  can,
  rowCan,
  mainArm,
  rowArm,
  haltArm,
  halt,
  onRow,
  menuEnter,
  rowItems,
  widens,
  ownWide,
  strip,
  inField,
  waiting,
  healthOn,
  banterOn,
  walk,
  focused,
  enter,
  enterRow,
  clickStop,
  toMain,
  openRow,
  listMenu,
  toggleWide,
  runHalt,
  back,
  move,
  toBanter,
  openFind,
  openKeys,
  pictures,
}: DeskHintsArgs<R, V>): { walkedKeys: DeskHint[]; name: string; again: string | undefined; againTone: Tone } {
  const { cur, hot, open } = desk
  const crew = useHasCrew()

  const inLevel = hot ? undefined : level
  const onHealth = desk.off === HEALTH_STOP
  const enterHint = (): DeskHint | false => {
    if (onHealth) return { keys: '⏎', keep: true, label: 'open', beside: true, onPress: clickStop }
    if (desk.more !== undefined) return { keys: '⏎', keep: true, label: 'show more', onPress: clickStop }
    if (!cur || inLevel?.field) return false
    const hint = { keys: '⏎', keep: true, onPress: () => void (row && !mainButton ? enterRow(row) : enter()) }
    if (open === 'ask') return !!menuEnter && { ...hint, label: menuEnter.label, tone: menuEnter.tone ?? 'you' }
    if (hot && path) return { ...hint, label: path.label, tone: 'accent', beside: true, onPress: path.run }
    const into = { ...hint, beside: true, onPress: toMain }
    if (hot) return { ...into, label: cmds.into ?? 'open', tone: offer ? 'you' : 'accent' }
    if (spot.toggles) return { keys: '⏎', keep: true, label: 'toggle' }
    if (spot.presses) return { keys: '⏎', keep: true, label: 'press' }
    if (mainButton?.dataset.armed) return { ...hint, label: mainButton.title, tone: armedToneOf(mainButton) }
    if (row && !mainButton) {
      if (!plan?.label || (plan.start && !rowCan.ok)) return false
      if (rowArm.armed && plan.confirm) return { ...hint, label: plan.confirm, tone: plan.arms }
      return { ...hint, label: plan.label, tone: plan.tone, beside: plan.beside }
    }
    if (offer && drawn !== 'now' && tabbed) return { ...hint, label: 'now tab', tone: 'accent', beside: true }
    if (offer) return { ...hint, label: offer.label, tone: 'you', beside: !mainButton }
    if (!main || (main.cmd && !can.ok)) return false
    if (mainArm.armed) return { ...hint, label: main.confirm ?? main.label, tone: armedTone(main.tone, main.safe) }
    return { ...hint, label: main.label, tone: 'accent', beside: opensBeside(main) }
  }
  // A control of its own has no actions: Space never opens its owner's from it.
  const onControl = !hot && !!(spot.presses || spot.toggles)
  const spaceHint: DeskHint | false = onHealth
    ? { keys: 'space', label: 'open', keep: true, onPress: clickStop }
    : !!cur &&
      !onControl &&
      (!!row || rowItems.some(Boolean)) && {
        keys: 'space',
        label: 'actions',
        keep: true,
        onPress: () => void (row ? openRow(row) : listMenu()),
      }
  const widenHint: DeskHint | false = !!widens &&
    !!cur && { keys: 'o', label: ownWide ? 'fold back' : 'widen', keep: true, onPress: toggleWide }
  const haltHint: DeskHint | false = !!halt && {
    keys: 'x',
    label: haltArm.armed ? (halt.confirm ?? halt.label) : halt.label.toLowerCase(),
    tone: haltArm.armed ? 'fail' : undefined,
    keep: true,
    onPress: runHalt,
  }
  const above = drawn !== 'now' || q ? 'back' : 'blocks'
  const outer = hot ? above : 'list'
  const escLabel = strip ? 'fold back' : outer
  const escHint: DeskHint = { keys: 'esc', label: 'row', keep: true, onPress: () => void back() }
  const columnHints: (DeskHint | false)[] = inField
    ? [{ keys: '⌘⏎', keep: true, label: 'send' }, { keys: 'tab', keep: true, label: 'feed' }, escHint]
    : [
        { keys: '↑↓', label: 'move', keep: true, onPress: () => move(1) },
        { keys: '?', label: 'keys', onPress: openKeys },
        escHint,
      ]
  const listHints: (DeskHint | false)[] = [
    onHealth ? enterHint() : { keys: '⏎', keep: true, label: 'write', beside: true, onPress: toBanter },
    { keys: '↑↓', label: 'move', keep: true, onPress: () => move(1) },
    spaceHint,
    { keys: '?', label: 'keys', onPress: openKeys },
    { keys: 'esc', label: 'close banter', keep: true, onPress: () => void back() },
  ]
  const hints: (DeskHint | false)[] = [
    enterHint(),
    { keys: hot && !grid ? '↑↓' : '←↑↓→', label: 'move', keep: true, onPress: () => move(1) },
    spaceHint,
    widenHint,
    !!pictures && { keys: 'p', label: 'pictures', keep: true, onPress: pictures },
    !!q && { keys: '/', label: `find: ${q}`, tone: 'accent', onPress: openFind },
    ...(row && rowHints ? rowHints(row) : []),
    (haltArm.armed || !!onRow) && haltHint,
    ...ownHints.filter(h => h && h.keep),
    { keys: '?', label: 'keys', onPress: openKeys },
    !!inLevel?.up && { keys: '↑', label: 'text', keep: true, onPress: () => void deskLevelOf(inLevel.at)?.up() },
    {
      keys: 'esc',
      label: waiting ? 'cancel' : (inLevel?.esc ?? escLabel),
      keep: true,
      onPress: () => void back(inLevel?.at),
    },
  ]
  // A framed block and the ones outside the desk's own two sides name their own keys, save under the question menu.
  const ownKeys = focused && (focused.framed || !!focused.column || !DESK_SIDES.has(focused.block))
  const block = keys && open !== 'ask' && ownKeys ? focused : undefined
  // Only the column's frame leaves a pinned sub-page.
  const leave: DeskHint | false = !!onLeave &&
    block?.block === 'list' &&
    !block.column && { keys: 'esc', label: 'back', keep: true, onPress: () => void (leaveHeld() || onLeave()) }
  const blockHints = block && [...(block.block === 'record' ? [spaceHint] : []), ...blockKeys(block, crew), leave]
  const healthHints: (DeskHint | false)[] = [
    { keys: '⏎', keep: true, label: 'open', beside: true },
    { keys: '←↑↓→', label: 'move', keep: true, onPress: () => move(1) },
    { keys: '?', label: 'keys', onPress: openKeys },
    { keys: 'esc', label: 'back', keep: true, onPress: () => void back() },
  ]
  const bantering = hot ? listHints : columnHints
  const deskHints = banterOn ? bantering : hints
  const shownKeys = (blockHints ?? (healthOn ? healthHints : deskHints)).filter(h => !!h)
  const escKeys =
    walk?.on && !waiting && !inLevel ? [...shownKeys.filter(h => h.keys !== 'esc'), walkEsc(walk)] : shownKeys
  const listed = focused?.block === 'list' && focused.framed && !focused.column
  const atRoot = listed && !strip && !ownWide && !healthOn && !banterOn && !q && drawn === 'now'
  const walkedKeys = walk && !atRoot ? [...escKeys, topHint(walk)] : escKeys
  // The tone of the press Enter waits for.
  const enterArmed =
    (mainArm.armed ? armedTone(main?.tone, main?.safe) : undefined) ??
    (rowArm.armed ? (plan?.arms ?? 'fail') : undefined) ??
    focused?.armed
  const armedCap = (enterArmed ? '⏎' : undefined) ?? (haltArm.armed ? 'x' : armedKey?.key)
  const again = armedCap && `Press ${armedCap} again`
  const againTone = enterArmed ?? (haltArm.armed ? 'fail' : (armedKey?.tone ?? 'fail'))
  // What is selected: the block, else the row or Health; with no row, the view.
  // A ref that is the row's type names nothing: the title does.
  const curName = cur && ((!cur.log && !cur.typeRef && cur.ref) || cur.title)
  const picked = (onHealth ? 'health' : curName) || desk.mode
  const name = block?.name ?? (banterOn && !hot ? 'banter' : picked)
  return { walkedKeys, name, again, againTone }
}
