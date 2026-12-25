import { MessageSquareText, SquareTerminal, X } from 'lucide-react'

import { memberOf } from '../../lib/roster'
import { ChatLaunch } from '../../ui/chat-launch'
import { Cmd } from '../../ui/cmd'

import type { TaskDetail, TaskRow } from '../../lib/types'

// Why the task takes no post, answer or approval while its research chat is open, as the board or the task says it.
export const chatLock = (t?: Pick<TaskRow, 'chat'>, detail?: Pick<TaskDetail, 'call'> | null) =>
  t?.chat || detail?.call === 'locked' ? 'The research chat holds this task · close it first' : undefined

export const CHAT_CLOSE_CONFIRM =
  'Close the chat? It is asked to hand in its result with /chat-done, and after 30 seconds it is closed anyway.'

export const PLANNER_RUNS = 'Stop the planner first · the chat and the planner never run on one task together'

// The task's research chat: launch it from its popover, or focus and close it while it holds the task.
export function ChatOpen({ t, taskKey }: { t?: TaskRow; taskKey: string }) {
  if (!t) return null
  if (t.chat)
    return (
      <div className="flex flex-wrap items-center gap-2">
        <Cmd
          cmd="focus"
          args={{ name: t.chat }}
          icon={<SquareTerminal className="size-3.5" />}
          label="Focus"
          outline
          size="md"
          title="Bring the research chat's workspace forward"
        />
        <Cmd
          cmd="session-stop"
          args={{ name: t.chat }}
          icon={<X className="size-3.5" />}
          label="Close"
          tone="fail"
          confirm={CHAT_CLOSE_CONFIRM}
          size="md"
          title="Ask the research chat to hand in with /chat-done, then close it and give the task back"
        />
      </div>
    )
  if (!t.can['task-chat'] && !t.planner) return null
  const stopHq = t.planner
  return (
    <ChatLaunch
      cmd="task-chat"
      args={{ task: taskKey }}
      start="tasks"
      icon={<MessageSquareText className="size-3.5" />}
      label="Research chat"
      size="md"
      launch={memberOf('chat')?.chat}
      browser="none"
      files={['_work/tasks/' + taskKey + '/task.md']}
      inert={stopHq}
      title={
        stopHq ? PLANNER_RUNS : 'Work out the plan with Claude in its own workspace; the task waits while it is open'
      }
    />
  )
}
