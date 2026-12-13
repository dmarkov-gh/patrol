import { Eye, Inbox, ListChecks, Play, RotateCcw, Ship } from 'lucide-react'
import { AnimatePresence, motion } from 'motion/react'
import { useEffect, useRef, useState } from 'react'

import { Sockets, type SlotItem } from '../../scene/beats'
import { Critter, type Pose } from '../../scene/critter'
import { OutsideSpot } from '../../features/issues'
import { Hero } from '../../scene/hero'
import { Spot, Spots } from '../../scene/spots'
import { Cmd } from '../../ui/cmd'
import { Switch } from '../../ui/switch'
import { AskRow } from '../leader/hero'
import { Caption } from './item'

import type { LucideIcon } from 'lucide-react'
import type { HeroBeat } from '../../app/nav-marks'
import type { Tone } from '../../lib/types'
import type { SceneAct } from '../../scene/scene'

type Kind =
  | 'spot-ok'
  | 'spot-fail'
  | 'spawn'
  | 'unspawn'
  | 'in'
  | 'slot-ok'
  | 'slot-fail'
  | 'move'
  | 'answer'
  | 'groom'
  | 'land'
  | 'outside-ok'
  | 'outside-fail'
type SpotDef = [LucideIcon, string, string, string]

type Leader = {
  who: string
  kind: string
  title: string
  spots: SpotDef[]
  made: SpotDef
  line: string
  slots: number
  ask: string
}

const LEADERS: Leader[] = [
  {
    who: 'steward',
    kind: 'steward',
    title: 'Steward',
    spots: [
      [Play, 'Run', '#97 · coder', 'codes the fix'],
      [Inbox, 'Inbox', '3 new', '#100 #1002'],
    ],
    made: [Play, 'Run', '#98 · reviewer', 'reads the diff'],
    line: 'coding #97 · triage #100',
    slots: 4,
    ask: 'Steward hero shows the running duty',
  },
  {
    who: 'foreman',
    kind: 'pelican',
    title: 'Foreman',
    spots: [
      [ListChecks, 'Parts', 'DEMO-12 · 2 of 3', 'checks on api'],
      [Ship, 'Ship', 'DEMO-9', 'waits for CI'],
    ],
    made: [Ship, 'Ship', 'DEMO-14', 'squash and push'],
    line: 'checks DEMO-12 · ship DEMO-9',
    slots: 3,
    ask: 'DEMO-12 api: the test step needs a devkube',
  },
  {
    who: 'inspector',
    kind: 'chameleon',
    title: 'Inspector',
    spots: [
      [Eye, 'Review', '!412 · review', 'reads the diff'],
      [ListChecks, 'Rules', '3 on', 'comment · approve'],
    ],
    made: [Eye, 'Review', '!415 · review', 'reads the diff'],
    line: 'review !412 · refute !409',
    slots: 6,
    ask: '!412: pick the findings to post',
  },
]

function anchorOf(l: Leader, i: number) {
  if (i === 0) return 'run'
  return i === l.spots.length ? 'made' : undefined
}

const stage = (l: Leader, made: boolean, outside: SlotItem[]): SceneAct => ({
  kind: 'node',
  id: 'events-' + l.who,
  node: (
    <Spots
      spots={[
        ...[...l.spots, ...(made ? [l.made] : [])].map(([icon, label, text, sub], i) => (
          <Spot key={label + text} icon={icon} label={label} text={text} anchor={anchorOf(l, i)}>
            <span className="truncate text-[11.5px]">{sub}</span>
          </Spot>
        )),
        !!outside.length && <OutsideSpot key="outside" items={outside} wide />,
      ]}
      say={{ text: 'On it', tone: 'work' }}
    />
  ),
  line: l.line,
})

const MOOD: Partial<Record<Tone, Pose>> = { work: 'busy', you: 'asks', done: 'waits', fail: 'waits', idle: 'idle' }
const SCRIPT: Kind[] = [
  'in',
  'spot-ok',
  'groom',
  'slot-ok',
  'spawn',
  'land',
  'move',
  'answer',
  'outside-ok',
  'spot-fail',
  'in',
  'outside-fail',
  'slot-fail',
  'unspawn',
]
// The steward's items with work outside the slots: a groom and a land.
const OUTSIDE: Record<'groom' | 'land', SlotItem> = {
  groom: { id: '#101', tone: 'work', items: [101], note: 'groom' },
  land: { id: '#95', tone: 'work', items: [95], note: 'land' },
}
const START: SlotItem[] = [
  { id: '#1', tone: 'work', items: [1] },
  { id: '#2', tone: 'work', items: [2] },
]
const BEATS_KEPT = 8

