import { Suspense, useMemo, useState, type ReactNode } from 'react'

import { PanelContext } from '../../lib/route'
import { useLoadedBoard } from '../../lib/store'
import { DesignBox, movingTasks } from '../../features/tasks'
import { AddRule, LazyReviewDesk, ReviewDiff, RuleLine, Rules, ReviewLine, ReviewPage } from '../../features/reviews'
import { Skeleton } from '../../ui/skeleton'
import { Findings } from '../review/findings'
import { ColReviewing, ColVerdict, StateWaiting, type ItemSummary } from '../../api/tracker'
import { RolloutAsk } from '../task/rollout-ask'
import { TaskMove } from '../task/task-move'
import { type Fixture } from '../../features/page'
import {
  LONG_TEXT,
  cardBanter,
  kitFindings,
  kitLeaderBoard,
  kitPickBoard,
  kitReviewChatBoard,
  kitReviewDetail,
  kitReviews,
  kitRules,
} from './fixtures'
import { Caption } from './item'
import { Frame, OnBoard, State } from './leaders'

import type { Board, RolloutRow } from '../../lib/types'

const noop = () => {}

const ago = (m: number) => Math.floor(Date.now() / 1000) - m * 60

// The leader board with review 520 waiting after its steps, the runner's stored decision saying why.
function kitDecidedBoard(fixture: Fixture): Board {
  const b = kitLeaderBoard(fixture)
  const reason = fixture === 'long' ? LONG_TEXT : 'waits for the MR pipeline'
  const leaders = b.leaders?.map(l =>
    l.role === 'inspector'
      ? {
          ...l,
          cards: l.cards.map((c): ItemSummary =>
            c.id === 520
              ? {
                  ...c,
                  state: StateWaiting,
                  ask: undefined,
                  trail: (c.trail ?? []).map(s => ({ ...s, ended: s.ended || s.started + 60 })),
                  decided: { step: 'post', reason, at: ago(25) },
                }
              : c,
          ),
        }
      : l,
  )
  return { ...b, leaders }
}

const LONG_SERVICE = 'pictures-lesson-reconciliation-worker'
const LONG_REF = 'DEMO-105-retry-budget-for-the-poster-client-with-backoff'

// A stubbed deploy that waits for the user's pick of checks.
const ASK: RolloutRow = {
  id: 7,
  service: 'pictures',
  env: 'stage',
  ref: 'v1.2.4',
  status: 'choosing',
  tone: 'you',
  key: 'DEMO-101',
  mrs: ['https://gitlab.example/acme/pictures/-/merge_requests/5'],
  ts: ago(2),
  checks: [],
  can: { run: true, skip: true },
  offer: ['0m', '30m', '1h', '4h', '12h', '24h'],
  pick: ['0m', '30m'],
}

const MR = 'https://git.example/acme/core/-/merge_requests/20'

function Design({ fixture }: { fixture: Fixture }) {
  const long = fixture === 'long'
  const design = {
    parts: [
      {
        name: 'pictures',
        repo: 'acme/pictures',
        branch: '',
        title: long ? LONG_TEXT : 'Retry budget in the poster client',
        items: long ? [LONG_TEXT, 'retry once within the budget'] : ['retry once within the budget'],
        done_when: [],
        size: 'M',
      },
    ],
    file: ['pictures'],
  }
  return (
    <div className="flex max-w-[640px] flex-col gap-3">
      <State name="pending">
        <DesignBox taskKey="DEMO-105" design={design} />
      </State>
      <State name="Request changes open">
        <DesignBox taskKey="DEMO-106" design={design} open />
      </State>
      <State name="locked by the research chat">
        <DesignBox taskKey="DEMO-107" design={design} locked="Research chat is open" />
      </State>
    </div>
  )
}

// The tasks hero's questions: a block per task the fixture board has waiting, without its polled detail.
function TasksYourMove() {
  const tasks = movingTasks(useLoadedBoard())
  return (
    <div className="flex max-w-[430px] flex-col gap-2.5">
      {tasks.length ? (
        tasks.map(t => <TaskMove key={t.key} t={t.row} taskKey={t.key} detail={null} named />)
      ) : (
        <Caption>nothing waits for you: no block</Caption>
      )}
    </div>
  )
}

