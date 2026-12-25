import { type ReactNode } from 'react'

import { members } from '../../lib/roster'
import { PanelContext } from '../../lib/route'
import { FeatureCrew } from '../patrol/feature'
import { CrittersGallery, Team, TeamMembers } from '../team'
import { Face } from '../member-face'
import { MemberPage } from '../team-member'
import { type Fixture } from '../../features/page'
import { Columns, type Column, type ColumnRow } from '../../ui/columns'
import { OnBoard, State } from './leaders'
import { DIRECTORY, ENGINE_BOARD, FEATURE_ENDED, memberBoard, patrolBoard } from './page-fixtures'

const LONG_NAME = 'reconciliation-worker-for-the-lesson-sandbox'

const Page = ({ children }: { children: ReactNode }) => (
  <div className="flex max-w-[640px] min-w-0 flex-col">{children}</div>
)

// Team and MemberPage read the roster the live board sets: a role in it, then one it lacks.
function Pages({ draw }: { draw: (role?: string) => ReactNode }) {
  const role = members()[0]?.role
  return (
    <>
      <State name={role ? 'the first role of the roster: ' + role : 'the roster is empty'}>
        <Page>{draw(role)}</Page>
      </State>
      <State name="a role the roster lacks">
        <Page>{draw('nobody')}</Page>
      </State>
    </>
  )
}

const SCENES = ['idle', 'away', 'off'] as const

// The roster's first role idle, away and off, each on its own board, in the 430px column.
function DeckScenes({ fixture }: { fixture: Fixture }) {
  const role = members()[0]?.role
  if (!role) return null
  return SCENES.map(scene => (
    <State key={scene} name={`${role} · ${scene}, a deck`}>
      <OnBoard b={memberBoard(fixture, role, scene)}>
        <PanelContext.Provider value>
          <div className="flex max-w-[430px] min-w-0 flex-col">
            <MemberPage role={role} />
          </div>
        </PanelContext.Provider>
      </OnBoard>
    </State>
  ))
}

const RUNS: [number, string][] = [
  [0, 'asleep'],
  [1, 'at work'],
  [3, 'three runs'],
]

const HERE = location.hash
const rowsOf = (titles: string[]): ColumnRow[] =>
  titles.map(title => ({
    key: title,
    title,
    href: HERE,
    line: <span className="flex h-7 items-center truncate px-3">{title}</span>,
  }))

const pathOf = (long: boolean): Column[] => [
  {
    id: 'pond',
    name: 'pond',
    title: 'Pond',
    href: '#pond',
    rows: rowsOf([long ? LONG_NAME : 'heron', 'newt', 'frog']),
  },
  {
    id: 'heron',
    name: 'heron',
    title: long ? LONG_NAME : 'Heron',
    href: '#heron',
    rem: 24,
    rows: rowsOf(['Notes', 'Nests']),
  },
  { id: 'notes', name: 'notes', title: 'Notes', href: '#notes', rem: 18, rows: rowsOf(['spring.md', 'autumn.md']) },
  {
    id: 'text',
    name: 'spring.md',
    title: 'spring.md',
    href: '#text',
    body: <p className="px-3 py-3 font-sans">The heron came back to the pond in the first week of spring.</p>,
  },
]

const PATHS: [name: string, columns: number, at: number, focusOn?: string][] = [
  ['the first list and what its row opens', 2, 0],
  ['two spines and a list', 3, 1],
  ['a content', 4, 3],
  ['what the spine under the pointer closes', 4, 3, 'Pond'],
]

const PathScenes = ({ long }: { long: boolean }) =>
  PATHS.map(([name, n, at, focusOn]) => (
    <State key={name} name={name}>
      <div className="flex h-80 min-w-0 flex-col">
        <Columns
          columns={pathOf(long).slice(0, n)}
          at={at}
          home={{ label: 'home', href: HERE }}
          picks={{}}
          onPick={() => {}}
          onGo={() => {}}
          keys={false}
          focusOn={focusOn}
        />
      </div>
    </State>
  ))

// The Critters page, a member's and a feature's crew on the fixture board, shaped by the fixture.
export function teamDemo(name: string, fixture: Fixture): ReactNode {
  const node = demo(name, fixture)
  return node === undefined ? undefined : <OnBoard b={patrolBoard(fixture)}>{node}</OnBoard>
}

function demo(name: string, fixture: Fixture): ReactNode {
  switch (name) {
    case 'Critters':
      return (
        <>
          <State name="the list">
            <Page>
              <TeamMembers />
            </Page>
          </State>
          <State name="the gallery">
            <Page>
              <CrittersGallery members={members()} />
            </Page>
          </State>
          <Pages draw={role => (role ? <Team role={role} /> : <TeamMembers />)} />
        </>
      )
    case 'Columns':
      return <PathScenes long={fixture === 'long'} />
    case 'FeatureCrew': {
      const f = ENGINE_BOARD.features?.find(x => x.name === 'issues')
      return (
        f && (
          <OnBoard b={ENGINE_BOARD}>
            <State name="a lead, an expert and agents">
              <Page>
                <FeatureCrew f={f} b={ENGINE_BOARD} ended={FEATURE_ENDED} />
              </Page>
            </State>
          </OnBoard>
        )
      )
    }
    case 'MemberPage':
      return (
        <>
          <Pages draw={role => <MemberPage role={role ?? 'nobody'} />} />
          <DeckScenes fixture={fixture} />
        </>
      )
    case 'Face': {
      const long = fixture === 'long'
      return (
        <div className="flex flex-wrap items-end gap-5">
          {DIRECTORY.slice(0, 3).flatMap(m =>
            RUNS.map(([runs, word]) => (
              <State key={m.role + runs} name={`${m.role} · ${word}`}>
                <Face m={long ? { ...m, name: undefined, many: [LONG_NAME] } : m} runs={runs} size={26} />
              </State>
            )),
          )}
        </div>
      )
    }
  }
  return undefined
}
