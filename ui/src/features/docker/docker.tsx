import type { ReactNode } from 'react'

import {
  Activity,
  Box,
  Coffee,
  Cpu,
  Eye,
  HardDrive,
  Layers,
  Network,
  Power,
  Square,
  type LucideIcon,
} from 'lucide-react'
import { Fragment } from 'react'

import {
  Age,
  ageOf,
  Cmd,
  Dot,
  featureHref,
  LINES,
  Meta,
  PatrolRow,
  plural,
  Reason,
  spanText,
  Spark,
  Spot,
  TaskKey,
  ToneText,
  Until,
  useSpotRoom,
  Widget,
  WRow,
} from '../../sdk'
import { DevkubeLine, DevkubeWideRow } from '../../sdk/patrol'

import type {
  AwakeHolder,
  AwakeView,
  Board,
  ContainerRow,
  DiskRow,
  DockerUsageView,
  NamespaceRow,
  PowerUnit,
  Tone,
} from '../../sdk'

const DOCKER = 'docker'
const KIND = 'kind'
const TASK = /^[A-Z][A-Z0-9]*-\d+$/
const DEVKUBE_NEED = 'devkube '
const POWER = 'power'
const NOT_SET: Record<string, string> = {
  docker: 'docker.start and docker.stop are empty',
  kind: 'kind.power start and stop are empty',
}
const SET_IN: Record<string, string> = {
  docker: 'docker.start and docker.stop',
  kind: 'kind.power start and stop',
}
const ICON: Record<string, LucideIcon> = { docker: Box, kind: Network }
const STATE_TONE: Record<string, Tone | undefined> = { up: 'work', starting: 'work', stopping: 'work', partial: 'work' }
const STATE_TEXT: Record<string, string> = { up: 'awake', starting: 'waking', none: 'no cluster' }
const ICON_CLASS: Record<string, string> = { idle: 'text-faint', work: 'text-accent', fail: 'text-fail' }
export const CHILDREN = 'ml-4 pl-3 border-l border-line *:pl-0!'
const DOCKER_DOWN = 'docker is down'
const CLUSTER_DOWN = 'cluster down'
const MONO = 'font-mono'
const DEC = ['B', 'kB', 'MB', 'GB', 'TB']
const BIN = ['B', 'KiB', 'MiB', 'GiB', 'TiB']

// Disk sizes are decimal as `docker system df` counts them.
function decimal(n: number): string {
  let v = Math.abs(n)
  let i = 0
  while (v >= 1000 && i < DEC.length - 1) {
    v /= 1000
    i++
  }
  return (i ? v.toFixed(1) : String(Math.round(v))) + ' ' + DEC[i]
}

// Memory is binary as `docker stats` counts it.
function binary(n: number): string {
  let v = Math.abs(n)
  let i = 0
  while (v >= 1024 && i < BIN.length - 1) {
    v /= 1024
    i++
  }
  return (i >= 3 ? v.toFixed(1) : String(Math.round(v))) + ' ' + BIN[i]
}

const percent = (n: number) => n.toFixed(1) + '%'
const podText = (ns: NamespaceRow) => plural(ns.pods, 'pod') + (ns.not_ready > 0 ? ` · ${ns.not_ready} not ready` : '')

// A namespace's pods and the ones not ready, one Meta item each.
const podItems = (ns: NamespaceRow): ReactNode[] => [
  plural(ns.pods, 'pod'),
  ns.not_ready > 0 && (
    <ToneText key="nr" tone="fail">
      {ns.not_ready} not ready
    </ToneText>
  ),
]
const typeName = (t: string) => t.charAt(0).toUpperCase() + t.slice(1).toLowerCase()

// What the unit rows read of the board.
type Units = Pick<Board, 'power' | 'jobs' | 'docker_usage' | 'features'>

const unitOf = (b: Units, name: string) => b.power?.units.find(u => u.name === name)

const featureOf = (b: Units, name: string) => b.features?.find(f => f.name === name)

const managedUnits = (b: Units) => (b.power?.units ?? []).filter(u => u.managed)

const nowSec = () => Date.now() / 1000

