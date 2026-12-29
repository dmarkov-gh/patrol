import type { ReactNode } from 'react'

import { deliveryFileUrl, fileHref } from '../lib/api'
import { useBefore } from '../lib/before'
import { approvalOfAsk } from '../lib/board'
import { useBoard } from '../lib/store'
import { AskReply, useAreaHold } from '../ui/ask-reply'
import { Cmd } from '../ui/cmd'
import { CommandBlock } from '../ui/command-block'
import { FileImg } from '../ui/file-img'
import { OpenLivePage } from '../ui/live-page'
import { markShot } from '../ui/shots'

import type { StoredAsk } from '../api/area'

const UNIT_SECS: Record<string, number> = { h: 3600, m: 60, s: 1 }

// A Go duration as its largest whole unit: `24h` as `1d`, `90m` as `90m`; empty for none.
const delayLabel = (delay?: string) => {
  const secs = [...(delay ?? '').matchAll(/(\d+(?:\.\d+)?)([hms])/g)].reduce(
    (n, [, v, u]) => n + Number(v) * UNIT_SECS[u],
    0,
  )
  if (!secs) return ''
  if (secs % 86400 === 0) return secs / 86400 + 'd'
  if (secs % 3600 === 0) return secs / 3600 + 'h'
  return secs % 60 === 0 ? secs / 60 + 'm' : secs + 's'
}

// The step an issue's ask holds, as a short label, its delay after it: `after land +1d`.
export const bindLabel = (bind?: string, delay?: string) =>
  (bind ?? '').replace(':', ' ') + (delayLabel(delay) ? ' +' + delayLabel(delay) : '')

// An ask in one of three forms: plain, a decision with its options, or one an open approval waits on (`approval`
// overrides the board's lookup). `shotUrl` names shot n (from 1); the kit draws its own. `inBlock`: the issue's own
// block has its live page button; `liveCue` is that button's key cap.
export function AgentAsk({
  ask,
  approval,
  inBlock,
  liveCue,
  shotUrl = deliveryFileUrl,
}: {
  ask: StoredAsk
  approval?: boolean
  inBlock?: boolean
  liveCue?: ReactNode
  shotUrl?: (id: number, n: number) => string
}) {
  const before = useBefore()
  const hold = useAreaHold(ask.id)
  const board = useBoard()
  const approving = approval ?? !!approvalOfAsk(board, ask.item, ask.id)
  const item = !!ask.item && !before
  const decision = !!ask.options?.length
  return (
    <div className="flex min-w-0 flex-col gap-2">
      {item && <span className="font-mono text-time text-faint">{'#' + ask.item + ' · ' + bindLabel(ask.bind)}</span>}
      {ask.url && (
        <a
          href={ask.url}
          target="_blank"
          rel="noopener noreferrer"
          className="font-mono text-12 break-all text-accent underline"
        >
          {ask.url}
        </a>
      )}
      {!!ask.shots && (
        <div className="flex flex-wrap items-center gap-2">
          {Array.from({ length: ask.shots }, (_, n) => shotUrl(ask.id, n + 1)).map((url, n) => (
            <a
              key={url}
              ref={markShot({ kind: 'image', url, name: String(n + 1) })}
              href={fileHref(url)}
              target="_blank"
              rel="noreferrer"
            >
              <FileImg
                src={url}
                alt="Shot of the page"
                className="h-24 max-w-48 rounded-md border border-line object-cover"
              />
            </a>
          ))}
        </div>
      )}
      {!!ask.item && !inBlock && <OpenLivePage issue={ask.item} cue={liveCue} className="self-start" />}
      {ask.command && <CommandBlock command={ask.command} dir={ask.dir} />}
      {ask.tried && <div className="text-12h leading-relaxed break-words text-mute">{'Tried: ' + ask.tried}</div>}
      {approving && <AskReply id={ask.id} to="the steward" approval />}
      {!approving && decision && <AskReply id={ask.id} to="the agent" options={ask.options} pick={ask.pick} />}
      {!approving && !decision && (
        <>
          <div className="flex flex-wrap items-center gap-2">
            <Cmd
              cmd=""
              onPress={() => void hold.send('area-ask', { id: ask.id, answer: 'done' })}
              busy={hold.held}
              label="Done"
              title={item ? 'The issue goes on' : 'The agent gets done and checks it'}
              outline
            />
            <Cmd
              cmd=""
              onPress={() => void hold.send('area-ask', { id: ask.id, answer: 'refused' })}
              busy={hold.held}
              label="Refuse"
              title={item ? 'The steward gets refused' : 'The agent gets refused'}
              outline
            />
          </div>
          <AskReply id={ask.id} to={item ? 'the steward' : 'the agent'} />
        </>
      )}
    </div>
  )
}
