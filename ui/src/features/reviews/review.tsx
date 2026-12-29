import clsx from 'clsx'
import {
  Check,
  ChevronRight,
  ExternalLink,
  GitPullRequest,
  MessageCircle,
  Play,
  RefreshCw,
  RotateCcw,
  Square,
  SquareTerminal,
  X,
} from 'lucide-react'
import { type ReactNode, useContext, useEffect, useMemo, useRef, useState } from 'react'

import {
  actKey,
  Actions,
  Age,
  answerAsk,
  answerConfirm,
  AskPort,
  ChatLaunch,
  Cmd,
  CommandErrors,
  Composer,
  CostChip,
  Crew,
  DecidedLine,
  doersOf,
  DoerTalk,
  draftLine,
  errorText,
  feedStamp,
  Findings,
  Fold,
  gateWord,
  getIssue,
  getReview,
  goHash,
  HaltCap,
  hasCost,
  HeadChips,
  href,
  INSPECTOR,
  ItemHead,
  ItemHero,
  ItemTalk,
  kilo,
  leaderCritter,
  leaderName,
  LevelApprove,
  LevelReview,
  levelOf,
  Md,
  memberOf,
  Meta,
  MoveBlock,
  mrRef,
  OpenBtn,
  outcome,
  OutwardConfirm,
  PageBody,
  PageHead,
  PageTop,
  pipelineWord,
  plural,
  postOff,
  RecordBox,
  RecordLink,
  recordHref,
  RecordPeek,
  RefusedRead,
  reviewCard,
  reviewCritter,
  roleInfo,
  roleName,
  ruleActed,
  run,
  RunControl,
  Section,
  shortRepo,
  ShowMore,
  Skeleton,
  STAGES,
  StageTrack,
  StepNote,
  Tag,
  textAnchor,
  TextLinks,
  ToneText,
  totalsOf,
  trackOf,
  COLUMNS,
  useAnchorFlash,
  useAvailable,
  useBefore,
  useHeld,
  useHeldCommand,
  useItemBanter,
  useLoadedBoard,
  useNow,
  usePanel,
  usePoll,
  useShown,
  WaitMR,
  WaitUserAction,
  type Draft,
  type StepAct,
} from '../../sdk'
import { Timeline } from '../../sdk/patrol'
import { ReviewDiff } from './review-diff'
import { useReviewTexts } from './review-texts'
import { reviewActs, reviewLane } from './inspector'
import { ReviewStepCard } from './step-card'
import { LEVEL_DOES, LEVEL_TONE, ruleWho } from './rules'

import type {
  Act,
  ActList,
  Ask,
  AskChoice,
  Board,
  DocVersion,
  Event,
  FindingPicks,
  ItemView,
  ReadWindow,
  ReviewDetail,
  Step,
  TextRow,
  Tone,
  Word,
} from '../../sdk'

const SHORT = 8

// The review's state word by its column.
function reviewWord(c?: ItemView, running?: boolean): Word {
  if (running) return { state: 'working', tone: 'work' }
  const o = c && outcome(c)
  if (o) return { state: o.text, tone: o.tone }
  switch (c?.state) {
    case 'new':
      return { state: 'new', tone: 'idle' }
    case 'asking':
      return { state: 'asks you', tone: 'you' }
    case 'waiting':
      return { state: 'waiting', tone: 'idle' }
    case 'working':
      return { state: 'working', tone: 'work' }
  }
  return { state: c?.state ?? 'idle', tone: 'idle' }
}

const stepLine = (s: Step) =>
  [s.result, s.output.report?.split('\n')[0]?.slice(0, 140)].filter(Boolean).join(': ') || 'running'

function stepTone(s: Step): Tone | undefined {
  if (s.result === 'failed') return 'fail'
  return s.ended ? undefined : 'work'
}

type Reply = { n: number; who?: string; text: string; unread: boolean; at?: number }

// The stored replies of the review, newest first; patrol keeps each as `NAME on DISCUSSION: TEXT` and only the newest one's time.
function repliesOf(c: ItemView): Reply[] {
  const read = c.extra?.replies_read ?? 0
  const at = Date.parse(c.extra?.reply_at ?? '') / 1000
  return (c.extra?.replies ?? [])
    .map((r, n, all) => {
      const [, who, text] = /^(\S+) on \S+: (.*)$/s.exec(r) ?? []
      return { n, who, text: text ?? r, unread: n >= read, at: n === all.length - 1 ? at : undefined }
    })
    .reverse()
}

// Whether the user may start the review again: it is done or waits for its author.
const mayAgain = (c: ItemView) => c.state === 'done' || (c.state === 'waiting' && c.waiting.reason === 'author')

const openPick = (c: ItemView) => [...(c.asks ?? [])].reverse().find(a => !a.answered) ?? c.ask

// The ask a review waits on.
export const askOfReview = (c?: ItemView) => (c?.state === 'asking' ? openPick(c) : undefined)

// The ask the findings are picked for: at level review alone.
export const pickOf = (c?: ItemView) => (levelOf(c) === LevelReview ? askOfReview(c) : undefined)

// Who the Banter box writes to: the reviewer once a review step started, the inspector before; nobody on a settled review.
export function talkTo(b: Board, c: ItemView) {
  if (['done', 'wontfix'].includes(c.state)) return undefined
  return c.trail?.some(s => s.step === 'review') ? roleName('reviewer') : leaderName(b, INSPECTOR)
}

const NO_QUESTION = 'Pick the findings to post below, then Post them.'
const NO_QUESTION_ELSEWHERE = 'Pick the findings to post, then Post them.'

// What a desk's button asks while it waits for its second press.
const SURE =
  'absolute top-full left-0 z-10 max-w-full rounded-md border border-line bg-raised px-2 text-12h break-words text-fg'

