import clsx from 'clsx'
import { Send } from 'lucide-react'

import { useInsideKeys } from '../lib/panel'
import { usePersistent } from '../lib/store'
import { Cmd } from './cmd'
import { useHeldCommand } from './held'

import type { AskOption } from '../api/area'

// team's `askMax`, in code points.
const REPLY_MAX = 8000
const TOO_LONG = `Over ${REPLY_MAX} characters · shorten the reply`

const stop = (e: { stopPropagation: () => void }) => e.stopPropagation()

// The one hold of an agent ask's answers; patrol's `area-ask` row has no target.
export const useAreaHold = (id: number) => useHeldCommand('area-ask:' + id, '')

type AskReplyProps = { id: number; to: string; approval?: boolean; options?: AskOption[]; pick?: string }

// An ask's reply field, under a decision's options: Enter sends the text (Rework on an approval), an option takes it along.
// Its events stay inside, so a menu row is neither selected nor searched; on a Bridge page its keys pass on to the page.
export function AskReply({ id, to, approval, options, pick }: AskReplyProps) {
  const keys = useInsideKeys()
  const [text, setText] = usePersistent('draft:ask-' + id, '')
  const hold = useAreaHold(id)
  const shown = hold.kept?.text ?? text
  const reply = shown.trim()
  const length = [...reply].length
  const over = length > REPLY_MAX
  const tip = (title: string) => (over ? TOO_LONG : title)
  const post = (verdict: 'reply' | 'refused') =>
    hold.send('area-ask', { id, answer: verdict, text: reply }, { text }, 'ask-' + id)
  const choose = (option: string) =>
    hold.send('area-ask', { id, answer: 'option', option, ...(reply && { text: reply }) }, { text }, 'ask-' + id)
  return (
    <div
      role="presentation"
      className={clsx('flex min-w-0 gap-2', approval ? 'flex-col' : 'items-center', options && 'flex-wrap')}
      onClick={stop}
      onPointerDown={stop}
      onPointerMove={stop}
      onPointerUp={stop}
      onKeyDown={keys}
    >
      {options && (
        <div className="flex w-full min-w-0 flex-wrap items-center gap-2">
          {options.map(o => (
            <Cmd
              key={o.key}
              cmd=""
              onPress={() => void choose(o.key)}
              busy={hold.held}
              label={<span className="min-w-0 break-words">{o.label}</span>}
              cue={o.key === pick && <span className="flex-none text-meta text-mute">agent’s pick</span>}
              title={over ? TOO_LONG : undefined}
              inert={over}
              outline
              className="!h-auto min-h-7 max-w-full py-1 text-left !whitespace-normal"
            />
          ))}
          <Cmd
            cmd=""
            onPress={() => void post('refused')}
            busy={hold.held}
            label="Refuse"
            title={tip('The agent gets refused')}
            inert={over}
            outline
          />
        </div>
      )}
      <input
        value={shown}
        readOnly={hold.held}
        data-unsent={(!!reply && !hold.held) || undefined}
        onChange={e => setText(e.target.value)}
        onKeyDown={e => {
          if (e.key === 'Enter' && !e.repeat && reply)
            e.currentTarget.parentElement?.querySelector<HTMLButtonElement>('[data-enter] button')?.click()
        }}
        placeholder={approval ? 'What to change, or why wontfix' : 'Reply in your own words'}
        aria-label={'Reply to ask ' + id}
        className={clsx(
          'h-8 min-w-0 rounded-lg border border-line bg-raised px-3 text-body outline-none focus:border-accent',
          !approval && 'flex-1',
        )}
      />
      {length >= REPLY_MAX * 0.8 && (
        <span className={clsx('flex-none text-meta tabular-nums', over ? 'text-fail' : 'text-mute')}>
          {length} / {REPLY_MAX}
        </span>
      )}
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
              title={tip(reply ? 'Rerun the covered step with your text' : 'Empty · type what to change')}
              inert={!reply || over}
              outline
            />
          </span>
          <Cmd
            cmd=""
            onPress={() => void post('refused')}
            busy={hold.held}
            label="Wontfix"
            title={tip(reply ? 'Close the issue with your reason' : 'Empty · type why')}
            tone="fail"
            inert={!reply || over}
            outline
          />
        </div>
      ) : (
        <span data-enter className="flex flex-none">
          <Cmd
            cmd=""
            onPress={() => void post('reply')}
            busy={hold.held}
            label="Send"
            icon={<Send className="size-3.5" />}
            size="md"
            title={tip(reply ? 'Send the reply to ' + to : 'Empty · type a reply')}
            inert={!reply || over}
          />
        </span>
      )}
    </div>
  )
}
