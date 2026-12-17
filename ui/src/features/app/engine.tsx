import clsx from 'clsx'
import { Cog } from 'lucide-react'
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
  NavRow,
  OpenLink,
  Section,
  useFeaturesMode,
  Widget,
  type CardMode,
} from '../../sdk'
import { RuntimeSection } from './runtime'

import type { Board, Tone } from '../../sdk'

type Named = { key: string; text: string; to: string; title?: string }

function asleepTitle(b: Board, name: string): string {
  const u = b.power?.units.find(x => x.name === name)
  return u?.by ? 'power stopped by ' + u.by + (u.at ? ' · ' + ageOf(u.at) : '') : 'asleep · wakes on need'
}

function problemGroups(b: Board): [string, Named[], Tone][] {
  const groups: [string, Named[], Tone][] = [
    [
      'asleep',
      (b.features ?? [])
        .filter(f => f.asleep)
        .map(f => ({ key: f.name, text: f.name, to: featureHref(f.name), title: asleepTitle(b, f.name) })),
      'idle',
    ],
    [
      'turned off',
      (b.features ?? [])
        .filter(f => f.off_by)
        .map(f => ({ key: f.name, text: f.name, to: featureHref(f.name), title: 'you turned off ' + f.off_by })),
      'idle',
    ],
    [
      'off',
      (b.features ?? [])
        .filter(f => (!f.live || !f.ready) && !f.asleep && !f.off_by)
        .map(f => ({ key: f.name, text: f.name, to: featureHref(f.name) })),
      'fail',
    ],
    [
      'down',
      (b.checks ?? [])
        .filter(c => c.state === 'down' && !c.resting)
        .map(c => ({
          key: c.name,
          text: c.name,
          to: featureHref(c.features?.[0] || 'app') + '#' + checkAnchor(c.name),
        })),
      'fail',
    ],
    [
      'failing',
      [...b.jobs, ...(b.other_jobs ?? [])]
        .filter(jobDown)
        .map(j => ({ key: j.name, text: j.label, to: featureHref(j.feature || 'app') })),
      'fail',
    ],
  ]
  return groups.filter(([, list]) => list.length > 0)
}

// What is asleep, off, down or failing, each name linking to its feature; what has no feature goes to app.
function EngineProblems({ b }: { b: Board }): ReactNode {
  return problemGroups(b).map(([word, list, tone]) => (
    <div key={word} className={clsx('text-[12px] text-[var(--t)]', tone === 'fail' ? 't-fail' : 't-idle')}>
      {list.length + ' ' + word + ': '}
      {list.map((x, i) => (
        <Fragment key={x.key}>
          {i > 0 && ', '}
          <a href={x.to} title={x.title} className="hover:underline">
            {x.text}
          </a>
        </Fragment>
      ))}
    </div>
  ))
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

// The paired panel's row of Engine: the count, the block itself opens in the wide tab.
export function EngineNav({ b }: { b: Board }): ReactNode {
  return (
    <NavRow
      to={ENGINE_ROUTE}
      icon={Cog}
      label="Engine"
      note={b.features?.length ? <EngineCount b={b} /> : 'no features'}
      block
    />
  )
}

// The problems, else one line saying there are none, then the feature picks.
function EngineBrief({ b }: { b: Board }): ReactNode {
  return (
    <>
      <div data-status className="px-3 py-2">
        {problemGroups(b).length ? (
          <EngineProblems b={b} />
        ) : (
          <div className="text-[12px] text-mute">All features ready</div>
        )}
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