// A unit's state: its move under way, else its feature's: asleep, or ready as up. A cluster that is not ready is none,
// partial or down by its nodes, and down while the docker feature is not ready.
function stateOf(b: Units, u?: PowerUnit): string {
  if (!u?.managed) return ''
  if (u.moving) return u.moving
  if (featureOf(b, u.name)?.asleep) return 'asleep'
  if (featureOf(b, u.name)?.ready) return 'up'
  if (u.name !== KIND || !featureOf(b, DOCKER)?.ready) return 'down'
  if (!u.nodes) return 'none'
  return (u.nodes_up ?? 0) > 0 && (u.nodes_up ?? 0) < u.nodes ? 'partial' : 'down'
}

const moving = (u?: PowerUnit) => !!u?.moving

const running = (b: Units, u?: PowerUnit) => ['up', 'partial'].includes(stateOf(b, u))

const failed = (u?: PowerUnit) => !!u?.error && !moving(u)

// kind-<cluster> once the cluster is known.
const nameOf = (u: PowerUnit) => (u.name === KIND && u.cluster ? `${KIND}-${u.cluster}` : u.name)

// One fact of a unit's line: its plain text for the tip, its node for the row.
type Fact = { text: string; node: ReactNode }

const plain = (text: string): Fact => ({ text, node: text })

function joined(parts: Fact[]): Fact {
  return {
    text: parts.map(p => p.text).join(', '),
    node: parts.map((p, n) => (
      <Fragment key={n}>
        {n > 0 && ', '}
        {p.node}
      </Fragment>
    )),
  }
}

const named = (n: string): Fact => (TASK.test(n) ? { text: n, node: <TaskKey k={n} /> } : plain(n))

// Docker's and the kind cluster's needs: a task key links, the devkubes of the cluster count.
function neededBy(list: string[], kind: boolean): Fact {
  const envs = kind ? list.filter(n => n.startsWith(DEVKUBE_NEED)) : []
  const parts = list.filter(n => !envs.includes(n)).map(named)
  if (envs.length) parts.push(plain(`${envs.length} devkube${envs.length > 1 ? 's' : ''}`))
  const all = joined(parts)
  return { text: 'needed by ' + all.text, node: <>needed by {all.node}</> }
}

function forNeeds(list: string[]): Fact {
  const all = joined(list.map(n => named(n.startsWith(DEVKUBE_NEED) ? n.slice(DEVKUBE_NEED.length) : n)))
  return { text: 'for ' + all.text, node: <>for {all.node}</> }
}

const untilFact = (lead: string, epoch: number): Fact => ({
  text: lead + spanText(epoch - nowSec()),
  node: (
    <span>
      {lead}
      <Until epoch={epoch} />
    </span>
  ),
})

const ageFact = (epoch: number): Fact => ({ text: ageOf(epoch), node: <Age epoch={epoch} /> })

// The unit's state, a down one naming the feature holding it when that is not its own check.
function stateFact(b: Units, u: PowerUnit): Fact {
  if (failed(u)) {
    const text = u.verb ? u.verb + ' failed' : 'failed'
    return { text, node: <ToneText tone="fail">{text}</ToneText> }
  }
  const state = stateOf(b, u)
  const holder = state === 'down' ? featureOf(b, u.name)?.holder : undefined
  const text = (STATE_TEXT[state] ?? state) + (holder && holder !== u.name ? ' · ' + holder : '')
  return { text, node: <ToneText tone={STATE_TONE[state]}>{text}</ToneText> }
}

// The containers docker holds; a wide row without a usage reading has the count in its right slot.
function containerFacts(b: Units, u: PowerUnit, needed: boolean, wide: boolean, usage?: DockerUsageView): Fact[] {
  const up = running(b, u)
  if (usage?.up && !usage.error) {
    const stopped = plain(`${usage.stopped} stopped`)
    if (needed) return [plain(`${usage.running} running`), stopped]
    const first = up && usage.running ? `kept by ${plural(usage.running, 'container')}` : `${usage.running} running`
    return [plain(first), stopped]
  }
  if (u.containers && needed && !wide) return [plain(plural(u.containers, 'container'))]
  if (u.containers && !needed && up) return [plain('kept by ' + plural(u.containers, 'container'))]
  return []
}