function DeskOn({ name, b, fixture, picked }: { name: string; b: Board; fixture: Fixture; picked: boolean }) {
  const [q, setQ] = useState('')
  const { detail } = useMemo(() => kitReviewDetail(fixture), [fixture])
  const findings = picked ? detail.findings : detail.findings.map(f => ({ ...f, picked: false }))
  const readOf = (c: ItemSummary) => ({
    detail: c.id === 520 ? { ...detail, findings } : undefined,
    banter: cardBanter(c),
  })
  return (
    <State name={name}>
      <OnBoard b={b}>
        <div className="@container flex h-[40rem] min-w-0 flex-col">
          <Suspense fallback={<Skeleton />}>
            <LazyReviewDesk q={q} setQ={setQ} keys={false} readOf={readOf} />
          </Suspense>
        </div>
      </OnBoard>
    </State>
  )
}

function DeskDemo({ fixture }: { fixture: Fixture }) {
  return (
    <PanelContext.Provider value={false}>
      <div className="flex min-w-0 flex-col gap-3">
        <DeskOn
          name="the views, a pick ready to post with its findings and its feed"
          b={kitLeaderBoard(fixture)}
          fixture={fixture}
          picked
        />
        <DeskOn
          name="nothing picked: Post is off; the pick takes no comment"
          b={kitPickBoard(fixture)}
          fixture={fixture}
          picked={false}
        />
        <DeskOn
          name="a review step runs: Chat is off, its reason under the buttons"
          b={kitReviewChatBoard(fixture, 'step')}
          fixture={fixture}
          picked
        />
      </div>
    </PanelContext.Provider>
  )
}

// The tasks and reviews leaders' blocks on the fixture board, shaped by the fixture.
export function reviewsDemo(name: string, fixture: Fixture): ReactNode {
  const node = demo(name, fixture)
  return node && <OnBoard b={kitLeaderBoard(fixture)}>{node}</OnBoard>
}

