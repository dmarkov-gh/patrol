import { Fragment, type ReactNode } from 'react'

import {
  ageOf,
  checkAnchor,
  ENGINE_ID,
  ENGINE_ROUTE,
  featureHref,
  FeaturePicks,
  FeaturesView,
  jobDown,
  OpenLink,
  Section,
  useFeaturesMode,
  Widget,
  type CardMode,
} from '../../sdk'
import { RuntimeSection } from './runtime'

import type { Board, FeatureRow } from '../../sdk'

export const ALL_READY = 'All features ready'

// `kind` says what `key` names, `feature` the feature that shows it.
type Named = {
  key: string
  kind: 'feature' | 'check' | 'job'
  feature: string
  text: string
  to: string
}

export function asleepTitle(b: Board, name: string): string {
  const u = b.power?.units.find(x => x.name === name)
  return u?.by ? 'power stopped by ' + u.by + (u.at ? ' · ' + ageOf(u.at) : '') : 'asleep · wakes on need'
}

const named = (f: FeatureRow): Named => ({
  key: f.name,
  kind: 'feature',
  feature: f.name,
  text: f.name,
  to: featureHref(f.name),
})

// Asleep and turned-off features, and their failing jobs, are no problem.
export function problemGroups(b: Board): [string, Named[]][] {
  const quiet = new Set((b.features ?? []).filter(f => f.asleep || f.off_by).map(f => f.name))
  const groups: [string, Named[]][] = [
    ['off', (b.features ?? []).filter(f => (!f.live || !f.ready) && !quiet.has(f.name)).map(named)],
    [
      'down',
      (b.checks ?? [])
        .filter(c => c.state === 'down' && !c.resting)
        .map((c): Named => {
          const feature = c.features?.[0] || 'app'
          const to = featureHref(feature) + '#' + checkAnchor(c.name)
          return { key: c.name, kind: 'check', feature, text: c.name, to }
        }),
    ],
    [
      'failing',
      [...b.jobs, ...(b.other_jobs ?? [])]
        .filter(j => jobDown(j) && !quiet.has(j.feature || 'app'))
        .map((j): Named => {
          const feature = j.feature || 'app'
          return { key: j.name, kind: 'job', feature, text: j.label, to: featureHref(feature) }
        }),
    ],
  ]
  return groups.filter(([, list]) => list.length > 0)
}

// What is off, down or failing, each name linking to its feature; what has no feature goes to app.
function EngineProblems({ b }: { b: Board }): ReactNode {
  return (
    <div className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 text-12">
      {problemGroups(b).map(([word, list]) => (
        <div key={word} className="t-fail contents">
          <span className="tone">{list.length + ' ' + word}</span>
          <span className="break-words text-mute">
            {list.map((x, i) => (
              <Fragment key={x.key}>
                {i > 0 && ' · '}
                <a href={x.to} className="hover:underline">
                  {x.text}
                </a>
              </Fragment>
            ))}
          </span>
        </div>
      ))}
    </div>
  )
}

// The header count: the features, then in red how many are not live / live but not ready; asleep and turned-off ones count nowhere.
function EngineCount({ b }: { b: Board }): ReactNode {
  const fs = b.features ?? []
  const notLive = fs.filter(f => !f.live && !f.asleep && !f.off_by).length
  const notReady = fs.filter(f => f.live && !f.ready && !f.asleep && !f.off_by).length
  return (
    <>
      {fs.length}
      {(notLive > 0 || notReady > 0) && (
        <>
          {' · '}
          <span className="t-fail tone" title={notLive + ' not live / ' + notReady + ' not ready'}>
            {notLive + '/' + notReady}
          </span>
        </>
      )}
    </>
  )
}

// The problems, else one line saying there are none, then the feature picks.
function EngineBrief({ b }: { b: Board }): ReactNode {
  return (
    <>
      <div data-status className="px-3 py-2">
        {problemGroups(b).length ? <EngineProblems b={b} /> : <div className="text-12 text-mute">{ALL_READY}</div>}
      </div>
      <FeaturePicks b={b} />
    </>
  )
}

// Wide Engine: the status and the picks; in full mode every feature as cards or as the scheme, with a search.
export function EngineWidget({
  b,
  mode = 'compact',
  collapse,
}: {
  b: Board
  mode?: CardMode
  collapse?: string[]
}): ReactNode {
  const { view, toggle } = useFeaturesMode()
  const full = mode === 'full'
  return (
    <Widget
      id={ENGINE_ID}
      title="Engine"
      count={b.features?.length ? <EngineCount b={b} /> : undefined}
      right={full && toggle}
      span={8}
      mode={mode}
      open={ENGINE_ROUTE}
      expand
      collapse={collapse}
      tall
    >
      <div className="min-h-0 flex-1 overflow-y-auto">
        {full ? <FeaturesView b={b} view={view} /> : <EngineBrief b={b} />}
      </div>
    </Widget>
  )
}

// How patrol runs: the header counts the features, the body names what is off and finds a feature.
export function Engine({ b, id = ENGINE_ID, fixed }: { b: Board; id?: string; fixed?: boolean }): ReactNode {
  return (
    <>
      <Section
        id={id}
        title="Engine"
        count={b.features?.length ? <EngineCount b={b} /> : undefined}
        right={<OpenLink to={ENGINE_ROUTE} label="Engine" expand />}
        fixed={fixed}
      >
        <EngineBrief b={b} />
      </Section>
      <RuntimeSection />
    </>
  )
}