type PickBoxProps = { c: ItemView; picks?: FindingPicks; blockers?: number; findings?: string }

// The open pick: the findings below carry the checkboxes and Post; here the other answers. `picks`, on a desk, lists the
// ask for its menu with every answer and Approve then names the MR and its open `blockers`; `findings` is their address
// where they stand apart, which the box then opens with.
export function PickBox({ c, picks, blockers, findings }: PickBoxProps) {
  const b = useLoadedBoard()
  const ask = openPick(c)
  const hold = useHeld(ask?.id)
  const command = useHeldCommand('ask:' + ask?.id, String(c.id))
  const can = useAvailable()
  const [armed, setArmed] = useState(false)
  if (!ask) return null
  const again = ask.options.find(o => o.action === 'reply')
  const drop = ask.options.find(o => o.action === 'drop')
  const mr = mrRef(c)
  const sure = picks ? answerConfirm('review', 'approve', { key: 'Approve', mr, blockers }) : 'Approve the MR'
  const verdict = { id: c.id, verdict: 'approve' as const }
  const sendNothing = (d?: Draft) => {
    if (!drop) return
    const go = () => answerAsk(ask.id, drop.key, '')
    if (d) d.submit(go)
    else void hold.send(go)
  }
  const approveNow = () => void command.send('review-verdict', verdict)
  const sendAgain = (d: Draft) => again && d.submit((text, files) => answerAsk(ask.id, again.key, text, files))
  const pickLabel = picks && ['Pick findings', !!picks.live && picks.live].filter(Boolean).join(' · ')
  const canPick = !!picks && (picks.loading || picks.live > 0)
  const choices = (picked: FindingPicks, d?: Draft): AskChoice[] => {
    const n = picked.chosen.length
    const none = 'Post nothing'
    const toFindings = () => goHash(href('reviews', String(c.id), 'findings'))
    return [
      ...(canPick
        ? [{ key: 'pick', label: pickLabel ?? '', leads: 'f', first: !n, textless: true, press: toFindings }]
        : []),
      {
        key: 'post ' + picked.signature,
        first: n > 0,
        label: n ? `Post ${plural(n, 'comment')}` : 'Post comments',
        confirm: answerConfirm('review', 'post', { key: 'Post', n, mr }),
        tone: 'accent',
        off: postOff(picked),
        loading: picked.loading,
        textless: true,
        press: () => void picked.post(),
      },
      ...(drop ? [{ key: drop.key, label: none, confirm: none, textless: true, press: () => sendNothing(d) }] : []),
      {
        key: `approve ${blockers ?? 0}`,
        label: 'Approve',
        confirm: sure,
        tone: 'done',
        off: can.reason,
        textless: true,
        press: approveNow,
      },
      ...(again && d ? [{ key: again.key, label: 'Review again', write: !d.text, press: () => sendAgain(d) }] : []),
    ]
  }
  const none = findings ? NO_QUESTION_ELSEWHERE : NO_QUESTION
  const lead = findings && canPick && (
    <a
      href={findings}
      data-main-act
      className="inline-flex h-8 items-center gap-1 rounded-lg bg-accent pr-2 pl-3 text-body font-medium whitespace-nowrap text-[var(--on-accent)] shadow-sm hover:brightness-110"
    >
      {pickLabel}
      <ChevronRight className="size-3.5" aria-hidden />
    </a>
  )
  const port = (d?: Draft) =>
    picks && (
      <AskPort
        id={String(ask.id)}
        ask={ask.id}
        question={ask.question || none}
        choices={choices(picks, d)}
        draft={d && draftLine(d)}
        blocked={hold.held ? 'Answer sent' : undefined}
        wordless={!d}
      />
    )
  const nothing = (size: 'sm' | 'md', d?: Draft) =>
    drop && (
      <Cmd
        cmd=""
        size={size}
        busy={d ? d.busy : hold.held}
        onPress={() => sendNothing(d)}
        label="Post nothing"
        confirm="Post nothing"
        title={drop.label}
      />
    )
  const approve = (size: 'sm' | 'md', d?: Draft) => (
    <>
      <Cmd
        key={sure}
        cmd="review-verdict"
        args={verdict}
        size={size}
        busy={d ? d.busy : hold.held}
        icon={<Check className="size-3.5" />}
        label="Approve"
        tone="done"
        outline
        confirm={sure}
        title="Post nothing and approve the reviewed head"
        onArm={setArmed}
        onPress={picks && approveNow}
      />
      {picks && armed && <span className={SURE}>{sure}</span>}
    </>
  )
  return (
    <MoveBlock
      id="review-move"
      critter={leaderCritter(b, INSPECTOR)}
      nick={leaderName(b, INSPECTOR)}
      head="asks you"
      at={ask.at}
    >
      <RecordBox row={{ ask: String(ask.id) }} className="flex min-w-0 flex-col gap-2">
        {ask.question ? (
          <Md breaks className="max-w-[60rem] text-body leading-relaxed break-words">
            {ask.question}
          </Md>
        ) : (
          <p className="text-body">{none}</p>
        )}
        <div className="relative flex min-w-0 flex-wrap items-center gap-2">
          {again ? (
            <Composer
              bare
              draft={`review:${c.id}:again`}
              ask={ask.id}
              label="What to look at again"
              actions={d => (
                <>
                  {port(d)}
                  {lead}
                  <Cmd
                    cmd=""
                    size="md"
                    busy={d.busy}
                    onPress={() => sendAgain(d)}
                    icon={<RotateCcw className="size-3.5" />}
                    label="Review again"
                    inert={!d.text}
                    title={d.text ? again.label : 'Say what to look at'}
                  />
                  {nothing('md', d)}
                  {approve('md', d)}
                </>
              )}
            />
          ) : (
            <>
              {port()}
              {lead}
              {nothing('sm')}
              {approve('sm')}
            </>
          )}
        </div>
      </RecordBox>
    </MoveBlock>
  )
}