// The kind cluster's non-system namespaces: their count, or why there is none.
function namespaceFacts(b: Units): Fact[] {
  const ns = b.docker_usage?.namespaces
  if (ns?.state === 'up' && !ns.error) return [plain(plural(ns.rows?.length ?? 0, 'namespace'))]
  if (ns?.state === 'down') return [plain(`namespaces: ${CLUSTER_DOWN}`)]
  return []
}

// What a managed unit reads, needs and costs, one fact per item; `waits` is a cluster held by docker.
function facts(b: Units, u: PowerUnit, on: boolean, waits: boolean, wide: boolean): Fact[] {
  const needs = u.needs ?? []
  const state = stateOf(b, u)
  const items = [stateFact(b, u)]
  if (state === 'none') return [...items, plain('no node with its label')]
  if (moving(u)) {
    if (state === 'starting' && needs.length) items.push(forNeeds(needs))
    if (state === 'stopping' && on && u.idle)
      items.push(plain(`no ${u.name === KIND ? 'devkube' : 'need'} for ${spanText(u.idle)}`))
    if (u.moved_at) items.push(ageFact(u.moved_at))
    return items
  }
  if (failed(u) && on && u.retry_at) items.push(untilFact('retry in ', u.retry_at))
  if (waits) {
    if (needs.length) items.push(forNeeds(needs))
  } else {
    if (state === 'partial' && u.nodes) items.push(plain(`${u.nodes_up ?? 0} of ${u.nodes} nodes running`))
    items.push(needs.length ? neededBy(needs, u.name === KIND) : plain('no need'))
  }
  if (on && u.stop_at) items.push(untilFact('stops in ', u.stop_at))
  if (u.name === DOCKER) items.push(...containerFacts(b, u, needs.length > 0, wide, b.docker_usage))
  if (u.name === KIND && !waits) items.push(...namespaceFacts(b))
  return items
}

// A switch unit reads on or off, with who turned it and when.
function switchFacts(u: PowerUnit): Fact[] {
  const state = failed(u) ? 'stopped' : leaderState(u.on)
  const tone = switchTone(u)
  const head: Fact = { text: state, node: <ToneText tone={tone === 'idle' ? undefined : tone}>{state}</ToneText> }
  return [head, ...(u.by ? [plain(u.by)] : []), ...(u.at ? [ageFact(u.at)] : [])]
}

const leaderState = (on: boolean) => (on ? 'on' : 'off')

// A switch unit works while on, fails once the endpoint refused it, and idles while off.
function switchTone(u: PowerUnit): Tone {
  if (failed(u)) return 'fail'
  return u.on ? 'work' : 'idle'
}

function unitFacts(b: Units, name: string, wide = false): Fact[] {
  const u = unitOf(b, name)
  const every = b.jobs.find(j => j.name === POWER)?.every
  if (!b.power || !u) return [plain('no reading yet'), ...(every ? [plain(`job runs every ${every}`)] : [])]
  if (u.switch) return switchFacts(u)
  if (!u.managed) return [plain('not configured'), plain(NOT_SET[name] ?? name + ' power is not configured')]
  const docker = unitOf(b, DOCKER)
  const waits = name === KIND && u.on && stateOf(b, u) === 'down' && !!docker?.managed && stateOf(b, docker) !== 'up'
  return facts(b, u, u.on, waits, wide)
}

// A unit's tone: running or moving works, a failure fails, everything else, and what is not read, idles.
function lookOf(b: Units, u?: PowerUnit): Tone {
  if (u?.switch) return switchTone(u)
  if (!u?.managed) return 'idle'
  if (failed(u)) return 'fail'
  return running(b, u) || moving(u) ? 'work' : 'idle'
}

function stateTitle(b: Units, u?: PowerUnit) {
  if (!u) return 'no reading yet'
  if (!u.managed) return 'not configured'
  const state = stateOf(b, u)
  return failed(u) ? 'failed' : (STATE_TEXT[state] ?? state)
}

