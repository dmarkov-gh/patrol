import clsx from 'clsx'
import { Braces, Database, FileCode, PawPrint, RotateCw, ScrollText, Settings } from 'lucide-react'
import { useContext, useState } from 'react'

import { usePatrolStage } from './stage'
import {
  Cmd,
  Crew,
  CREW_ANCHOR,
  Critter,
  CRITTERS_ROUTE,
  DEVKUBE_PREFIX,
  Hero,
  headIcon,
  href,
  members,
  NavRow,
  PageMenuContext,
  pageRoute,
  pillOf,
  startUpdate,
  useAnchorFlash,
  useBoard,
  useHealth,
  useNavNow,
  usePair,
  usePanel,
  type BlockView,
} from '../../sdk'
import {
  Garage,
  GarageNav,
  InstructionsRow,
  PinsBlock,
  pinsFold,
  pinsOf,
  pinsOrder,
  pinsPlace,
  PinsSkeleton,
} from '../../sdk/patrol'
import { Activity, ActivityNav } from './activity'
import { NoticeAlerts } from './alerts'
import { Engine, EngineNav } from './engine'
import { RuntimeNav } from './runtime'
import { PatrolBlockPage, PatrolWide } from './wide'

import type { Act, Board, MenuItem } from '../../sdk'

const RESTART = 'Rebuild patrol, refresh the sidebar and reload this page?'

const pageAct = (label: string, page: string, Icon: typeof Settings): Act => ({
  label,
  icon: <Icon className="size-4" />,
  href: href(...pageRoute(page)),
  button: (
    <a
      href={href(...pageRoute(page))}
      title={label}
      aria-label={label}
      className={clsx(headIcon, 'border-line bg-panel hover:bg-hover')}
    >
      <Icon className="size-3.5" />
    </a>
  ),
})

// Every action of the hero, for `⋯`, with the page's own items (the pin item of Garage, Engine or Activity) before the build line.
export const patrolActions = (b: Board, page: MenuItem[] = []): (Act | false)[] => [
  {
    label: 'Restart',
    icon: <RotateCw className="size-4" />,
    confirm: RESTART,
    onSelect: startUpdate,
    button: (
      <Cmd
        cmd=""
        icon={<RotateCw className="size-3.5" />}
        confirm={RESTART}
        title="Restart: rebuild patrol and reload this page"
        className="size-7 justify-center !px-0"
        onPress={startUpdate}
      />
    ),
  },
  pageAct('Settings', 'settings', Settings),
  pageAct('Config', 'config', FileCode),
  { label: 'Open patrol.db', icon: <Database className="size-4" />, cmd: 'db' },
  { label: 'Open log', icon: <ScrollText className="size-4" />, cmd: 'log' },
  { label: 'Board JSON', icon: <Braces className="size-4" />, href: '/patrol/api/board' },
  ...page,
  !!b.version && { label: `Build ${b.version}`, info: true },
]

// Patrol's robot and everything it does now.
export function PatrolHero({ b }: { b: Board }) {
  const panel = usePanel()
  const pageMenu = useContext(PageMenuContext)
  const stage = usePatrolStage(b)
  const h = useHealth()
  const pill = pillOf(h)
  const own = h.connected && !h.stale && !h.update
  const status = own ? stage.status : pill.text
  const tone = own ? stage.tone : pill.tone
  return (
    <Hero
      band={panel}
      who="patrol"
      mascot={size => <Critter kind="patrol" name="patrol" mood={stage.mood} size={size} />}
      act={{ kind: 'node', id: 'stage', node: stage.node, line: stage.line, title: stage.line }}
      title="Patrol"
      tone={tone}
      now={useNavNow('patrol')}
      state={status}
      extra={<Crew scope={{ kind: 'patrol' }} id={CREW_ANCHOR} />}
      actions={patrolActions(b, pageMenu)}
    />
  )
}

const foldOf = (anchor: string) => {
  if (anchor === CREW_ANCHOR) return anchor
  if (!anchor.startsWith(DEVKUBE_PREFIX)) return undefined
  return 'feature-kind'
}

export function PatrolPage({ view }: { view?: BlockView }) {
  const b = useBoard()
  const panel = usePanel()
  const { paired } = usePair()
  // A wide tab never draws Pins alone.
  const expanded = view && (panel ? !paired : view !== 'pins') ? view : undefined
  // The expanded Garage flashes its own anchor after its card loads; flashing here would drop it first.
  useAnchorFlash(foldOf, !!b && expanded !== 'garage')
  const [editing, setEditing] = useState(false)
  if (!b) return null
  if (expanded) return <PatrolBlockPage view={expanded} />
  if (!panel) return <PatrolWide b={b} />
  const links = [
    <InstructionsRow key="instructions" list={b.instructions} use={b.instruction_use ?? []} />,
    <NavRow key="critters" to={CRITTERS_ROUTE} icon={PawPrint} label="Critters" note={members().length + ' roles'} />,
  ]
  const place = b.pins ? pinsPlace(b.pins) : 'top'
  const pins = b.pins ? pinsOf(b.pins) : undefined
  const drawn =
    b.pins && pins ? (
      <PinsBlock
        pins={pins}
        order={pinsOrder(b.pins)}
        place={place}
        fold={pinsFold(b.pins)}
        editing={editing}
        onEdit={() => setEditing(true)}
        onDone={() => setEditing(false)}
      />
    ) : (
      <PinsSkeleton />
    )
  if (paired) {
    return (
      <div className="flex flex-col">
        <PatrolHero b={b} />
        {place === 'top' && drawn}
        <div className="flex flex-col border-b border-line">
          <GarageNav b={b} />
          <EngineNav b={b} />
          <RuntimeNav />
          <ActivityNav />
          {links}
        </div>
        {place === 'bottom' && drawn}
      </div>
    )
  }
  return (
    <div className="flex flex-col">
      <PatrolHero b={b} />
      <NoticeAlerts b={b} />
      {place === 'top' && drawn}
      <Garage b={b} />
      <Engine b={b} />
      <Activity />
      <div className="flex flex-col border-b border-line">{links}</div>
      {place === 'bottom' && drawn}
    </div>
  )
}
