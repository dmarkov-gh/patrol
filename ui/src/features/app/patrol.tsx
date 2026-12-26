import clsx from 'clsx'
import { Braces, Database, FileCode, ListChecks, PawPrint, RotateCw, ScrollText, Settings } from 'lucide-react'
import { Suspense, useContext, useState, type ReactNode } from 'react'

import { usePatrolStage } from './stage'
import {
  Cmd,
  Crew,
  CREW_ANCHOR,
  Critter,
  CRITTERS_ROUTE,
  DEVKUBE_PREFIX,
  Hero,
  HeroBox,
  headIcon,
  href,
  members,
  Meta,
  NavRow,
  PageBody,
  PageMenuContext,
  pageRoute,
  pillOf,
  PLANS_ROUTE,
  plansMeta,
  DeskSkeleton,
  startUpdate,
  useAnchor,
  useAnchorFlash,
  useBoard,
  useHealth,
  useNavNow,
  usePanel,
  usePlans,
  type BlockView,
} from '../../sdk'
import {
  Garage,
  InstructionsRow,
  PinsBlock,
  pinsFold,
  pinsOf,
  pinsOrder,
  pinsPlace,
  PinsSkeleton,
} from '../../sdk/patrol'
import { Activity } from './activity'
import { NoticeAlerts } from './alerts'
import { Engine } from './engine'
import { LazyPatrolDesk } from './lazy'
import { PatrolBlockPage } from './wide'

import type { Act, Board, ListDesk, ListPage, MenuItem } from '../../sdk'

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
    safe: true,
    onSelect: startUpdate,
    button: (
      <Cmd
        cmd=""
        icon={<RotateCw className="size-3.5" />}
        confirm={RESTART}
        safe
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
  const pageMenu = useContext(PageMenuContext)
  const stage = usePatrolStage(b)
  const h = useHealth()
  const pill = pillOf(h)
  const own = h.connected && !h.stale && !h.update
  const status = own ? stage.status : pill.text
  const tone = own ? stage.tone : pill.tone
  return (
    <Hero
      who="patrol"
      mascot={size => <Critter kind="patrol" name="patrol" mood={stage.mood} size={size} />}
      act={{ kind: 'node', id: 'stage', node: stage.node, line: stage.line, title: stage.line }}
      title="Patrol"
      tone={tone}
      now={useNavNow('patrol')}
      state={status}
      crew={<Crew scope={{ kind: 'patrol' }} id={CREW_ANCHOR} />}
      actions={patrolActions(b, pageMenu)}
    />
  )
}

const foldOf = (anchor: string) => {
  if (anchor === CREW_ANCHOR) return anchor
  if (!anchor.startsWith(DEVKUBE_PREFIX)) return undefined
  return 'feature-kind'
}

function PlansRow() {
  const { plans } = usePlans()
  return (
    <NavRow
      to={PLANS_ROUTE}
      icon={ListChecks}
      label="Plans"
      note={plans && <Meta items={plansMeta(plans, false, true)} />}
    />
  )
}

type PatrolPageProps = {
  view?: BlockView
  q: string // the desk's find text
  setQ: (q: string) => void
  critters?: ReactNode // the desk's Critters
  plans?: ReactNode // the desk's Plans
  settings?: ReactNode // the desk's Settings
  config?: ReactNode // the desk's Config
  feature?: (name: string, wide: boolean) => ReactNode // the desk's record of a feature
  list?: (page: ListPage, desk: ListDesk) => ReactNode // a list of the desk's activity
  path?: ReactNode // the columns that stand in place of the desk
}

// Lookout's blocks, or in Bridge the desk under the hero.
export function PatrolPage(props: PatrolPageProps) {
  const { view, q, setQ, critters, plans, settings, config, feature, list, path } = props
  const b = useBoard()
  const panel = usePanel()
  const pageMenu = useContext(PageMenuContext)
  const anchor = useAnchor()
  const desk = !panel && !view
  // The desk and the expanded Garage flash their own anchors once loaded; flashing here would drop them first.
  useAnchorFlash(foldOf, !!b && view !== 'garage' && (!desk || anchor === CREW_ANCHOR))
  const [editing, setEditing] = useState(false)
  if (!b) return null
  if (view) return <PatrolBlockPage view={view} />
  if (desk)
    return (
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        <HeroBox>
          <PatrolHero b={b} />
        </HeroBox>
        <Suspense fallback={<DeskSkeleton />}>
          {path ?? (
            <LazyPatrolDesk
              q={q}
              setQ={setQ}
              heroActs={patrolActions(b, pageMenu)}
              critters={critters}
              plans={plans}
              settings={settings}
              config={config}
              feature={feature}
              list={list}
            />
          )}
        </Suspense>
      </div>
    )
  const links = (
    <div className="flex flex-col border-b border-line">
      <InstructionsRow list={b.instructions} use={b.instruction_use ?? []} />
      <NavRow to={CRITTERS_ROUTE} icon={PawPrint} label="Critters" note={members().length + ' roles'} />
      <PlansRow />
    </div>
  )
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
  return (
    <div className="flex flex-col">
      <PatrolHero b={b} />
      <PageBody>
        {place === 'top' && drawn}
        <NoticeAlerts b={b} />
        <Garage b={b} />
        <Engine b={b} />
        <Activity />
        {links}
        {place === 'bottom' && drawn}
      </PageBody>
    </div>
  )
}
