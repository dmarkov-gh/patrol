import { useContext, type ReactNode } from 'react'
import clsx from 'clsx'
import { Bot, CircleDashed, Coffee, Inbox } from 'lucide-react'
import { AnimatePresence, motion, useReducedMotion } from 'motion/react'

import {
  Critter,
  GridSpots,
  href,
  perRowOf,
  roomOf,
  Spot,
  SpotCell,
  spotOf,
  STEWARD,
  talkChip,
  TalkSpot,
  useEdges,
  useLoadedBoard,
  useSpotRoom,
  useUserAct,
  youSpot,
  type Say,
} from '../../sdk'
import { leaderRunSpot, useNextSpot } from '../../sdk/patrol'

import type { GridSpot, IssueRow, SlotItem, TalkRow } from '../../sdk'

export type { Say }

const INBOX_MAX = 4
const CHIP_H = 18
const CHIP_W = 40
const CHIP_GAP = 4
const CHIP_FADE = '6px'

// The height of `lines` chip rows.
const chipsHeight = (lines: number) => lines * (CHIP_H + CHIP_GAP) - CHIP_GAP

// New issues drop in as cards; the steward walks over to read them until a lead takes one.
export function InboxSpot({ fresh }: { fresh: IssueRow[] }) {
  const cell = useContext(SpotCell)
  const lines = cell && Math.max(1, roomOf(cell.rows, CHIP_H, CHIP_GAP))
  // The critter takes one chip's room; the chips that do not fit fold into +N.
  const per = cell && Math.max(1, perRowOf(cell.cols, CHIP_W) - 1)
  const cap = lines && per ? Math.min(INBOX_MAX, lines * per) : INBOX_MAX
  const shown = fresh.slice(0, fresh.length > cap ? Math.max(1, cap - 1) : cap)
  return (
    <Spot icon={Inbox} label="Inbox" text={fresh.length + ' new'}>
      <motion.span initial={{ x: -24, opacity: 0 }} animate={{ x: 0, opacity: 1 }} transition={{ duration: 0.6 }}>
        <Critter kind="steward" name="steward" mood="busy" size={28} />
      </motion.span>
      <span
        className={clsx('flex flex-wrap items-end gap-1 pb-0.5', lines && 'overflow-hidden')}
        style={lines ? { maxHeight: chipsHeight(lines) } : undefined}
      >
        <AnimatePresence initial={false}>
          {shown.map(i => (
            <motion.a
              key={i.id}
              href={href('issues', 'issue', String(i.id))}
              title={i.text.split('\n')[0]}
              initial={{ y: -18, opacity: 0, rotate: -8 }}
              animate={{ y: 0, opacity: 1, rotate: 0 }}
              exit={{ opacity: 0, transition: { duration: 0.15 } }}
              transition={{ type: 'spring', bounce: 0.45, duration: 0.6 }}
              className="rounded border border-line bg-panel px-1 font-mono text-time leading-[16px] text-accent shadow-sm"
            >
              #{i.id}
            </motion.a>
          ))}
        </AnimatePresence>
        {fresh.length > shown.length && <span className="text-time text-mute">+{fresh.length - shown.length}</span>}
      </span>
    </Spot>
  )
}

// A spot's chips, wrapped; those that do not fit scroll inside it.
export function ChipScroll({ children }: { children: ReactNode }) {
  const lines = useSpotRoom(CHIP_H, CHIP_GAP)
  const { ref, top, bottom } = useEdges()
  const mask = `linear-gradient(to bottom, ${top ? `transparent, #000 ${CHIP_FADE}` : '#000'}, ${bottom ? `#000 calc(100% - ${CHIP_FADE}), transparent` : '#000'})`
  return (
    <span
      ref={ref}
      className={clsx(
        'flex min-w-0 flex-1 flex-wrap items-end gap-1',
        lines !== undefined && '[scrollbar-width:none] overflow-y-auto [&::-webkit-scrollbar]:hidden',
      )}
      style={{
        maxHeight: lines !== undefined ? chipsHeight(Math.max(1, lines)) : undefined,
        maskImage: top || bottom ? mask : undefined,
      }}
    >
      {children}
    </span>
  )
}

// The issues at work outside the slots, a chip each in its tone with what it does: they drop in and fade out on leaving.
export function OutsideSpot({ items, wide }: { items: SlotItem[]; wide?: boolean }) {
  const calm = !!useReducedMotion()
  return (
    <Spot icon={CircleDashed} label="Outside slots" text={String(items.length)} wide={wide}>
      <ChipScroll>
        <AnimatePresence initial={false}>
          {items.map(it => (
            <motion.span
              key={it.id}
              data-slot={it.id}
              data-items={it.items.join(' ')}
              title={[it.id, it.note].filter(Boolean).join(' ')}
              className={clsx(
                't-' + it.tone,
                'chip-t ring-t inline-flex h-[18px] items-center gap-1 rounded-md px-1.5 font-mono text-time',
              )}
              initial={calm ? false : { y: -18, opacity: 0, rotate: -8 }}
              animate={{ y: 0, opacity: 1, rotate: 0 }}
              exit={{ opacity: 0, transition: { duration: calm ? 0 : 0.15 } }}
              transition={calm ? { duration: 0 } : { type: 'spring', bounce: 0.45, duration: 0.6 }}
            >
              {it.id}
              {it.note && <span className="font-sans text-10h opacity-80">{it.note}</span>}
            </motion.span>
          ))}
        </AnimatePresence>
      </ChipScroll>
    </Spot>
  )
}

export const ON_BREAK: Say = {
  text: 'On a break',
  sub: 'intake paused · finishing what is in hand',
  tone: 'idle',
  icon: Coffee,
}

// What the steward does itself, on the grid from the leader set; with no spot, what it says.
export function StewardStage({
  fresh,
  outside,
  talk,
  stopping,
  say,
  deputy,
}: {
  fresh: IssueRow[]
  // The issues with work outside the slots, the groom and the land.
  outside?: SlotItem[]
  talk?: TalkRow[]
  stopping: boolean
  say?: Say
  deputy?: GridSpot
}) {
  const b = useLoadedBoard()
  const you = useUserAct(t => t.startsWith('issue:') || t.startsWith('ask:') || t === 'area:steward')
  const next = useNextSpot(b, STEWARD)
  return (
    <GridSpots
      say={say}
      spots={[
        deputy,
        leaderRunSpot(b, STEWARD),
        next,
        you && youSpot(you),
        fresh.length > 0 &&
          spotOf('inbox', <InboxSpot key="inbox" fresh={fresh} />, { chip: { text: `${fresh.length} new` } }),
        !!outside?.length &&
          spotOf('outside', <OutsideSpot key="outside" items={outside} />, {
            chip: { text: String(outside.length) },
          }),
        stopping &&
          spotOf(
            'stop',
            <Spot key="stop" icon={Bot} label="Patrol" text="stopping, waits for the steward">
              <Critter kind="patrol" name="patrol" mood="busy" size={28} />
            </Spot>,
            { label: 'Patrol', icon: Bot, busy: true, chip: { text: 'stopping' } },
          ),
        !stopping &&
          !!talk?.length &&
          spotOf(
            'talk',
            <TalkSpot
              key="talk"
              rows={talk}
              label="Patrol"
              icon={Bot}
              end={<Critter kind="patrol" name="patrol" mood="busy" size={28} />}
            />,
            { label: 'Patrol', icon: Bot, chip: talkChip(talk) },
          ),
      ]}
    />
  )
}
