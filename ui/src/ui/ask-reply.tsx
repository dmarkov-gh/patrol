import clsx from 'clsx'
import { Send } from 'lucide-react'

import { usePersistent } from '../lib/store'
import { Cmd } from './cmd'
import { useHeldCommand } from './held'

const REPLY_MAX = 1000

const stop = (e: { stopPropagation: () => void }) => e.stopPropagation()

// The one hold of an agent ask's answers; patrol's `area-ask` row has no target.
export const useAreaHold = (id: number) => useHeldCommand('area-ask:' + id, '')

// An ask's reply field: Enter sends it (Rework on an approval), the draft outlives a reload.
// Its events stay inside, so in a menu row typing and clicking never select the row or start typeahead.
export function AskReply({ id, to, approval }: { id: number; to: string; approval?: boolean }) {
  const [text, setText] = usePersistent('draft:ask-' + id, '')
  const hold = useAreaHold(id)
  const shown = hold.kept?.text ?? text
  const reply = shown.trim()
  const post = (verdict: 'reply' | 'refused') =>
    hold.send('area-ask', { id, answer: verdict, text: reply }, { text }, 'ask-' + id)
  return (
    <div
      role="presentation"
      className={clsx('flex min-w-0 gap-2', approval ? 'flex-col' : 'items-center')}
      onClick={stop}
      onPointerDown={stop}
      onPointerMove={stop}
      onPointerUp={stop}
      onKeyDown={stop}
    >
      <input
        value={shown}
        readOnly={hold.held}
        maxLength={REPLY_MAX}
        onChange={e => setText(e.target.value)}
        onKeyDown={e => {
          const enter = approval ? '[data-enter] button' : 'button'
          if (e.key === 'Enter' && reply)
            e.currentTarget.parentElement?.querySelector<HTMLButtonElement>(enter)?.click()
        }}
        placeholder={approval ? 'What to change, or why wontfix' : 'Reply in your own words'}
        aria-label={'Reply to ask ' + id}
        className={clsx(
          'h-8 min-w-0 rounded-lg border border-line bg-raised px-3 text-[13px] outline-none focus:border-accent',
          !approval && 'flex-1',
        )}
      />
      {approval ? (
        <div className="flex flex-wrap items-center gap-2">
          <Cmd
            cmd=""
            onPress={() => void hold.send('area-ask', { id, answer: 'done' })}
            busy={hold.held}
            label="Approve"
            title="The issue goes on"
            tone="done"
            outline
          />
          <span data-enter className="flex">
            <Cmd
              cmd=""
              onPress={() => void post('reply')}
              busy={hold.held}
              label="Rework"
              title={reply ? 'Rerun the covered step with your text' : 'Empty · type what to change'}
              inert={!reply}
              outline
            />
          </span>
          <Cmd
            cmd=""
            onPress={() => void post('refused')}
            busy={hold.held}
            label="Wontfix"
            title={reply ? 'Close the issue with your reason' : 'Empty · type why'}
            tone="fail"
            inert={!reply}
            outline
          />
        </div>
      ) : (
        <Cmd
          cmd=""
          onPress={() => void post('reply')}
          busy={hold.held}
          label="Send"
          icon={<Send className="size-3.5" />}
          size="md"
          title={reply ? 'Send the reply to ' + to : 'Empty · type a reply'}
          inert={!reply}
        />
      )}
    </div>
  )
}