// An open ask of a review at level comment or approve, answered by its own options: patrol sends every standing finding,
// so there is nothing to pick.
export function StandingAsk({ c, ask }: { c: ItemView; ask: Ask }) {
  const b = useLoadedBoard()
  const hold = useHeld(ask.id)
  const can = useAvailable()
  const desk = useContext(OutwardConfirm)
  const [armed, setArmed] = useState<string>()
  const choices = ask.options
    .filter(o => o.action !== 'reply')
    .map((o): AskChoice & { drop: boolean } => ({
      key: o.key,
      label: o.label,
      drop: o.action === 'drop',
      tone: o.action === 'approve' ? 'done' : undefined,
      safe: o.action !== 'drop',
      confirm: o.action === 'drop' ? 'Post nothing?' : answerConfirm('review', o.action, { key: o.key, mr: mrRef(c) }),
      textless: true,
      press: () => void hold.send(() => answerAsk(ask.id, o.key, '')),
    }))
  return (
    <MoveBlock
      id="review-move"
      critter={leaderCritter(b, INSPECTOR)}
      nick={leaderName(b, INSPECTOR)}
      head="asks you"
      at={ask.at}
    >
      <RecordBox row={{ ask: String(ask.id) }} className="flex min-w-0 flex-col gap-2">
        <Md breaks className="max-w-[60rem] text-body leading-relaxed break-words">
          {ask.question}
        </Md>
        <div className="relative flex min-w-0 flex-wrap items-center gap-2">
          <AskPort
            id={String(ask.id)}
            ask={ask.id}
            question={ask.question}
            choices={choices}
            blocked={can.reason ?? (hold.held ? 'Answer sent' : undefined)}
            wordless
          />
          {choices.map(x => (
            <Cmd
              key={x.key}
              cmd=""
              busy={hold.held}
              label={x.label}
              tone={x.tone}
              safe={x.safe}
              confirm={x.drop ? x.confirm : undefined}
              outward={x.drop ? undefined : x.confirm}
              onArm={on => (on ? setArmed(x.key) : setArmed(was => (was === x.key ? undefined : was)))}
              onPress={x.press}
            />
          ))}
          {desk && armed && <span className={SURE}>{choices.find(x => x.key === armed)?.confirm}</span>}
        </div>
      </RecordBox>
    </MoveBlock>
  )
}

const ICON_ONLY = 'size-7 justify-center !px-0'

const CLOSE_CHAT = 'Close the chat? The review then goes on with its steps.'

// The run control of an open review: held while it is frozen or stopped.
function reviewRun(c?: ItemView, align?: 'left' | 'right', shown?: boolean): ReactNode {
  if (!c || ['done', 'wontfix'].includes(c.state)) return undefined
  return (
    <RunControl target={String(c.id)} run={c.run} held={!!c.frozen || c.run === 'stop'} align={align} shown={shown} />
  )
}

// The run toggle of an open review and the MR's link.
export function reviewHeadActs(c: ItemView | undefined, url: string, shown?: boolean): Act[] {
  const held = !!c && (!!c.frozen || c.run === 'stop')
  const acts: Act[] = []
  if (c && !['done', 'wontfix'].includes(c.state))
    acts.push({
      id: 'run',
      label: held ? 'Start' : 'Stop',
      icon: held ? <Play className="size-3.5" /> : <Square className="size-3.5" />,
      cmd: held ? 'item-start' : 'item-stop',
      args: { item: c.id },
      button: reviewRun(c, 'right', shown),
    })
  if (url)
    acts.push({
      label: 'Open the MR',
      icon: <ExternalLink className="size-3.5" />,
      href: url,
      button: <OpenBtn href={url} title="Open the MR" />,
    })
  return acts
}

type OnAct = (act: StepAct) => void