// A start or a stop, by what the unit reads; never while its auto is on, never for a cluster with no node.
function UnitButton({ b, name }: { b: Units; name: string }) {
  const u = unitOf(b, name)
  const state = stateOf(b, u)
  if (!u?.managed || u.on || state === 'none') return null
  if (running(b, u) || state === 'stopping') {
    const kind = unitOf(b, KIND)
    let confirm = `Stop ${nameOf(u)}? Held devkubes lose their cluster.`
    if (u.name === DOCKER) {
      const first = kind?.managed && running(b, kind) ? `, and ${nameOf(kind)} stops first` : ''
      confirm = `Stop docker? Its running containers stop with it${first}.`
    }
    return (
      <Cmd
        cmd={POWER}
        args={{ action: 'stop', feature: u.name }}
        icon={<Square className="size-3 fill-current" />}
        title={'Stop ' + u.name}
        confirm={confirm}
        busy={state === 'stopping'}
        className="justify-center"
      />
    )
  }
  return (
    <Cmd
      cmd={POWER}
      args={{ action: 'start', feature: u.name }}
      icon={<Power className="size-3.5" />}
      title={'Start ' + u.name}
      busy={state === 'starting'}
      className="justify-center"
    />
  )
}

// A unit's auto keeps it as the work needs it; lit while on, inert with the unit not managed.
export function AutoToggle({ b, name = DOCKER }: { b: Units; name?: string }) {
  const u = unitOf(b, name)
  const on = !!u?.on
  const managed = !!u?.managed
  const live = managed || !!u?.switch
  let title = b.power ? `Set ${SET_IN[name] ?? name} in config.yml` : 'No reading yet'
  if (u?.switch)
    title = on
      ? `${name} is on: patrol reads it with the profiles' tokens · click to turn off`
      : `${name} is off: nothing reads the tokens · click to turn on`
  else if (managed)
    title = on
      ? `Auto is on: patrol starts ${name} when something needs it and stops it when idle · click to turn off`
      : `Auto is off: start and stop ${name} here by hand · click to turn on`
  return (
    <Cmd
      cmd={POWER}
      args={{ action: on ? 'off' : 'on', feature: name }}
      icon={<Eye className="size-3.5" />}
      label={u?.switch ? 'switch' : 'auto'}
      tone={on ? 'accent' : undefined}
      outline={on}
      inert={!live}
      title={title}
    />
  )
}

function upCount(b: Units): string | undefined {
  const managed = managedUnits(b)
  if (!managed.length) return undefined
  return `${managed.filter(u => stateOf(b, u) === 'up').length} awake`
}

// Why the last read of what the unit holds failed: docker's containers, the cluster's namespaces.
function readError(b: Units, name: string): string | undefined {
  if (name === DOCKER) return b.docker_usage?.error
  return name === KIND ? b.docker_usage?.namespaces.error : undefined
}

export function UnitLine({ b, name }: { b: Units; name: string }) {
  const u = unitOf(b, name)
  const Icon = ICON[name] ?? Box
  const readFail = readError(b, name)
  return (
    <PatrolRow
      lead={<Icon className={'size-4 ' + ICON_CLASS[lookOf(b, u)]} aria-hidden />}
      title={u ? nameOf(u) : name}
      titleClass={MONO}
      right={
        <span className="inline-flex items-center gap-2">
          <AutoToggle b={b} name={name} />
          <UnitButton b={b} name={name} />
        </span>
      }
    >
      <Meta items={unitFacts(b, name).map(f => f.node)} />
      {u?.error && <Reason>{u.error}</Reason>}
      {readFail && (
        <Reason>
          {name === DOCKER ? 'containers' : 'namespaces'}: {readFail}
        </Reason>
      )}
    </PatrolRow>
  )
}

const usageFacts = (usage: DockerUsageView): ReactNode[] => [
  `CPU ${percent(usage.cpu)}`,
  `memory ${binary(usage.mem)}${usage.mem_limit ? ' of ' + binary(usage.mem_limit) : ''}`,
]

