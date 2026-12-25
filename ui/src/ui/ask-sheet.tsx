import { X } from 'lucide-react'

import { chatLock } from '../pages/task/chat-open'
import { PlannerQuestion } from '../pages/task/planner-ask'
import { Meta, ToneText } from '../rows/parts'
import { Md } from './chat'
import { DeskDialog, FadeBox, useUnseen } from './desk'
import { Age } from './marks'

import type { PlannerAsk, TaskRow } from '../lib/types'

// The planner's question over Lookout's page; it shares the draft and the hold of the question's card.
export function AskSheet({ t, ask, onClose }: { t: TaskRow; ask: PlannerAsk; onClose: () => void }) {
  const { held } = useUnseen(true)
  return (
    <DeskDialog sheet label={`Question of ${t.key}`} onClose={onClose}>
      <div className="flex flex-none items-start gap-2 px-3 pt-3 pb-1">
        <div className="min-w-0 flex-1 pt-1">
          <div className="text-title font-medium break-words">
            <span className="font-mono text-accent">{t.key}</span> {t.summary}
          </div>
          <Meta
            items={[
              'Planner',
              <ToneText key="asks" tone="you">
                asks you
              </ToneText>,
              <Age key="at" epoch={ask.at} />,
            ]}
          />
        </div>
        <button
          type="button"
          title="Close"
          aria-label="Close"
          onClick={onClose}
          className="-mr-2 inline-flex size-9 flex-none cursor-pointer items-center justify-center rounded-lg text-mute hover:bg-hover hover:text-fg"
        >
          <X className="size-4" />
        </button>
      </div>
      <FadeBox className="min-h-16 shrink-[999]" inner="px-3 py-2">
        <Md breaks className="text-body leading-relaxed break-words">
          {ask.question}
        </Md>
      </FadeBox>
      <FadeBox className="min-h-0" inner="px-3 pt-1 pb-3">
        <PlannerQuestion
          sheet
          early={held}
          taskKey={t.key}
          ask={ask}
          live={t.planner}
          locked={chatLock(t)}
          onAnswered={() => onClose()}
        />
      </FadeBox>
    </DeskDialog>
  )
}