// What the head, the hero and the desk share: word, buttons, `⋯` rows, facts.
export function useReviewControls(
  c: ItemView | undefined,
  data: ReviewDetail | undefined,
  armClose: boolean | undefined,
  setActing: OnAct,
  old?: boolean, // the act line carries the wait text
  desk?: { blockers: number }, // a second press names the MR, an Approve's the open blockers too
) {
  const picked = useRef(false)
  const [chatFor, setChatFor] = useState<number>()
  // A desk's pick may move to another review under an open Chat.
  if (chatFor !== undefined && chatFor !== c?.id) setChatFor(undefined)
  const chatting = chatFor !== undefined && chatFor === c?.id
  const setChatting = (on: boolean) => setChatFor(on ? c?.id : undefined)
  const sure = (action: 'approve' | 'need-work' | 'retry', off: string) =>
    (desk && c && answerConfirm('review', action, { key: '', mr: mrRef(c), blockers: desk.blockers })) ?? off
  const sureApprove = sure('approve', 'Approve the MR')
  const [armed, setArmed] = useState(false)
  const b = useLoadedBoard()
  const doers = c ? doersOf(b, c.id) : []
  const s = doers[0]
  const answering = c?.trail?.filter(x => !x.ended).at(-1)?.step === 'answer'
  const word = reviewWord(c, !!s?.busy && !answering)
  const level = levelOf(c)
  const reviewed = data?.reviewed_sha || c?.sha || ''
  const head = data?.head || c?.extra?.head || ''
  const moved = !!reviewed && !!head && reviewed !== head
  const open = !!c && !['done', 'wontfix'].includes(c.state)
  const acts = (c ? reviewActs(c) : []).map(a => ({ ...a, confirm: a.confirm && sure('retry', a.confirm) }))
  const retry = acts.find(a => a.cmd === 'review-retry')
  const stop = acts.find(a => a.cmd === 'review-stop')
  const reset = acts.find(a => a.cmd === 'review-reset')
  const verdict = data?.verdict
  const pipeline = pipelineWord(c?.extra?.pipeline)
  const waitsOnMR = c?.state === 'waiting' && c.waiting.reason === WaitMR
  const idle = c ? reviewCritter(c.id) : { kind: roleInfo('reviewer')?.critter ?? 'kitten', name: 'reviewer' }
  const gate = gateWord(c)
  const gated = (c?.state === 'new' || waitsOnMR) && !!gate
  const failedPipeline = !c?.extra?.draft && c?.extra?.pipeline === 'failed'
  let until = 'the pipeline finishes'
  if (c?.extra?.draft) until = 'the MR leaves draft'
  else if (failedPipeline) until = 'the pipeline passes'
  let waitLine: string | undefined
  if (gated) {
    waitLine =
      failedPipeline && !waitsOnMR
        ? 'skipped: pipeline failed · take it to review anyway'
        : `${waitsOnMR ? 'starts when' : 'waits until'} ${until}`
  }
  const idleLine = old ? waitLine : undefined
  const doing = s ? (s.agents?.[0]?.desc ?? (answering ? 'answering your comment' : 'reading the change')) : undefined
  const lane = c && {
    ...reviewLane(b, c),
    card: (_: string, n: number) => <ReviewStepCard c={c} column={COLUMNS[n][0]} line={doing ?? waitLine} />,
  }
  const id = c?.id ?? 0
  const refresh = c && (
    <Cmd
      cmd="review-refresh"
      args={{ id }}
      start="network"
      icon={<RefreshCw className="size-3.5" />}
      className={ICON_ONLY}
      ariaLabel="Refresh"
      title="Refresh: read this MR from GitLab again"
    />
  )
  const retryBtn = !!retry && (
    <Cmd
      cmd=""
      icon={<RefreshCw className="size-3.5" />}
      className={ICON_ONLY}
      ariaLabel={retry.label}
      title={`${retry.label}: run the ${retry.label.slice('Retry '.length)} step again`}
      onPress={() => setActing(retry)}
    />
  )
  const resume = c?.state === 'waiting' && c.waiting.reason === WaitUserAction && (
    <Cmd
      cmd="item-resume"
      args={{ id }}
      icon={<Play className="size-3.5" />}
      className={ICON_ONLY}
      ariaLabel="Resume"
      tone="you"
      outline
      title={'Resume: ' + (c.waiting.ref || 'review the MR again')}
    />
  )
  const take = !!c && (c.state === 'new' || waitsOnMR) && (
    <Cmd
      cmd="review-take"
      args={{ id }}
      start="reviews"
      icon={<Play className="size-3.5" />}
      className={ICON_ONLY}
      ariaLabel="Review now"
      title="Review now: start the review at level review, beyond the slots"
    />
  )
  const againAct: StepAct | undefined =
    c && mayAgain(c) ? { cmd: 'review-take', args: { id }, label: 'Review again' } : undefined
  const again = againAct && (
    <Cmd
      cmd=""
      start="reviews"
      icon={<RotateCcw className="size-3.5" />}
      className={ICON_ONLY}
      ariaLabel="Review again"
      title="Review again: start the review at level review, with an optional comment"
      onPress={() => setActing(againAct)}
    />
  )
  const byHand = !!c && c.state === 'done' && levelOf(c) === LevelApprove && !c.extra?.auto && !c.extra?.verdict
  const handApprove = byHand && (
    <Cmd
      key={sureApprove}
      cmd="review-verdict"
      args={{ id, verdict: 'approve' }}
      icon={<Check className="size-3.5" />}
      className={ICON_ONLY}
      ariaLabel="Approve"
      tone="done"
      outline
      confirm={sureApprove}
      onArm={setArmed}
      title="Approve the reviewed head by hand"
    />
  )
  const decide = !!c && open && c.state !== 'new'
  const approve = decide && (
    <Cmd
      key={sureApprove}
      cmd="review-verdict"
      args={{ id, verdict: 'approve' }}
      icon={<Check className="size-3.5" />}
      className={ICON_ONLY}
      ariaLabel="Approve"
      tone="done"
      outline
      confirm={sureApprove}
      onArm={setArmed}
      title="Approve the reviewed head"
    />
  )
  const chatName = 'chat-review-' + id
  const chatOpen = !!c && (b.sessions ?? []).some(x => x.name === chatName && x.state === 'running')
  const chatAsk = !!c && !chatOpen && decide
  const goChat = chatOpen && (
    <Cmd
      cmd="focus"
      args={{ name: chatName }}
      icon={<SquareTerminal className="size-3.5" />}
      className={ICON_ONLY}
      ariaLabel="Go to chat"
      title="Bring the chat with the reviewer forward"
    />
  )
  const closeChat = chatOpen && (
    <Cmd
      cmd="session-stop"
      args={{ name: chatName }}
      icon={<X className="size-3.5" />}
      className={ICON_ONLY}
      ariaLabel="Close chat"
      tone="fail"
      confirm={CLOSE_CHAT}
      armed={armClose}
      title="Close the chat with the reviewer; the review's steps then go on"
    />
  )
  const startChat = chatAsk && (
    <ChatLaunch
      open={chatting}
      onOpenChange={setChatting}
      cmd="review-chat"
      args={{ id }}
      icon={<MessageCircle className="size-3.5" />}
      iconOnly
      label="Chat"
      launch={memberOf('reviewer')?.chat}
      inert={!!s}
      title={
        s
          ? 'A review step is running · chat once it ends'
          : "Chat with the reviewer in the review's worktree; the review's steps wait while it is open"
      }
    />
  )
  // Of Resume, Retry, Review now, Review again and Approve only the first that applies is a button, none while a chat is open.
  const lead = [
    resume && 'resume',
    retryBtn && 'retry',
    take && 'take',
    again && 'again',
    (handApprove || approve) && 'approve',
  ].find(Boolean)
  const only = (key: string, node: ReactNode) => (!chatOpen && lead === key ? node : undefined)
  const levelTag = level !== LevelReview && (
    <Tag key="level" tone={LEVEL_TONE[level] ?? 'idle'} title={LEVEL_DOES[level]}>
      {level}
    </Tag>
  )
  const rule = c?.rule ? b.rules?.find(x => x.id === c.rule) : undefined
  const ruleTag = !!c?.rule && (
    <Tag key="rule" tone="idle" title={rule ? `${ruleWho(rule)} → ${rule.level}` : undefined}>
      rule #{c.rule}
    </Tag>
  )
  const draftTag = c?.extra?.draft && (
    <Tag key="draft" tone="idle" title="A draft MR waits until it is out of draft">
      draft
    </Tag>
  )
  const frozen = c?.frozen && (
    <ToneText key="frozen" tone="idle">
      frozen: waits to start {c.frozen}
    </ToneText>
  )
  const pipelineText = pipeline && (
    <ToneText key="pipeline" tone={pipeline.tone}>
      pipeline {pipeline.text}
    </ToneText>
  )
  const autoTag = c && ruleActed(c) && (
    <Tag key="auto" tone="claude" title="A rule acted without you">
      auto
    </Tag>
  )
  const sha = reviewed && (
    <span key="sha" className="font-mono" title={'reviewed ' + reviewed}>
      {reviewed.slice(0, SHORT)}
    </span>
  )
  const movedText = moved && (
    <ToneText key="moved" tone="work">
      head moved since the review
    </ToneText>
  )
  const verdictText = verdict && (
    <ToneText key="verdict" tone={verdict === 'approve' ? 'done' : 'fail'}>
      reviewer: {verdict}
    </ToneText>
  )
  return {
    idle,
    again: chatOpen ? undefined : againAct,
    word,
    say: answering ? { ...word, tone: 'work' as const } : word,
    line: doing ?? idleLine,
    lane,
    waitLine,
    sure: desk && armed ? sureApprove : undefined, // while the head's Approve waits for its second press
    title: c ? mrRef(c) : 'Review',
    // The Compare look's hero meta, the old head's facts in one line.
    meta: [levelTag, ruleTag, draftTag, frozen, pipelineText, autoTag, verdictText, sha, movedText],
    keep: [levelTag, ruleTag, draftTag],
    chips: [c?.extra?.author, shortRepo(c?.repo ?? data?.repo), pipelineText, autoTag, frozen, sha, movedText],
    onMenuClose: (e: globalThis.Event) => {
      if (picked.current) e.preventDefault()
      picked.current = false
    },
    actions: [
      !!c && {
        label: 'Refresh',
        icon: <RefreshCw className="size-3.5" />,
        cmd: 'review-refresh',
        args: { id: c.id },
        start: 'network',
        button: refresh,
      },
      !!c &&
        !!data?.worktree && {
          label: 'Terminal in this worktree',
          icon: <SquareTerminal className="size-3.5" />,
          cmd: 'review-console',
          args: { id: c.id },
        },
      chatOpen && {
        label: 'Go to chat',
        icon: <SquareTerminal className="size-3.5" />,
        cmd: 'focus',
        args: { name: chatName },
        button: goChat,
      },
      chatOpen && {
        label: 'Close chat',
        icon: <X className="size-3.5" />,
        cmd: 'session-stop',
        args: { name: chatName },
        confirm: CLOSE_CHAT,
        tone: 'fail',
        button: closeChat,
      },
      chatAsk && {
        label: 'Chat',
        icon: <MessageCircle className="size-3.5" />,
        onSelect: () => setChatting(true),
        sends: true,
        disabled: s ? 'A review step is running · chat once it ends' : undefined,
        opens: true,
        button: startChat,
      },
      !!stop && {
        label: 'Stop step',
        icon: <Square className="size-3" />,
        onSelect: () => {
          picked.current = true
          setActing(stop)
        },
        sends: true,
      },
      !!reset && {
        label: reset.label,
        icon: <RotateCcw className="size-3.5" />,
        onSelect: () => {
          picked.current = true
          setActing(reset)
        },
        sends: true,
      },
      !!resume && {
        label: 'Resume',
        icon: <Play className="size-3.5" />,
        cmd: 'item-resume',
        args: { id },
        tone: 'you',
        button: only('resume', resume),
      },
      !!take && {
        label: 'Review now',
        icon: <Play className="size-3.5" />,
        cmd: 'review-take',
        args: { id },
        start: 'reviews',
        button: only('take', take),
      },
      !!againAct &&
        !chatOpen && {
          label: 'Review again',
          icon: <RotateCcw className="size-3.5" />,
          onSelect: () => {
            picked.current = true
            setActing(againAct)
          },
          sends: true,
          start: 'reviews',
          button: only('again', again),
        },
      !!(handApprove || approve) && {
        label: 'Approve',
        icon: <Check className="size-3.5" />,
        cmd: 'review-verdict',
        args: { id, verdict: 'approve' },
        confirm: sureApprove,
        tone: 'done',
        button: only('approve', handApprove || approve),
      },
      !!decide && {
        label: 'Request changes',
        icon: <X className="size-3.5" />,
        cmd: 'review-verdict',
        args: { id, verdict: 'need-work' },
        confirm: sure('need-work', 'Request changes'),
        safe: true,
      },
      !!retry && {
        label: retry.label,
        icon: <RefreshCw className="size-3.5" />,
        onSelect: () => {
          picked.current = true
          setActing(retry)
        },
        sends: true,
        button: only('retry', retryBtn),
      },
    ] satisfies ActList,
  }
}