function kindNodeFacts(usage: DockerUsageView): ReactNode[] {
  if (!usage.kind_nodes) return ['kind nodes', 'none running']
  return ['kind nodes', `CPU ${percent(usage.kind_cpu)}`, binary(usage.kind_mem)]
}

type Load = { cpu: (number | undefined)[]; mem: (number | undefined)[]; text: string }

// The last hour of machine samples as CPU (the busiest cluster) and memory shares; none without samples.
function loadOf(b: Board): Load | undefined {
  const samples = b.machine?.samples ?? []
  if (!samples.length) return undefined
  const cpu = samples.map(p => (p.host ? Math.max(0, ...(p.tiers ?? []).map(t => t.active)) : undefined))
  const mem = samples.map(p => (p.host && p.ram_total ? (p.ram_used ?? 0) / p.ram_total : undefined))
  const now = (xs: (number | undefined)[]) => Math.round(100 * (xs.findLast(x => x !== undefined) ?? 0))
  return { cpu, mem, text: `cpu ${now(cpu)}% · memory ${now(mem)}%` }
}

function LoadSparks({ l }: { l: Load }) {
  const cls = 'h-4 w-12 text-accent'
  return (
    <span className="inline-flex items-center gap-2">
      <Spark points={l.cpu} max={1} label="cpu" className={cls} />
      <Spark points={l.mem} max={1} label="memory" className={cls} />
    </span>
  )
}

function LoadLine({ b }: { b: Board }) {
  const l = loadOf(b)
  if (!l) return null
  return (
    <a href={featureHref('machine')} data-load className="block hover:bg-hover">
      <PatrolRow
        lead={<Activity className="size-3.5 text-faint" aria-hidden />}
        title="Machine load"
        right={<LoadSparks l={l} />}
      >
        <Meta items={[l.text]} />
      </PatrolRow>
    </a>
  )
}

function UseLine({ b }: { b: Board }) {
  const usage = b.docker_usage
  if (!usage) return null
  const kindManaged = !!unitOf(b, KIND)?.managed
  let body: ReactNode
  if (!usage.up) body = <Meta items={[DOCKER_DOWN]} />
  else if (usage.use_error)
    body = (
      <>
        <Meta
          items={[
            <ToneText key="f" tone="fail">
              failed
            </ToneText>,
          ]}
        />
        <Reason>{usage.use_error}</Reason>
      </>
    )
  else if (usage.error) body = <Meta items={['not read']} />
  else
    body = (
      <>
        <Meta items={usageFacts(usage)} />
        {kindManaged && <Meta items={kindNodeFacts(usage)} />}
      </>
    )
  return (
    <PatrolRow lead={<Cpu className="size-4 text-faint" aria-hidden />} title="CPU and memory">
      {body}
    </PatrolRow>
  )
}

const sum = (rows: DiskRow[], key: 'size' | 'reclaimable') => rows.reduce((a, r) => a + r[key], 0)

const reclaimText = (r: DiskRow) => decimal(r.reclaimable) + (r.percent == null ? '' : ` (${r.percent}%)`)

function DiskTable({ rows }: { rows: DiskRow[] }) {
  return (
    <div className="mt-1 grid w-fit grid-cols-[auto_auto_auto_auto] gap-x-4 gap-y-0.5 text-meta text-mute tabular-nums">
      {rows.map(r => (
        <Fragment key={r.type}>
          <span>{typeName(r.type)}</span>
          <span className="text-right">{decimal(r.size)}</span>
          <span className="text-right">{reclaimText(r)}</span>
          <span className="text-right">
            {r.active}/{r.total} active
          </span>
        </Fragment>
      ))}
    </div>
  )
}

