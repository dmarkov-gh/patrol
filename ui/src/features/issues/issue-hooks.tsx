import { ScrollText } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react'

import {
  banterOrder,
  Bullets,
  ChangedNote,
  CommentView,
  errorText,
  FeedEvent as Event,
  feedStamp,
  Fold,
  getIssue,
  getIssueBanter,
  GroomBody,
  GroomChangeList,
  isGroom,
  isResult,
  RefusedRead,
  ShowMore,
  textAnchor,
  TextBlock,
  toIssueRow,
  useAnchor,
  useBefore,
  useItemDocs,
  useLoadedBoard,
  usePanel,
  useWindow,
  Viewer,
  Who,
  type Files,
  type ReadWindow,
} from '../../sdk'
import { CommentBox, followsUp, issueMove } from './issue-ask'

import type { BanterEntry, BanterPage, DocVersion, FeedComment, FeedLine, IssueRow, ItemView } from '../../sdk'

export type FullIssue = {
  issue?: IssueRow
  pending: boolean
  missing: boolean // there is no such issue
  err?: string
  retry: () => void
}

type GotIssue = { id: number; k: string; full?: ItemView; missing?: boolean; err?: string }

// The board's summary with all of the issue, fetched again on each move of the summary, the last full record kept
// while a fetch runs. `wanted` names an issue the board may not list.
export function useFullIssue(base?: IssueRow, wanted?: number): FullIssue {
  const id = base?.id ?? wanted
  const summary = base ? !!base.flow && !base.flow.steps : id !== undefined
  const [tries, setTries] = useState(0)
  const k = [id, feedStamp(base?.flow), base?.flow?.updated, tries].join('\0')
  const [got, setGot] = useState<GotIssue | null>(null)
  useEffect(() => {
    if (!summary || id === undefined) return
    const ctrl = new AbortController()
    getIssue(id, ctrl.signal)
      .then(full => setGot(full.id === id ? { id, k, full } : { id, k, missing: true }))
      .catch((e: unknown) => {
        if (ctrl.signal.aborted) return
        const missing = e instanceof RefusedRead && e.status === 404
        setGot(was => ({ id, k, full: was?.id === id ? was.full : undefined, missing, err: errorText(e) }))
      })
    return () => ctrl.abort()
  }, [summary, id, k])
  const same = got?.id === id ? got : null
  const full = same?.full
  const issue = useMemo(() => {
    if (!base) return full && toIssueRow(full)
    if (!base.flow || !full) return base
    const { docs, steps, asks, comments, artifacts, events, calls, body, files } = full
    return {
      ...base,
      ...toIssueRow({
        ...base.flow,
        docs,
        steps,
        trail: base.flow.trail ?? full.trail,
        asks,
        comments,
        artifacts,
        events,
        calls,
        body,
        files,
        lean: false,
      }),
    }
  }, [base, full])
  return {
    issue,
    pending: summary && !full && !same?.err && !same?.missing,
    missing: !issue && (id === undefined || !!same?.missing),
    err: same?.k === k ? same.err : undefined,
    retry: () => setTries(n => n + 1),
  }
}

const revOf = (doc: unknown) => (doc === undefined ? '' : JSON.stringify(doc))

// An issue's versions of a document: the fetched ones, else the card's latest as the only one when the fetch failed.
function versionsOf(got: ReturnType<typeof useItemDocs>, i: IssueRow | undefined, kind: string): DocVersion[] {
  if (got.docs?.length || !got.err) return got.docs ?? []
  const body = i?.flow?.docs?.[kind]
  const at = kind === 'result' ? (i?.closed_at ?? 0) : (i?.flow?.updated ?? 0)
  return body === undefined ? [] : [{ version: 1, at, actor: '', body }]
}

// A version of the groom or the result as a row of the banter at its time; `last` marks the latest of its kind.
type TextRow = { block: 'groom' | 'result'; ts: number; doc: DocVersion; last: boolean }

function textRows(vs: DocVersion[], block: TextRow['block']): TextRow[] {
  const ok = vs.filter(d => (block === 'groom' ? isGroom(d.body) : isResult(d.body)))
  return ok.map((doc, n) => ({ block, ts: doc.at, doc, last: n === ok.length - 1 }))
}