type Controls = ReturnType<typeof useReviewControls>

type HeadProps = { c: ItemView; ctl: Controls; acts: Act[]; now: number }

// The review in the first of its columns: its ref, state and buttons, why one is off, the whole title, the track and a
// line of facts.
export function ReviewColumnHead({ c, ctl, acts, now }: HeadProps) {
  // A note opened from the menu keeps the focus the menu gives back.
  const toNote = (e: globalThis.Event) => {
    const field = document.querySelector<HTMLElement>('[data-review-note] input')
    if (!field) return
    e.preventDefault()
    field.focus()
  }
  return (
    <div className="flex flex-col gap-0.5 px-3 pt-1.5 pb-1">
      <div className="relative flex min-w-0 items-start gap-2 text-meta text-mute">
        <div className="flex min-h-7 min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
          <span className="text-body text-accent">{mrRef(c)}</span>
          <HeadChips
            items={[
              <ToneText key="state" tone={ctl.word.tone}>
                {ctl.word.state}
              </ToneText>,
              ...ctl.keep,
            ]}
          />
        </div>
        <div className="flex flex-none items-center gap-1.5">
          <HaltCap value="x">
            <Actions acts={acts} spacer={false} onMenuClose={toNote} />
          </HaltCap>
        </div>
        {ctl.sure && <p className={clsx(SURE, 'right-0 left-auto')}>{ctl.sure}</p>}
      </div>
      {acts
        .filter(a => a.disabled)
        .map(a => (
          <p key={a.label} className="font-sans text-12h break-words text-mute">
            {a.label}: {a.disabled}
          </p>
        ))}
      <h2 className="font-sans text-prose leading-snug font-semibold break-words">{c.title}</h2>
      {ctl.lane && !isSettled(c) && <StageTrack t={trackOf(ctl.lane, STAGES)} head={ctl.lane.head} />}
      <Meta
        items={[
          c.extra?.author,
          shortRepo(c.repo),
          ...ctl.meta.filter(m => !ctl.keep.some(k => k === m)),
          <Age key="age" epoch={c.closed ?? c.created} className="text-time text-faint" />,
          hasCost(c.stats) && <CostChip key="cost" stats={c.stats} now={now} />,
        ]}
      />
    </div>
  )
}

