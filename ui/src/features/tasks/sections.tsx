import { Check, GitMerge, GitPullRequest, MessageSquare, X, type LucideIcon } from 'lucide-react'

import { href, TypeIcon } from '../../sdk'

import type { Event, TalkEvent, Tone } from '../../sdk'

const LOOK: [RegExp, LucideIcon, Tone][] = [
  [/\bmerged\b/, GitMerge, 'done'],
  [/\b(failed|conflict)/, X, 'fail'],
  [/\bapproved\b/, Check, 'done'],
  [/\b(thread|comment|repl)/, MessageSquare, 'accent'],
]

function lookOf(text: string): [LucideIcon, Tone] {
  const hit = LOOK.find(([re]) => re.test(text))
  return hit ? [hit[1], hit[2]] : [GitPullRequest, 'accent']
}

// An MR event as a turn of the tasks Banter: its look in the head slot, the text and the task it belongs to.
export function mrEventTurn(e: Event): TalkEvent {
  const text = e.text ?? ''
  const [icon, tone] = lookOf(text)
  return {
    key: 'mr-' + String(e.seq),
    at: e.at,
    lead: <TypeIcon icon={icon} tone={tone} title="MR event" small />,
    body: (
      <>
        {e.task && (
          <a href={href('task', e.task)} className="mr-1.5 font-mono text-accent hover:underline">
            {e.task}
          </a>
        )}
        {text}
      </>
    ),
  }
}
