import { FileText, Square, SquareTerminal } from 'lucide-react'
import { useEffect, useState } from 'react'

import { phoneWhy } from '../lib/api'
import { kilo } from '../lib/cards'
import { DeskCard, DeskMenu, type DeskAct, type DeskFacts } from '../ui/desk'
import { Age } from '../ui/marks'
import { modelLine } from './tiles'

import type { View } from './crew-section'

// Where `el` is now.
function useRect(el: HTMLElement) {
  const [rect, setRect] = useState(() => el.getBoundingClientRect())
  useEffect(() => {
    const again = () => setRect(el.getBoundingClientRect())
    addEventListener('resize', again)
    document.addEventListener('scroll', again, true)
    return () => {
      removeEventListener('resize', again)
      document.removeEventListener('scroll', again, true)
    }
  }, [el])
  return rect
}

type CrewSettingsProps = { at: HTMLElement; onCrew: () => void; onClose: () => void }

export function CrewSettings({ at, onCrew, onClose }: CrewSettingsProps) {
  const near = useRect(at)
  const open = { label: 'Open crew', onSelect: onCrew }
  return <DeskMenu title="Crew" items={[open]} near={near} inset={0} onClose={onClose} />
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
    !!v.page && { label: 'Open page', icon: <FileText className={i} />, href: v.page },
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
    ['role', v.role],
    ['state', v.state],
    ['profile', v.profile],
    ['feature', v.feature],
    ['model', modelLine(v.model, v.effort)],
    ['running', v.epoch ? <Age key="running" epoch={v.epoch} /> : undefined],
    ['tokens', v.tokens ? kilo(v.tokens) : undefined],
    ['context', v.ctx ? `${v.ctx}%` : undefined],
    [
      'command',
      v.command ? (
        <span key="command" className="break-all whitespace-normal">
          {v.command}
        </span>
      ) : undefined,
    ],
  ]
  return all.filter(([, value]) => !!value)
}

// The card of one agent at its button: its facts, and with `menu` its actions.
export function AgentCard({ v, at, menu, onClose }: { v: View; at: HTMLElement; menu: boolean; onClose: () => void }) {
  const near = useRect(at)
  const card = { title: v.name, facts: factsOf(v), near, inset: 0 }
  return menu ? <DeskMenu {...card} items={actsOf(v)} onClose={onClose} /> : <DeskCard {...card} />
}