type NowProps = {
  c: ItemView
  ctl: Controls
  picks: FindingPicks
  blockers: number
  findings: string // the address of the findings
  outcome: ReactNode[]
  onAct: OnAct
}

// What a review needs or does now: the session at work or what it waits for, its question, the replies and how it ended.
export function ReviewNow({ c, ctl, picks, blockers, findings, outcome: texts, onAct }: NowProps) {
  const b = useLoadedBoard()
  const s = doersOf(b, c.id)[0]
  const ask = askOfReview(c)
  const replies = repliesOf(c)
  return (
    <>
      {s ? (
        <DoerTalk s={s} line={ctl.line} />
      ) : (
        ctl.waitLine && <p className="text-12h break-words text-mute">{ctl.waitLine}</p>
      )}
      <DecidedLine c={c} />
      <CommandErrors target={String(c.id)} />
      {ask &&
        (pickOf(c) ? (
          <PickBox key={ask.id} c={c} picks={picks} blockers={blockers} findings={findings} />
        ) : (
          <StandingAsk key={ask.id} c={c} ask={ask} />
        ))}
      {replies.some(r => r.unread) && (
        <div className="-mx-3 border-t border-line">
          <UnreadReplies c={c} again={ctl.again} onAct={onAct} />
        </div>
      )}
      {texts.length > 0 && <ol className="flex flex-col gap-4">{texts}</ol>}
      {replies.some(r => !r.unread) && (
        <div className="-mx-3 border-t border-line">
          <EarlierReplies c={c} />
        </div>
      )}
    </>
  )
}

// The hero under the head: the critter at work, the state word, the act line and the crew. In the Compare look it also
// holds the old title line, the run toggle and the buttons.
function ReviewHero({ c, ctl, old }: { c?: ItemView; ctl: Controls; old?: boolean }) {
  const run = reviewRun(c)
  return (
    <ItemHero
      c={c}
      idle={{ role: 'reviewer', critter: ctl.idle }}
      word={ctl.word}
      say={ctl.say}
      decided={!old}
      line={ctl.line}
      untitled={!old}
      title={old ? ctl.title : undefined}
      stepper={old && ctl.lane ? <StageTrack t={trackOf(ctl.lane, STAGES)} head={ctl.lane.head} /> : undefined}
      meta={old ? [run && <span key="run">{run}</span>, ...ctl.meta] : undefined}
      onMenuClose={old ? ctl.onMenuClose : undefined}
      actions={old ? ctl.actions : undefined}
      extra={c && <Crew scope={{ kind: 'review', id: String(c.id) }} />}
    />
  )
}

// The page head: crumbs, the ref, the run toggle and the buttons; the whole title; the chips; the stage track with the
// totals; the links to the texts.
function ReviewItemHead({
  c,
  ctl,
  url,
  title,
  now,
  shown,
  links,
}: {
  c?: ItemView
  ctl: Controls
  url: string
  title: string
  now: number
  shown?: boolean
  links: { label: string; anchor: string }[]
}) {
  return (
    <ItemHead
      lead={c && <span className="font-mono text-body text-accent">{mrRef(c)}</span>}
      title={title}
      actions={[...reviewHeadActs(c, url, shown), ...ctl.actions]}
      onMenuClose={ctl.onMenuClose}
      keep={ctl.keep}
      chips={ctl.chips}
      stats={c?.stats}
      now={now}
      stepper={ctl.lane && <StageTrack t={trackOf(ctl.lane, STAGES)} head={ctl.lane.head} />}
      status={[ctl.waitLine]}
      texts={links.length > 0 ? <TextLinks links={links} /> : undefined}
    />
  )
}