function DiskLine({ b }: { b: Board }) {
  const disk = b.docker_disk
  if (!b.docker_usage && !disk) return null
  let body: ReactNode
  if (!disk) body = <Meta items={['no reading yet']} />
  else if (!disk.up) body = <Meta items={[DOCKER_DOWN]} />
  else if (disk.error)
    body = (
      <>
        <Meta
          items={[
            <ToneText key="f" tone="fail">
              failed
            </ToneText>,
            disk.at ? (
              <span key="a">
                last read <Age epoch={disk.at} />
              </span>
            ) : null,
          ]}
        />
        <Reason>{disk.error}</Reason>
      </>
    )
  else {
    const rows = disk.rows ?? []
    body = (
      <>
        <Meta
          items={[
            `${decimal(sum(rows, 'size'))} used`,
            `${decimal(sum(rows, 'reclaimable'))} reclaimable`,
            disk.at ? <Age key="a" epoch={disk.at} /> : null,
          ]}
        />
        <DiskTable rows={rows} />
      </>
    )
  }
  return (
    <PatrolRow lead={<HardDrive className="size-4 text-faint" aria-hidden />} title="Disk">
      {body}
    </PatrolRow>
  )
}

// A running container patrol did not start: a stray one, or a node of another kind cluster; either keeps docker up.
function ForeignLine({ c }: { c: ContainerRow }) {
  return (
    <PatrolRow lead={<Box className="size-4 text-faint" aria-hidden />} title={c.name} titleClass={MONO}>
      <Meta
        items={[
          'running',
          c.cluster ? (
            <span key="c">
              node of kind cluster <span className={MONO}>{c.cluster}</span>
            </span>
          ) : (
            'not started by patrol'
          ),
          !c.cluster && (
            <span key="i" className={MONO}>
              {c.image}
            </span>
          ),
          c.since ? <Age key="a" epoch={c.since} /> : null,
        ]}
      />
    </PatrolRow>
  )
}

// A running container of a `patrol make` run.
function OwnLine({ c }: { c: ContainerRow }) {
  return (
    <PatrolRow lead={<Box className="size-4 text-faint" aria-hidden />} title={c.name} titleClass={MONO}>
      <Meta
        items={[
          'running',
          c.run ? (
            <span key="r">
              patrol make run <span className={MONO}>{c.run}</span>
            </span>
          ) : (
            'patrol make'
          ),
          <span key="i" className={MONO}>
            {c.image}
          </span>,
          c.since ? <Age key="a" epoch={c.since} /> : null,
        ]}
      />
    </PatrolRow>
  )
}

const usageRead = (b: Board) => (b.docker_usage?.up && !b.docker_usage.error ? b.docker_usage : undefined)
const foreignOf = (b: Board) => usageRead(b)?.foreign ?? []
const ownOf = (b: Board) => usageRead(b)?.own ?? []

// The namespaces by name, while the cluster reads up.
function namespaceMap(b: Board): Map<string, NamespaceRow> {
  const ns = b.docker_usage?.namespaces
  return new Map(ns?.state === 'up' && !ns.error ? (ns.rows ?? []).map(r => [r.name, r]) : [])
}

// Namespaces that are no devkube.
function strays(b: Board): NamespaceRow[] {
  const held = new Set((b.devkubes ?? []).map(r => r.namespace))
  return [...namespaceMap(b).values()].filter(n => !held.has(n.name))
}

function NamespaceLine({ ns }: { ns: NamespaceRow }) {
  return (
    <PatrolRow lead={<Layers className="size-4 text-faint" aria-hidden />} title={ns.name} titleClass={MONO}>
      <Meta items={['namespace', ...podItems(ns)]} />
    </PatrolRow>
  )
}

// A feature's power row. Under docker go its CPU and memory, its disk and the containers patrol did not start;
// under the cluster each devkube and the other namespaces, whatever they read.
export function PowerPanel({ b, name }: { b: Board; name: string }) {
  const known = namespaceMap(b)
  const hasDocker = !!b.docker_usage || !!b.docker_disk
  const foreign = foreignOf(b)
  const stray = strays(b)
  return (
    <>
      <UnitLine b={b} name={name} />
      {name === DOCKER && <LoadLine b={b} />}
      {name === DOCKER && hasDocker && (
        <div className={CHILDREN}>
          <UseLine b={b} />
          <DiskLine b={b} />
          {ownOf(b).map(c => (
            <OwnLine key={c.name} c={c} />
          ))}
          {foreign.map(c => (
            <ForeignLine key={c.name} c={c} />
          ))}
        </div>
      )}
      {name === KIND && (!!b.devkubes?.length || !!stray.length) && (
        <div className={CHILDREN}>
          {(b.devkubes ?? []).map(r => {
            const ns = known.get(r.namespace)
            return <DevkubeLine key={r.context + '/' + r.namespace} r={r} extra={ns ? podItems(ns) : []} />
          })}
          {stray.map(n => (
            <NamespaceLine key={n.name} ns={n} />
          ))}
        </div>
      )}
    </>
  )
}