function demo(name: string, fixture: Fixture): ReactNode {
  switch (name) {
    case 'Tasks Your move':
      return <TasksYourMove />
    case 'DesignBox':
      return <Design fixture={fixture} />
    case 'RolloutAsk': {
      const r = fixture === 'long' ? { ...ASK, service: LONG_SERVICE, ref: LONG_REF } : ASK
      return (
        <div className="flex max-w-[430px] flex-col gap-3">
          <Frame>
            <RolloutAsk r={r} />
          </Frame>
          <Caption>All picked.</Caption>
          <Frame>
            <RolloutAsk r={{ ...r, pick: r.offer }} />
          </Frame>
          <Caption>None picked: Run is inert.</Caption>
          <Frame>
            <RolloutAsk r={{ ...r, pick: [] }} />
          </Frame>
          <Caption>A long service and ref.</Caption>
          <Frame>
            <RolloutAsk r={{ ...r, service: LONG_SERVICE, ref: LONG_REF }} />
          </Frame>
          <Caption>On a part card, boxed.</Caption>
          <div className="bg-t-soft ring-t t-you min-w-0 rounded-xl px-3 py-2.5">
            <RolloutAsk r={r} />
          </div>
        </div>
      )
    }
    case 'Rules':
      return (
        <div className="max-w-[640px]">
          <Rules />
        </div>
      )
    case 'RuleLine': {
      const rules = kitRules(fixture)
      return (
        <div className="card flex max-w-[640px] flex-col overflow-hidden">
          {rules.length ? rules.map(r => <RuleLine key={r.id} r={r} />) : <Caption>no rule</Caption>}
        </div>
      )
    }
    case 'Rule form':
      return (
        <div className="card max-w-[640px] overflow-hidden">
          <AddRule />
        </div>
      )
    case 'ReviewLine': {
      const closed = kitReviews(fixture).filter(c => c.column === ColVerdict)
      return (
        <div className="card max-w-[640px] px-3 py-1">
          {closed.length ? (
            <ul className="flex flex-col">
              {closed.map(c => (
                <ReviewLine key={c.id} c={c} />
              ))}
            </ul>
          ) : (
            <Caption>no closed review</Caption>
          )}
        </div>
      )
    }
    case 'Findings': {
      const findings = kitFindings(fixture)
      return (
        <div className="flex max-w-[640px] flex-col gap-3">
          <State name="at your pick">
            <Findings id="520" findings={findings} mr={MR} sha="abc1234" pick reload={noop} />
          </State>
          <State name="read only">
            <Findings id="520" findings={findings} mr={MR} sha="abc1234" pick={false} reload={noop} />
          </State>
        </div>
      )
    }
    case 'ReviewDesk':
      return <DeskDemo fixture={fixture} />
    case 'ReviewDiff':
      return (
        <div className="flex max-w-[640px] flex-col gap-3">
          <State name="on the review’s page, folded">
            <ReviewDiff id={12} rev="abc1234def5678" />
          </State>
          <State name="on the desk, cut at the size limit">
            <ReviewDiff bare id={12} rev="abc1234def5678" />
          </State>
          <State name="on the desk, one that cannot be read">
            <ReviewDiff bare id={8} rev="abc1234def5678" />
          </State>
        </div>
      )
    case 'ReviewPage': {
      const id = String(kitReviews(fixture)[0]?.id ?? 520)
      const detail = fixture === 'loading' ? undefined : kitReviewDetail(fixture)
      const banter = (rid: string) => cardBanter(kitReviews(fixture).find(c => String(c.id) === rid))
      const fixed = detail && { ...detail, banter: banter(id) }
      if (!fixed || fixture === 'empty')
        return (
          <div className="max-w-[640px]">
            <ReviewPage id={id} fixed={fixed} />
          </div>
        )
      return (
        <div className="flex max-w-[640px] flex-col gap-6">
          <State name="the head: the run toggle open at the right, the links line under the stage track">
            <ReviewPage
              id={String(kitReviews(fixture).find(c => c.column === ColReviewing)?.id ?? id)}
              fixed={{
                ...fixed,
                shown: true,
                banter: banter(String(kitReviews(fixture).find(c => c.column === ColReviewing)?.id ?? id)),
              }}
            />
          </State>
          <State name="no chat; the pick: What to look at again, Review again and Post nothing">
            <ReviewPage id={id} fixed={fixed} />
          </State>
          <State name="the pick without Again: Post nothing alone">
            <OnBoard b={kitPickBoard(fixture)}>
              <ReviewPage id={id} fixed={fixed} />
            </OnBoard>
          </State>
          <State name="chat open: Go to chat, Close chat">
            <OnBoard b={kitReviewChatBoard(fixture, 'chat')}>
              <ReviewPage id={id} fixed={fixed} />
            </OnBoard>
          </State>
          <State name="Close chat armed">
            <OnBoard b={kitReviewChatBoard(fixture, 'chat')}>
              <ReviewPage id={id} fixed={{ ...fixed, armClose: true }} />
            </OnBoard>
          </State>
          <State name="a review step runs: Chat inert">
            <OnBoard b={kitReviewChatBoard(fixture, 'step')}>
              <ReviewPage id={id} fixed={fixed} />
            </OnBoard>
          </State>
          <State name="stored decision: the hero in the panel">
            <OnBoard b={kitDecidedBoard(fixture)}>
              <PanelContext.Provider value>
                <ReviewPage id={id} fixed={fixed} />
              </PanelContext.Provider>
            </OnBoard>
          </State>
          <State name="stored decision: the line under the head, wide">
            <OnBoard b={kitDecidedBoard(fixture)}>
              <PanelContext.Provider value={false}>
                <ReviewPage id={id} fixed={fixed} />
              </PanelContext.Provider>
            </OnBoard>
          </State>
        </div>
      )
    }
    default:
      return null
  }
}
