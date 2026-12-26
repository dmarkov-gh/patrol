import { useContext, type CSSProperties } from 'react'
import clsx from 'clsx'

import { rigOf } from './cast'
import { PoseFaces } from './faces'
import { Beard } from './hats'
import { poseOf, PoseTone, type PoseIds } from './poses'
import { DutyTool, Laptop } from './props'
import { awakeHead, HEAD_SIZE, type Pose } from './session'
import {
  COATS,
  Ears,
  EYE,
  EYES,
  Face,
  Head,
  HEAD_BOX,
  HEAD_EXTENT,
  headFit,
  LOOK,
  Marks,
  OverHead,
  OverMarks,
  pawFill,
  Shell,
  Tail,
  TailBits,
  Tongue,
  Torso,
  UnderEars,
  union,
  type Species,
} from './species'
import { useBefore } from '../../lib/before'

import type { Tone } from '../../lib/types'

// The head of a member beside a message, at the one size of every message row.
export function MemberHead({
  kind,
  name,
  mood = 'idle',
  tone,
}: {
  kind: string
  name: string
  mood?: Pose
  tone?: Tone
}) {
  return <Critter kind={kind} name={name} mood={awakeHead(mood)} tone={tone} head />
}

// `head` crops the viewBox to the square head box and fits the head and its hat in it; `tone` beats the hero's PoseTone, and a head with it poses the head only.
export function Critter({
  kind: k,
  name,
  mood,
  size: sized,
  head = false,
  pose: forced,
  tone: toned,
}: {
  kind: string
  name: string
  mood: Pose
  size?: number
  head?: boolean
  pose?: PoseIds
  tone?: Tone
}) {
  const kind = k === 'robot' ? 'shell' : k
  const size = sized ?? (head ? HEAD_SIZE : 56)
  const before = useBefore()
  const ctx = useContext(PoseTone)
  const tone = toned ?? ctx
  const rig = rigOf(kind)
  const posed = !before && !!rig.by
  const pose = posed ? (forced ?? poseOf(mood, tone, rig.by)) : undefined
  const bot = posed && !!rig.body && !head
  // What the pose rules of index.css select by: a `:has()` on the faces is matched again at every insert into the page.
  const faces = posed && (rig.body ? 'rig-bot' : 'rig-pose')
  const species: Species = rig.species ?? 'cat'
  const sage = kind === 'sage'
  const brimmed = sage || kind === 'deputy' // the hat covers the ears
  const coat = rig.coat?.(name, species) ?? 0
  const raw = typeof coat === 'number' ? COATS[species][coat] : coat
  const c = { ...raw, body: 'var(--cb)' }
  const style: CSSProperties = Object.assign<CSSProperties, Record<string, string>>(
    {},
    { '--cl': raw.lb ?? raw.body, '--cd': raw.db ?? raw.body },
  )
  const { er, pr } = EYES[species] ?? EYE
  const beard = sage && (
    <g className="beard">
      <Beard />
    </g>
  )
  const figure = (
    <g className="body">
      {bot && rig.body?.(c)}
      {!head && !bot && <Torso species={species} c={c} />}
      <g className="head">
        <UnderEars species={species} />
        {species !== 'dog' && !brimmed && <Ears species={species} c={c} antenna />}
        <Head species={species} c={c} />
        {species === 'dog' && <Ears species={species} c={c} />}
        <OverHead species={species} c={c} raw={raw} />
        <Marks species={species} c={c} head={head} />
        <OverMarks species={species} c={c} />
        <g className="eyes">
          {[26.5, 37.5].map((x, i) => (
            <g key={x} transform={LOOK[species]?.[i]}>
              <circle
                cx={x}
                cy="21"
                r={er}
                fill="#fff"
                stroke={species === 'gopher' ? c.dark : undefined}
                strokeWidth=".5"
              />
              <g className="pupil">
                <circle cx={x + 0.5} cy="21.6" r={pr} fill="#1b1b22" />
                <circle cx={x + 1.1} cy="20.8" r=".6" fill="#fff" />
              </g>
            </g>
          ))}
        </g>
        {posed && (rig.faces?.(species) ?? (rig.fail && <PoseFaces species={species} fail={rig.fail} />))}
        <Face species={species} c={c} />
        {kind !== 'deputy' && (
          <>
            <circle cx="22.5" cy="26" r="2" fill="#ff8fa3" opacity=".45" />
            <circle cx="41.5" cy="26" r="2" fill="#ff8fa3" opacity=".45" />
          </>
        )}
      </g>
      <ellipse className="face-glow" cx="32" cy="28" rx="11" ry="6" fill="var(--accent)" />
      <g className="hat">{rig.hat?.draw(name)}</g>
      {species === 'chameleon' && (
        <g className="tongue">
          <Tongue />
        </g>
      )}
    </g>
  )
  return (
    <svg
      viewBox={head ? HEAD_BOX.join(' ') : '0 0 64 58'}
      width={size}
      height={head ? size : (size * 58) / 64}
      className={clsx('critter', mood, sage && 'sage', posed && head && 'head', faces)}
      data-body={head && toned ? undefined : pose?.body}
      data-head={pose?.head}
      style={style}
      aria-label={species + ' ' + mood}
    >
      {species === 'tortoise' && !head && <Shell c={c} />}
      {!head && (
        <g className="tail">
          <Tail species={species} c={c} />
          <TailBits species={species} />
        </g>
      )}
      {head ? (
        <g data-fit="" transform={headFit(union(HEAD_EXTENT[species], rig.hat?.box))}>
          {figure}
          {beard}
        </g>
      ) : (
        figure
      )}
      {!head && rig.laptop && <Laptop paws={rig.prop ? 'left' : 'both'} />}
      {!head && (posed || !rig.by) && rig.around?.(name)}
      {!head && !bot && !rig.grips && (
        <>
          <ellipse className="paw-l" cx="19" cy="46" rx="3.4" ry="2.3" fill={pawFill(species, c)} />
          <ellipse className="paw-r" cx="45" cy="46" rx="3.4" ry="2.3" fill={pawFill(species, c)} />
        </>
      )}
      {!head && beard}
      {!head && <g className="tool">{rig.prop ? rig.prop(name) : <DutyTool name={name} />}</g>}
      <text className="zzz" x="46" y="13" fontSize="8" fontWeight="800" fill="var(--accent)">
        z
      </text>
      <text className="zzz z2" x="51" y="8" fontSize="6" fontWeight="800" fill="var(--accent)">
        z
      </text>
      <g className="bang">
        <circle cx="52" cy="8" r="6" fill="var(--you)" />
        <text x="52" y="11" fontSize="9" fontWeight="800" fill="var(--on-you)" textAnchor="middle">
          ?
        </text>
      </g>
    </svg>
  )
}