// The managed units in motion: one moving, one waiting to retry, one patrol stops on idle.
export function powerLive(b: Board): PowerUnit[] {
  return managedUnits(b).filter(u => moving(u) || (u.on && ((failed(u) && u.retry_at) || u.stop_at)))
}

function liveFact(u: PowerUnit): Fact | undefined {
  if (moving(u)) return u.moved_at ? ageFact(u.moved_at) : undefined
  if (failed(u) && u.retry_at) return untilFact('retry in ', u.retry_at)
  return u.stop_at ? untilFact('stops in ', u.stop_at) : undefined
}

// A line each for docker and kind in motion, leading to its feature page; the toggles stay in the Power panel.
export function PowerSpot({ b, units, wide }: { b: Board; units: PowerUnit[]; wide?: boolean }) {
  const room = useSpotRoom(16)
  return (
    <Spot icon={Power} label="Power" text={units.length > LINES ? plural(units.length, 'unit') : undefined} wide={wide}>
      <span className="flex min-w-0 flex-1 flex-col gap-1">
        {units.slice(0, room === undefined ? LINES : Math.max(1, room)).map(u => {
          const items = [stateFact(b, u), liveFact(u)].filter(f => !!f)
          return (
            <a
              key={u.name}
              href={featureHref(u.name)}
              title={[nameOf(u), ...items.map(f => f.text)].join(' · ')}
              className="min-w-0 truncate font-mono text-time hover:underline"
            >
              {nameOf(u)}
              {items.map((f, n) => (
                <Fragment key={n}>
                  {' · '}
                  {f.node}
                </Fragment>
              ))}
            </a>
          )
        })}
      </span>
    </Spot>
  )
}

function UnitWideRow({ b, name }: { b: Units; name: string }) {
  const u = unitOf(b, name)
  const items = unitFacts(b, name, true)
  const tip = items.map(f => f.text).join(' · ')
  const error = u?.error ?? readError(b, name)
  return (
    <WRow
      lead={<Dot tone={lookOf(b, u)} title={stateTitle(b, u)} />}
      refText={u ? nameOf(u) : name}
      title={items.map((f, n) => (
        <Fragment key={n}>
          {n > 0 && ' · '}
          {f.node}
        </Fragment>
      ))}
      tip={error ? tip + '\n\n' + error : tip}
      right={
        <span className="inline-flex items-center gap-2">
          {!!u?.containers && <span className="text-mute">{plural(u.containers, 'container')}</span>}
          <AutoToggle b={b} name={name} />
          <UnitButton b={b} name={name} />
        </span>
      }
    />
  )
}

function usageText(b: Board): string {
  const usage = b.docker_usage
  if (!usage) return ''
  if (!usage.up) return DOCKER_DOWN
  if (usage.use_error) return 'failed · ' + usage.use_error
  if (usage.error) return 'not read'
  const kind = unitOf(b, KIND)?.managed
    ? ` · kind nodes ${usage.kind_nodes ? percent(usage.kind_cpu) + ', ' + binary(usage.kind_mem) : 'none running'}`
    : ''
  return `${percent(usage.cpu)} · ${binary(usage.mem)}${usage.mem_limit ? ' of ' + binary(usage.mem_limit) : ''}${kind}`
}

function diskText(b: Board): string {
  const disk = b.docker_disk
  if (!disk) return 'no reading yet'
  if (!disk.up) return DOCKER_DOWN
  if (disk.error) return 'failed · ' + disk.error
  const rows = disk.rows ?? []
  return `${decimal(sum(rows, 'size'))} used · ${decimal(sum(rows, 'reclaimable'))} reclaimable`
}

