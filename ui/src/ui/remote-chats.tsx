import { ChevronDown, ChevronUp, ExternalLink } from 'lucide-react'
import { useState } from 'react'

import { Dot } from './marks'

import type { SessionRow } from '../api/web'

const CLAUDE_CODE = 'https://claude.ai/code'

// The running chats with Remote Control, each with its way into claude.ai/code.
export function RemoteChats({ sessions }: { sessions: SessionRow[] }) {
  const [open, setOpen] = useState(false)
  const chats = sessions.filter(s => s.remote && s.state === 'running')
  if (!chats.length) return null
  const Chevron = open ? ChevronDown : ChevronUp
  return (
    <div className="flex min-h-0 flex-col border-t border-line" data-remote-chats>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="flex flex-none cursor-pointer items-center gap-x-2 px-3 text-left text-body hover:bg-hover"
      >
        <span className="flex size-4 flex-none items-center justify-center">
          <Dot tone="work" />
        </span>
        <span className="min-w-0 flex-1 truncate">
          {chats.length} <span className="text-mute">{chats.length === 1 ? 'chat' : 'chats'} · Remote Control</span>
        </span>
        <Chevron className="size-4 flex-none text-mute" />
      </button>
      {open && (
        <div className="min-h-0 overflow-y-auto overscroll-contain">
          {chats.map(s => (
            <div key={s.name} className="flex items-start gap-x-2 border-t border-line px-3 py-2">
              <span className="mt-0.5 flex size-4 flex-none items-center justify-center">
                <Dot tone="work" />
              </span>
              <div className="min-w-0 flex-1">
                <div className="truncate text-title font-medium" title={s.title}>
                  {s.title || s.name}
                </div>
                <div className="text-meta break-words text-mute">
                  <span className="t-work tone">{s.state}</span> ·{' '}
                  {s.profile && (
                    <>
                      <span>{s.profile}</span> ·{' '}
                    </>
                  )}
                  <span className="font-mono">{s.bridge ? s.name : `pick ${s.name}`}</span>
                </div>
              </div>
              <a
                href={s.bridge ? `${CLAUDE_CODE}/${encodeURIComponent(s.bridge)}` : CLAUDE_CODE}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex h-7 flex-none items-center gap-1.5 rounded-lg border border-line bg-panel px-2.5 text-12 font-medium hover:bg-hover"
              >
                <ExternalLink className="size-3.5" />
                Открыть в Claude
              </a>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