// One leader's hero driven by the buttons or the loop: its run spot and a slot item end, a spot appears, a move opens.
function LeaderEvents({ l, still, loop }: { l: Leader; still: boolean; loop: boolean }) {
  const [items, setItems] = useState<SlotItem[]>(START)
  const [move, setMove] = useState(false)
  const [made, setMade] = useState(false)
  const [beats, setBeats] = useState<HeroBeat[]>([])
  const [outside, setOutside] = useState<SlotItem[]>([])
  const n = useRef(2)
  const step = useRef(0)

  const beat = (b: Omit<HeroBeat, 'key'>) => {
    n.current += 1
    const key = n.current
    setBeats(xs => [...xs, { ...b, key }].slice(-BEATS_KEPT))
  }

  const slotEnd = (ok: boolean) => {
    const it = items.find(i => i.tone === 'work')
    if (!it) return
    beat({ item: it.items[0], kind: ok ? 'ok' : 'fail' })
    setItems(xs => xs.filter(x => x.id !== it.id))
  }

  const play = (k: Kind) => {
    switch (k) {
      case 'in':
        n.current += 1
        return setItems(xs =>
          xs.length < l.slots ? [...xs, { id: '#' + n.current, tone: 'work', items: [n.current] }] : xs,
        )
      case 'slot-ok':
      case 'slot-fail':
        return slotEnd(k === 'slot-ok')
      case 'spot-ok':
      case 'spot-fail':
        return beat({ run: true, kind: k === 'spot-ok' ? 'ok' : 'fail' })
      case 'groom':
      case 'land':
        return setOutside(xs => (xs.includes(OUTSIDE[k]) ? xs : [...xs, OUTSIDE[k]]))
      case 'outside-ok':
      case 'outside-fail': {
        const it = outside[0]
        if (!it) return
        beat({ item: it.items[0], kind: k === 'outside-ok' ? 'ok' : 'fail' })
        return setOutside(xs => xs.filter(x => x !== it))
      }
      case 'spawn':
        return setMade(true)
      case 'unspawn':
        return setMade(false)
      case 'move':
        setMove(true)
        return setItems(xs => {
          const i = xs.findLastIndex(x => x.tone === 'work')
          return i < 0 ? xs : xs.map((x, j) => (j === i ? { ...x, tone: 'you' } : x))
        })
      case 'answer':
        setMove(false)
        return setItems(xs => xs.map(x => (x.tone === 'you' ? { ...x, tone: 'work' } : x)))
    }
  }

  useEffect(() => {
    if (!loop) return
    const t = setInterval(() => play(SCRIPT[step.current++ % SCRIPT.length]), 1600)
    return () => clearInterval(t)
  })

  const tone: Tone = move ? 'you' : 'work'
  return (
    <div data-leader={l.who} className="flex flex-col gap-1.5">
      <div className="flex flex-wrap items-center gap-1.5">
        <Caption>{l.who}</Caption>
        <Cmd cmd="" label="Run ok" onPress={() => play('spot-ok')} />
        <Cmd cmd="" label="Run fail" onPress={() => play('spot-fail')} />
        <Cmd cmd="" label="Makes spot" onPress={() => play(made ? 'unspawn' : 'spawn')} />
        <Cmd cmd="" label="Your move" onPress={() => play(move ? 'answer' : 'move')} />
        <Cmd cmd="" label="Slot in" onPress={() => play('in')} />
        <Cmd cmd="" label="Slot ok" onPress={() => play('slot-ok')} />
        <Cmd cmd="" label="Slot fail" onPress={() => play('slot-fail')} />
        {l.who === 'steward' && (
          <>
            <Cmd cmd="" label="Groom in" onPress={() => play('groom')} />
            <Cmd cmd="" label="Land in" onPress={() => play('land')} />
            <Cmd cmd="" label="Outside ok" onPress={() => play('outside-ok')} />
            <Cmd cmd="" label="Outside fail" onPress={() => play('outside-fail')} />
          </>
        )}
        <Cmd
          cmd=""
          icon={<RotateCcw className="size-3.5" />}
          title="Reset"
          ariaLabel="Reset"
          onPress={() => {
            setItems(START)
            setMove(false)
            setMade(false)
            setOutside([])
            setBeats([])
          }}
        />
      </div>
      <div className="-mx-3 border-t border-line">
        <Hero
          act={stage(l, made, l.who === 'steward' ? outside : [])}
          who={l.who}
          mascot={(size, pose) => <Critter kind={l.kind} name={l.who} mood={MOOD[pose] ?? 'busy'} size={size} />}
          beats={beats}
          still={still}
          title={l.title}
          state={move ? 'asks you' : 'working'}
          note={<Sockets items={items} slots={l.slots} still={still} />}
          tone={tone}
          actions={[]}
          extra={
            <div className="mt-2 flex flex-col gap-1.5">
              <AnimatePresence initial={false}>
                {move && (
                  <motion.div
                    key="row"
                    initial={still ? false : { opacity: 0, y: -6 }}
                    animate={{ opacity: 1, y: 0 }}
                    exit={{ opacity: 0 }}
                  >
                    <AskRow role={l.who} refText="#96" text={l.ask} to={[]} />
                  </motion.div>
                )}
              </AnimatePresence>
            </div>
          }
        />
      </div>
    </div>
  )
}

export function HeroEvents() {
  const [still, setStill] = useState(false)
  const [loop, setLoop] = useState(true)
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-1.5">
        <Switch label="loop" on={loop} onChange={setLoop} />
        <Switch label="reduced motion" on={still} onChange={setStill} />
      </div>
      {LEADERS.map(l => (
        <LeaderEvents key={l.who} l={l} still={still} loop={loop} />
      ))}
    </div>
  )
}