type FullCard = {
  card?: ItemView
  pending: boolean
  missing: boolean // there is no such review
  err?: string
  retry: () => void
}

type GotCard = { id: number; k: string; full?: ItemView; missing?: boolean; err?: string }

// The board holds a review's summary; this fetches the full review again on each move of the summary and lays the card
// out with all of it, the last full record kept while a fetch runs. `wanted` names a review the board may not list.
export function useFullCard(base?: ItemView, wanted?: number): FullCard {
  const id = base?.id ?? wanted
  const summary = base ? !base.steps : id !== undefined
  const [tries, setTries] = useState(0)
  const k = [id, feedStamp(base), base?.updated, tries].join('\0')
  const [got, setGot] = useState<GotCard | null>(null)
  useEffect(() => {
    if (!summary || id === undefined) return
    const ctrl = new AbortController()
    getIssue(id, ctrl.signal)
      .then(full => setGot(full.kind === 'review' ? { id, k, full } : { id, k, missing: true }))
      .catch((e: unknown) => {
        if (ctrl.signal.aborted) return
        const missing = e instanceof RefusedRead && e.status === 404
        setGot(was => ({ id, k, full: was?.id === id ? was.full : undefined, missing, err: errorText(e) }))
      })
    return () => ctrl.abort()
  }, [summary, id, k])
  const same = got?.id === id ? got : null
  const full = same?.full
  const card = useMemo(() => {
    if (!base || !full) return base ?? full
    const { docs, steps, asks, comments, artifacts, events, calls } = full
    return { ...base, docs, steps, asks, comments, artifacts, events, calls, lean: false }
  }, [base, full])
  return {
    card,
    pending: summary && !full && !same?.err && !same?.missing,
    missing: !card && (id === undefined || !!same?.missing),
    err: same?.k === k ? same.err : undefined,
    retry: () => setTries(n => n + 1),
  }
}

// Marks a review seen once it is drawn.
export function useSeenDrawn(c: ItemView | undefined, on: boolean) {
  const sent = useRef(new Set<number>())
  const id = on && c?.extra?.unseen ? c.id : undefined
  useEffect(() => {
    if (id === undefined || sent.current.has(id)) return
    sent.current.add(id)
    void run('review-seen', { ids: [id] })
  }, [id])
}

export const isSettled = (c: ItemView) => ['done', 'wontfix'].includes(c.state)

// The open blockers of a review, by its card's count until its findings are read.
export const blockersOf = (c: ItemView | undefined, data: ReviewDetail | undefined) =>
  data ? data.findings.filter(f => f.severity === 'blocker' && f.status === 'open').length : (c?.findings?.blocker ?? 0)

// The latest summary, which an open pick asks in its question already, then what was posted and the verdicts.
export function outcomeTexts(rows: TextRow[], asked: boolean): ReactNode[] {
  const summary = asked ? undefined : rows.findLast(r => r.anchor?.startsWith(textAnchor('summary')))
  const last = rows.filter(r => [textAnchor('posted'), textAnchor('verdict')].includes(r.anchor ?? ''))
  return [summary, ...last].flatMap(r => (r ? [r.node] : []))
}

export function Steps({ c, pending, err }: { c: ItemView; pending?: boolean; err?: string }) {
  const panel = usePanel()
  const steps = c.steps ?? []
  const count = c.steps?.length ?? c.trail?.length ?? 0
  if (!count) return null
  if (pending || err || !c.steps)
    return (
      <Section id="review-steps" title="Steps" count={count}>
        {err ? <div className="px-3 py-2 text-body text-fail">{err}</div> : <Skeleton />}
      </Section>
    )
  return (
    <Section id="review-steps" title="Steps" count={steps.length}>
      {steps.map(s => (
        <div
          key={s.id}
          className={clsx(
            'flex min-w-0 gap-2 border-t border-line first:border-t-0',
            panel ? 'px-3 py-2' : 'px-4 py-2.5',
          )}
        >
          <span className="w-4 flex-none" aria-hidden />
          <div className="min-w-0 flex-1">
            <div className="text-title font-medium">
              {s.step}
              {s.round > 1 && <span className="ml-1 text-mute">×{s.round}</span>}
            </div>
            <Meta
              items={[
                <ToneText key="r" tone={stepTone(s)}>
                  {stepLine(s)}
                </ToneText>,
                s.model,
                !!s.tokens && `${kilo(s.tokens)} tokens`,
                !!s.minutes && `${s.minutes} min`,
                <Age key="age" epoch={s.started} className="text-time text-faint" />,
                <RecordLink
                  key="rec"
                  kind="step"
                  id={s.id}
                  bare
                  href={recordHref('item_step', s.id)}
                  card={<RecordPeek table="item_step" id={String(s.id)} />}
                />,
              ]}
            />
          </div>
        </div>
      ))}
    </Section>
  )
}

function ReplyRow({ r }: { r: Reply }) {
  const panel = usePanel()
  return (
    <div className={clsx('border-t border-line first:border-t-0', panel ? 'px-3 py-2' : 'px-4 py-2.5')}>
      <Fold>
        <Md className="max-w-[60rem]">{r.text}</Md>
      </Fold>
      <Meta items={[r.who, !!r.at && <Age key="age" epoch={r.at} className="text-time text-faint" />]} />
    </div>
  )
}