function TextRowView({ i, r, panel }: { i: IssueRow; r: TextRow; panel?: boolean }) {
  const { doc } = r
  if (r.block === 'groom' && isGroom(doc.body)) {
    return (
      <TextBlock
        kind="groom"
        version={doc.version}
        slot={<Who who={doc.actor || 'lead'} head />}
        label={`Groom v${doc.version}`}
        meta={doc.body.size && 'size ' + doc.body.size}
        at={doc.at}
        folded={!r.last}
        panel={panel}
      >
        <GroomChangeList changes={doc.changes ?? []} since={doc.version - 1} />
        <Fold>
          <GroomBody groom={doc.body} />
        </Fold>
      </TextBlock>
    )
  }
  if (!isResult(doc.body)) return null
  return (
    <TextBlock
      kind="result"
      version={r.last ? undefined : doc.version}
      slot={<ScrollText className="size-3.5 flex-none text-done" aria-hidden />}
      label="Patch note"
      meta={r.last && i.note && <span className="font-mono normal-case">{i.note.slice(0, 7)}</span>}
      at={doc.at}
      folded={!r.last}
      panel={panel}
    >
      <Fold>
        {doc.body.changed_note ? (
          <ChangedNote i={{ changed_note: doc.body.changed_note }} />
        ) : (
          <Bullets text={doc.body.lines.join('\n')} />
        )}
      </Fold>
    </TextBlock>
  )
}

export type ReadBanter = ReadWindow<BanterEntry, BanterPage>

const IDLE: ReadBanter = () => Promise.resolve({ entries: [], total: 0, window: 0 })

// A row of the issue's banter: an entry's row or line, a text version, or the echo of a comment the user sent.
type Bantered = { key: string; x: FeedComment | FeedLine | TextRow; local?: Files }

// The banter entry an anchor names: a step, or a version of the groom or the patch note.
function entryOfAnchor(anchor: string): ((e: BanterEntry) => boolean) | undefined {
  const step = /^step-(\d+)$/.exec(anchor)
  if (step) return isStep(Number(step[1]))
  const text = ['groom', 'result'] as const
  if (!text.some(k => anchor === textAnchor(k) || anchor.startsWith(textAnchor(k) + '-v'))) return undefined
  return e =>
    (e.kind === 'groom' || e.kind === 'result') && [textAnchor(e.kind), textAnchor(e.kind, e.id)].includes(anchor)
}

export type IssueTalk = {
  first?: BanterPage // the newest page, with what was filed
  count: number
  loading?: string
  error?: string
  rows: ReactNode
  more: ReactNode
  viewer: ReactNode // the open file of a row
  composer?: ReactNode // none while a question has the box, and on a merged issue
  groom?: DocVersion
  result?: DocVersion
  settled: boolean // the texts and the first page are in
  run?: ReactNode // the row of the `step` asked for
  texts: { filed?: ReactNode; groom?: ReactNode; result?: ReactNode } // the latest of each as a row
  onSent: (text: string, files: Files) => void
}

const isStep = (id: number) => (e: BanterEntry) => e.kind === 'step' && e.id === id

