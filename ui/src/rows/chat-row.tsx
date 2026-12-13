import { run } from '../lib/api'
import { useBoard } from '../lib/store'
import { ActLine, Dot } from '../ui/marks'
import { chatActions } from './items'
import { Meta, RowFrame, ToneText } from './parts'

import type { ChatRow } from '../lib/types'

export function ChatLine({ s }: { s: ChatRow }) {
  const board = useBoard()
  const session = board?.sessions.find(x => x.name === s.name)
  return (
    <RowFrame
      onOpen={s.parked ? undefined : () => void run('focus', { name: s.name })}
      lead={<Dot tone={s.parked ? 'idle' : 'work'} pulse={!s.parked && session?.busy} />}
      title={s.title}
      titleClass="line-clamp-1"
      acts={chatActions(s)}
    >
      <Meta
        items={[
          s.parked ? (
            <ToneText key="p" tone="idle">
              parked
            </ToneText>
          ) : (
            <ToneText key="p" tone="work">
              running
            </ToneText>
          ),
          <span key="n" className="font-mono">
            {s.name}
          </span>,
        ]}
      />
      <ActLine act={s.act} />
    </RowFrame>
  )
}