// The replies no review has read yet, beside the Review again that hands them to the reviewer.
export function UnreadReplies({ c, again, onAct }: { c: ItemView; again?: StepAct; onAct: OnAct }) {
  const unread = repliesOf(c).filter(r => r.unread)
  const { shown, hidden, more } = useShown(unread)
  if (!unread.length) return null
  return (
    <Section
      id="review-unread"
      title="New replies"
      count={unread.length}
      fixed
      flush
      right={
        again && (
          <Cmd
            cmd=""
            start="reviews"
            icon={<RotateCcw className="size-3.5" />}
            label="Review again"
            title="Start the review again, with an optional comment; the reviewer reads these replies"
            onPress={() => onAct(again)}
          />
        )
      }
    >
      {shown.map(r => (
        <ReplyRow key={r.n} r={r} />
      ))}
      <ShowMore hidden={hidden} onShow={more} />
    </Section>
  )
}

// The replies a finished review has read.
export function EarlierReplies({ c }: { c: ItemView }) {
  const replies = repliesOf(c).filter(r => !r.unread)
  const { shown, hidden, more } = useShown(replies)
  if (!replies.length) return null
  return (
    <Section id="review-replies" title="Earlier replies" count={replies.length} fixed flush>
      {shown.map(r => (
        <ReplyRow key={r.n} r={r} />
      ))}
      <ShowMore hidden={hidden} onShow={more} />
    </Section>
  )
}

// The Section an anchor is in.
function foldOfAnchor(anchor: string) {
  if (anchor === 'review-diff') return 'review-diff'
  return /^(text-.+|step-\d+|(message|run|said)-\d+)$/.test(anchor) ? 'review-talk' : undefined
}

// The review as an item page; `fixed` stands in for the loaded detail, activity and MR description versions.
export function ReviewPage({
  id,
  fixed,
}: {
  id: string
  fixed?: {
    detail: ReviewDetail
    events: Event[]
    armClose?: boolean
    shown?: boolean
    docs?: DocVersion[]
    banter?: ReadWindow
  }
}) {
  const panel = usePanel()
  const before = useBefore()
  const b = useLoadedBoard()
  const now = useNow(5000) / 1000
  const [acting, setActing] = useState<StepAct | null>(null)
  const { card: c, pending, err: fullErr } = useFullCard(reviewCard(b, id))
  const [unseen] = useState(() => !!c?.extra?.unseen)
  const sent = useRef(false)
  useEffect(() => {
    if (sent.current || !unseen) return
    sent.current = true
    void run('review-seen', { ids: [Number(id)] })
  }, [unseen, id])
  const polled = usePoll<ReviewDetail>(id, getReview, 5000)
  const { data, err, reload } = fixed ? { ...polled, data: fixed.detail, err: '' } : polled
  const url = data?.url || c?.mr || ''
  const pick = c?.state === 'asking' && levelOf(c) === LevelReview
  const asked = pickOf(c)
  const open = askOfReview(c)
  const ctl = useReviewControls(c, data ?? undefined, fixed?.armClose, setActing, before)
  const { rows, links, pending: textsPending } = useReviewTexts(c, data ?? undefined, panel, fixed?.docs)
  const win = useItemBanter(c, rows, fixed?.banter)
  useAnchorFlash(foldOfAnchor, !pending && !textsPending && win.ready)
  const diff = c && <ReviewDiff id={c.id} rev={data?.reviewed_sha || c.sha} />
  const blocks = (
    <>
      {acting && <StepNote key={actKey(acting)} act={acting} onClose={() => setActing(null)} />}
      {c && <UnreadReplies c={c} again={ctl.again} onAct={setActing} />}
      {c && open && (
        <div className={clsx(panel && 'border-b border-line p-3')}>
          {asked ? <PickBox c={c} /> : <StandingAsk key={open.id} c={c} ask={open} />}
        </div>
      )}
      {err && <div className="px-3 py-2 text-body text-fail">{err}</div>}
      {!data && <Skeleton failed={!!err} />}
      {data && (
        <Findings
          key={pick ? 'pick' : 'read'}
          id={id}
          findings={data.findings}
          mr={url}
          sha={data.reviewed_sha}
          pick={pick}
          ask={asked?.id}
          reload={() => void reload()}
        />
      )}
      {panel && diff}
      {c && <EarlierReplies c={c} />}
      {c && <Steps c={c} pending={pending} err={fullErr} />}
      <Section id="review-activity" title="Activity">
        <Timeline filter={{ item: Number(id) }} fixed={fixed?.events} />
      </Section>
    </>
  )
  const talk = c && (
    <ItemTalk item={c} id="review-talk" to={talkTo(b, c)} pending={pending || textsPending} texts={rows} win={win} />
  )
  return (
    <div className="flex flex-col">
      <PageTop
        head={
          <div className={clsx(panel && 'px-3 pt-2')}>
            {before ? (
              <PageHead
                title={c?.title ?? url ?? id}
                icon={GitPullRequest}
                wrap
                right={url && <OpenBtn href={url} title="Open the MR" />}
                meta={<Meta items={[c?.extra?.author, shortRepo(c?.repo ?? data?.repo), ...totalsOf(c?.stats, now)]} />}
              />
            ) : (
              <ReviewItemHead
                c={c}
                ctl={ctl}
                url={url}
                title={c?.title ?? url ?? id}
                now={now}
                shown={fixed?.shown}
                links={links}
              />
            )}
          </div>
        }
        hero={<ReviewHero c={c} ctl={ctl} old={before} />}
      />
      {panel ? (
        <div className="flex min-w-0 flex-col">
          {blocks}
          {talk}
        </div>
      ) : (
        <PageBody side={talk} full={diff}>
          {blocks}
        </PageBody>
      )}
    </div>
  )
}