// An issue's banter with its texts and the echo of what the user just sent, read down to `step` when it is given.
export function useIssueTalk(
  { issue: i, pending: stepsPending, err }: Pick<FullIssue, 'issue' | 'pending' | 'err'>,
  read?: ReadBanter,
  step?: number,
): IssueTalk {
  const b = useLoadedBoard()
  const [pending, setPending] = useState<{ id: number; text: string; seen: number[]; files: Files }[]>([])
  const [cview, setCview] = useState<{ items: Files; n: number } | null>(null)
  const panel = usePanel()
  const before = useBefore()
  const itemId = i?.id ?? 0
  const groomGot = useItemDocs(itemId, 'groom', before ? '' : revOf(i?.flow?.docs?.groom))
  const resultGot = useItemDocs(itemId, 'result', before ? '' : revOf(i?.flow?.docs?.result))
  const docsPending = (!groomGot.docs && !groomGot.err) || (!resultGot.docs && !resultGot.err)
  const readBanter = useCallback<ReadBanter>((from, signal) => getIssueBanter(itemId, from, signal), [itemId])
  const anchored = entryOfAnchor(useAnchor())
  const win = useWindow({
    scope: 'issue:' + itemId,
    stamp: feedStamp(i?.flow),
    read: i ? (read ?? readBanter) : IDLE,
    order: banterOrder,
    want: step === undefined ? anchored : isStep(step),
  })
  const mine = pending.filter(p => p.id === i?.id)
  const userComments = win.entries.flatMap(e => (e.comment?.author === 'user' ? [e.comment.id] : []))
  const fresh = mine.length ? userComments.filter(c => !mine[0].seen.includes(c)).length : 0
  const move = i && issueMove(b, i)
  const asking = !!move?.asking
  const inMove = !!move?.any
  const groomRows = before ? [] : textRows(versionsOf(groomGot, i, 'groom'), 'groom')
  const resultRows = before ? [] : textRows(versionsOf(resultGot, i, 'result'), 'result')
  const askStep = i?.ask?.step
  const feed = win.entries.flatMap((e): Bantered[] => {
    if (e.kind === 'groom' || e.kind === 'result') {
      if (before) return []
      const row = (e.kind === 'groom' ? groomRows : resultRows).find(r => r.doc.version === e.id)
      return row ? [{ key: e.key, x: row }] : []
    }
    if (inMove && askStep && e.kind === 'step' && e.id === askStep) return []
    if (asking && e.kind === 'ask' && e.id === i?.ask?.id) return []
    const x = e.line ?? e.row
    return x ? [{ key: e.key, x }] : []
  })
  const filed = win.first?.filed
  const tail: Bantered[] = filed ? [{ key: 'filed', x: filed }] : []
  const sent = mine
    .map((p, n): Bantered => ({
      key: 'sent:' + n,
      x: { id: -1 - n, ts: 0, who: 'user', kind: 'comment', text: p.text },
      local: p.files,
    }))
    .filter((_, n) => fresh <= n)
  let loading: string | undefined
  if (stepsPending) loading = 'Loading the step reports'
  else if (docsPending) loading = 'Loading the texts'
  else if (!win.ready) loading = 'Loading the banter'
  const onSent = (text: string, files: Files) =>
    setPending(p => [...p, { id: itemId, text, files, seen: userComments }])
  const bantered = ({ key, x, local }: Bantered) => {
    if (!i) return null
    if ('block' in x) return <TextRowView key={key} i={i} r={x} panel={panel} />
    if ('what' in x) return <Event key={key} e={x} panel={panel} />
    return (
      <CommentView
        key={key}
        i={i}
        c={x}
        local={local}
        start={x.view ? x.view - 1 : undefined}
        panel={panel}
        onView={(items, n) => setCview({ items, n })}
      />
    )
  }
  const textsErr = groomGot.err || resultGot.err
  const run = step === undefined ? undefined : win.entries.find(isStep(step))?.row
  const textOf = (r?: TextRow) => r && bantered({ key: r.block, x: r })
  return {
    first: win.first,
    count: win.total + tail.length + sent.length,
    loading,
    error:
      (err && `Step reports did not load: ${err}`) ||
      (textsErr && `Texts did not load: ${textsErr}`) ||
      (win.err ? `Banter did not load: ${win.err}` : undefined),
    rows: [...sent.reverse(), ...feed, ...tail].map(bantered),
    more: <ShowMore hidden={win.hidden} busy={win.busy} onShow={win.more} />,
    viewer: cview && (
      <Viewer items={cview.items} n={cview.n} onClose={() => setCview(null)} onStep={n => setCview({ ...cview, n })} />
    ),
    composer:
      i && move && i.state !== 'merged' && !asking ? (
        <CommentBox id={i.id} followUp={followsUp(i, move)} onSent={onSent} />
      ) : undefined,
    groom: groomRows.at(-1)?.doc,
    result: resultRows.at(-1)?.doc,
    settled: !!i && !docsPending && win.ready,
    run: run && bantered({ key: 'run', x: run }),
    texts: {
      filed: tail.map(bantered).at(0),
      groom: textOf(groomRows.at(-1)),
      result: textOf(resultRows.at(-1)),
    },
    onSent,
  }
}
