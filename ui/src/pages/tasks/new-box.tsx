import clsx from 'clsx'
import { MessageSquareText } from 'lucide-react'
import { useRef, useState } from 'react'

import { clearDraft } from '../../lib/drafts'
import { memberOf } from '../../lib/roster'
import { href, usePanel } from '../../lib/route'
import { usePersistent } from '../../lib/store'
import { ChatLaunch, useChatSending } from '../../ui/chat-launch'
import { UploadThumbs } from '../../ui/uploads'
import { FormShell, IssueForm, area, grow, useUploads } from '../steward/issue-form'

export const NEW_BOX_ID = 'new-box'
export const NEW_BOX_OPEN = 'tasks:new'
export const NEW_BOX_FILING = 'tasks:filing' // New issue's form stands in the box's place

const MODES = ['', '/task-new', '/research', '/incident']
export const NEW_BOX_HINTS: Record<string, string> = {
  '': 'A plain chat; the text is its first prompt',
  '/task-new': 'Files a Jira issue or epic for a problem and starts it',
  '/research': 'Answers a question about the system and keeps a report',
  '/incident': 'Looks into an alert or failure on stage or prod and ranks causes',
}

type NewBoxProps = {
  onStarted: () => void
  onClose: () => void
  onLeave?: () => void // an issue is filed and the page goes to it
}

export function NewBox({ onStarted, onClose, onLeave }: NewBoxProps) {
  const [text, setText] = usePersistent('draft:chat', '')
  const { files, setFiles, thumbs, paste, drop } = useUploads(true, 'chat')
  const [filing, setFiling] = usePersistent(NEW_BOX_FILING, false)
  const filingNow = useRef(filing) // the `onDone` of a send was drawn before New issue was swapped in
  const [returned, setReturned] = useState(false) // from New issue, to the button that opened it
  const panel = usePanel()
  const sending = useChatSending('chat:picks')
  const file = (on: boolean) => {
    filingNow.current = on
    setFiling(on)
  }
  const filed = (id: number) => {
    file(false)
    if (!id) return
    onLeave?.()
    location.hash = href('issues', 'board') + '#st-board-row-' + id
  }
  const back = () => {
    setReturned(true)
    file(false)
  }
  if (filing) return <IssueForm onClose={back} onFiled={filed} escapes />
  return (
    <FormShell
      title="New chat"
      onClose={onClose}
      onDrop={sending ? e => e.preventDefault() : drop}
      unsent={!sending && (!!text.trim() || files.length > 0)}
    >
      <div className="-mt-1 flex flex-wrap items-center gap-x-1 text-meta text-mute">
        <span>For work questions and tools. To change patrol:</span>
        <button
          type="button"
          onClick={() => file(true)}
          data-autofocus={returned || undefined}
          className="inline-flex h-6 cursor-pointer items-center rounded text-accent hover:underline focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none"
        >
          New issue
        </button>
      </div>
      <div className="flex max-w-[60rem] flex-col gap-2">
        <textarea
          id={NEW_BOX_ID}
          value={text}
          onChange={e => setText(e.target.value)}
          onPaste={sending ? undefined : paste}
          readOnly={sending}
          rows={3}
          aria-label="New chat"
          placeholder="A prompt or /command — /task-new <problem> files a task, /research <question> digs in"
          className={clsx(area, grow)}
        />
        <fieldset
          disabled={sending}
          className="min-w-0 disabled:[&_button]:cursor-not-allowed disabled:[&_button]:opacity-50 disabled:[&_button]:hover:text-mute"
        >
          <UploadThumbs files={files} thumbs={thumbs} onRemove={f => setFiles(files.filter(g => g !== f))} />
        </fieldset>
        <div className={panel ? 'flex items-center gap-3' : undefined}>
          <ChatLaunch
            inline={!panel}
            cmd="chat"
            start="patrol"
            argsOf={mode => ({ text: (mode + ' ' + text).trim() })}
            icon={<MessageSquareText className="size-3.5" />}
            label="Chat"
            size="md"
            launch={memberOf('chat')?.chat}
            modes={MODES}
            hints={NEW_BOX_HINTS}
            keep="chat:picks"
            browser="none"
            uploads={files}
            onDone={ok => {
              if (!ok) return
              setText('')
              setFiles([])
              void clearDraft('chat')
              if (!filingNow.current) onStarted()
            }}
          />
        </div>
      </div>
    </FormShell>
  )
}
