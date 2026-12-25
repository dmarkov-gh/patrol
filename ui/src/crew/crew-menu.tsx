import { FileText, Square, SquareTerminal } from 'lucide-react'
import { useEffect, useState } from 'react'

import { phoneWhy } from '../lib/api'
import { kilo } from '../lib/cards'
import { DeskCard, DeskMenu, type DeskAct, type DeskFacts } from '../ui/desk'
import { Age } from '../ui/marks'
import { modelLine, useCrewMode, type CrewMode } from './tiles'

import type { View } from './crew-section'

const MODES: [CrewMode, string][] = [
  ['pets', 'Pets'],
  ['list', 'List'],
  ['mini', 'Mini'],
]

// Where `el`, or the whole tile it stands in, is now.
function useRect(el: HTMLElement) {
  const read = () => (el.closest('.tile') ?? el).getBoundingClientRect()
  const [rect, setRect] = useState(read)
  useEffect(() => {
    const again = () => setRect((el.closest('.tile') ?? el).getBoundingClientRect())
    addEventListener('resize', again)
    document.addEventListener('scroll', again, true)
    return () => {
      removeEventListener('resize', again)
      document.removeEventListener('scroll', again, true)
    }
  }, [el])
  return rect
}

type CrewSettingsProps = { at: HTMLElement; onCrew?: () => void; onClose: () => void }

export function CrewSettings({ at, onCrew, onClose }: CrewSettingsProps) {
  const near = useRect(at)
  const [mode, setMode] = useCrewMode()
  const modes = MODES.map(([id, label], i): DeskAct => ({
    label,
    letter: String(i + 1),
    checked: id === mode,
    onSelect: () => setMode(id),
  }))
  const open = onCrew && { label: 'Open crew', letter: 'o', onSelect: onCrew }
  return <DeskMenu title="Crew" items={[open, ...modes]} near={near} inset={0} onClose={onClose} />
}

const i = 'size-3.5'

function actsOf(v: View): (DeskAct | false | undefined)[] {
  return [
    !!v.terminal && {
      label: 'Terminal',
      letter: 't',
      icon: <SquareTerminal className={i} />,
      cmd: 'focus',
      args: { name: v.terminal },
      disabled: phoneWhy('focus'),
    },
    !!v.page && { label: 'Open page', letter: 'o', icon: <FileText className={i} />, href: v.page },
    v.stop && {
      ...v.stop,
      title: undefined,
      label: 'Stop',
      letter: 'x',
      icon: <Square className={i} />,
      tone: 'fail',
      disabled: phoneWhy(v.stop.cmd),
    },
  ]
}

function factsOf(v: View): DeskFacts {
  const all: DeskFacts = [
    ['feature', v.feature],
    ['model', modelLine(v.model, v.effort)],
    ['running', v.epoch ? <Age key="running" epoch={v.epoch} /> : undefined],
    ['tokens', v.tokens ? kilo(v.tokens) : undefined],
    ['context', v.ctx ? `${v.ctx}%` : undefined],
  ]
  return all.filter(([, value]) => !!value)
}

// The card of one agent at its button: its facts, and with `menu` its actions.
export function AgentCard({ v, at, menu, onClose }: { v: View; at: HTMLElement; menu: boolean; onClose: () => void }) {
  const near = useRect(at)
  const card = { title: v.name, facts: factsOf(v), near, inset: 0 }
  return menu ? <DeskMenu {...card} items={actsOf(v)} onClose={onClose} /> : <DeskCard {...card} />
}