export function PowerWidget({ b }: { b: Board }) {
  const load = loadOf(b)
  const known = namespaceMap(b)
  const hasDocker = !!b.docker_usage || !!b.docker_disk
  return (
    <Widget
      title="Power"
      count={upCount(b)}
      items={[
        ...awakeRows(b),
        ...(load
          ? [
              <WRow
                key="load"
                to={featureHref('machine')}
                lead={<Activity className="size-3.5 text-faint" aria-hidden />}
                refText="load"
                title={load.text}
                right={<LoadSparks l={load} />}
              />,
            ]
          : []),
        <UnitWideRow key={DOCKER} b={b} name={DOCKER} />,
        ...(hasDocker
          ? [
              <div key="use" className={CHILDREN}>
                <WRow
                  lead={<Cpu className="size-3.5 text-faint" aria-hidden />}
                  refText="cpu"
                  title={usageText(b)}
                  tip={usageText(b)}
                />
              </div>,
              <div key="disk" className={CHILDREN}>
                <WRow
                  lead={<HardDrive className="size-3.5 text-faint" aria-hidden />}
                  refText="disk"
                  title={diskText(b)}
                  tip={diskText(b)}
                />
              </div>,
            ]
          : []),
        ...ownOf(b).map(c => (
          <div key={'o-' + c.name} className={CHILDREN}>
            <WRow
              lead={<Box className="size-3.5 text-faint" aria-hidden />}
              refText={c.name}
              title={`${c.run ? `patrol make run ${c.run}` : 'patrol make'} · ${c.image}`}
              right={c.since ? <Age epoch={c.since} className="text-faint" /> : null}
            />
          </div>
        )),
        ...foreignOf(b).map(c => (
          <div key={'c-' + c.name} className={CHILDREN}>
            <WRow
              lead={<Box className="size-3.5 text-faint" aria-hidden />}
              refText={c.name}
              title={c.cluster ? `node of kind cluster ${c.cluster}` : `not started by patrol · ${c.image}`}
              right={c.since ? <Age epoch={c.since} className="text-faint" /> : null}
            />
          </div>
        )),
        <UnitWideRow key={KIND} b={b} name={KIND} />,
        ...(b.devkubes ?? []).map(r => {
          const ns = known.get(r.namespace)
          return (
            <div key={r.context + '/' + r.namespace} className={CHILDREN}>
              <DevkubeWideRow r={r} pods={ns ? podText(ns) : undefined} />
            </div>
          )
        }),
        ...strays(b).map(n => (
          <div key={'n-' + n.name} className={CHILDREN}>
            <WRow
              lead={<Layers className="size-3.5 text-faint" aria-hidden />}
              refText={n.name}
              title={'namespace · ' + podText(n)}
            />
          </div>
        )),
      ]}
    />
  )
}

const KIND_WORDS: Record<string, string> = {
  PreventSystemSleep: 'system sleep',
  PreventUserIdleSystemSleep: 'idle sleep',
  PreventUserIdleDisplaySleep: 'display sleep',
}

function holderTitle(h: AwakeHolder): string {
  const kinds = h.kinds.map(k => KIND_WORDS[k] ?? k).join(' · ')
  return h.name ? `${kinds} · "${h.name}"` : kinds
}

function awakeNote(a: AwakeView | undefined): string {
  if (!a) return 'no reading yet'
  if (a.error) return 'failed · ' + a.error
  return a.holders?.length ? '' : 'nothing keeps the Mac awake'
}

function awakeRows(b: Board): ReactNode[] {
  const a = b.awake
  const note = awakeNote(a)
  if (note) {
    return [
      <WRow
        key="awake"
        lead={<Coffee className="size-3.5 text-faint" aria-hidden />}
        refText="awake"
        title={note}
        tip={note}
      />,
    ]
  }
  return (a?.holders ?? []).map(h => (
    <WRow
      key={'a-' + h.pid}
      lead={<Coffee className="size-3.5 text-faint" aria-hidden />}
      refText={h.process}
      title={holderTitle(h)}
      tip={`pid ${h.pid} · ${h.kinds.join(', ')}`}
      right={h.since ? <Age epoch={h.since} className="text-faint" /> : null}
    />
  ))
}
