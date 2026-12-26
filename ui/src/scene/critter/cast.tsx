import type { ReactNode } from 'react'

import { PatrolFaces, PoseFaces, type Fail } from './faces'
import {
  BERET,
  CAPOTAIN,
  CAPTAIN,
  CHAT_CAP,
  DEERSTALKER,
  HARD_HAT,
  HEADPHONES,
  MONKEY_HELMET,
  ROLLOUT_HAT,
  SAGE_HAT,
  SAILOR_CAP,
  type Hat,
} from './hats'
import {
  AreaProps,
  Arrow,
  BeaverProps,
  Binoculars,
  Blueprint,
  Brush,
  BugNet,
  ChameleonProps,
  ChatProps,
  Clipboard,
  Code,
  Coffee,
  Cues,
  Dabs,
  DeputyOutfit,
  DeputyProp,
  Drill,
  Dust,
  DutyTool,
  Glints,
  Helm,
  Lantern,
  Loupe,
  Magnifier,
  Notes,
  Palette,
  PatrolBits,
  PatrolLimbs,
  PatrolProps,
  PatrolTorso,
  PelicanProps,
  Pencil,
  ReviewProps,
  RolloutProps,
  Scribble,
  Scroll,
  ScoutProps,
  Stamp,
  TapeMeasure,
  Ticks,
  UserProps,
  WalkieTalkie,
  WriterProps,
  Yarn,
} from './props'
import { sessionKey } from './session'
import { COATS, hash, SAGE, type Coat, type Species } from './species'

// A kind's critter: a fixed species, the coat by session key. `around` sits under the paws, `prop` over them in
// place of the area tool picked by name; a rig with `by` poses: its `body`, `faces` (else PoseFaces of `fail`), `around`.
export type Rig = {
  species?: Species
  coat?: (name: string, species: Species) => number | Coat
  hat?: Hat
  prop?: (name: string) => ReactNode
  laptop: boolean
  body?: (c: Coat) => ReactNode
  faces?: (species: Species) => ReactNode
  around?: (name: string) => ReactNode
  by?: 'mood' | 'tone'
  fail?: Fail
  grips?: boolean // the prop draws its own paws
}

// The deputy's heretic hunter owl; `db` keeps 3:1 on the dark `--hover`.
const DEPUTY_COAT: Coat = { body: '#6a5850', dark: '#4a3c36', light: '#cdbda4', db: '#806c62' }

// Shells take the robot coats after patrol's and the pipeline's.
const SHELL_COATS = 2

function modelCoat(model: string) {
  if (/opus/i.test(model)) return 0
  if (/sonnet/i.test(model)) return 1
  return 2
}

// A kind whose critter is named by the model and coated by it.
export const byModel = (kind: string) => kind === 'kitten' || kind === 'coder'

// A role of many: one species in its hat, the coat by session key.
const many = (kind: string, species: Species, hat: Hat, rig: Partial<Rig> = {}): Rig => ({
  species,
  laptop: false,
  hat,
  coat: (name, species) => hash(sessionKey(kind, name) + 'coat') % COATS[species].length,
  ...rig,
})

const one = (species: Species, rig: Partial<Rig> = {}): Rig => ({ species, laptop: false, ...rig })

const duty = (name: string) => <DutyTool name={name} fallback="debriefs" />

// An area kind's own tool when its name picks none.
const dutyOf = (fallback: string) => (name: string) => <DutyTool name={name} fallback={fallback} />

// The writers hold the laptop in their own paws, a pencil or a blueprint in the right one; every other rig holds its
// job's prop in both paws, which its prop draws (`grips`).

export const CAST: Record<string, Rig> = {
  patrol: {
    species: 'robot',
    laptop: false,
    body: c => (
      <>
        <PatrolTorso c={c} />
        <PatrolLimbs c={c} />
      </>
    ),
    faces: () => <PatrolFaces />,
    around: () => (
      <>
        <PatrolBits />
        <PatrolProps />
      </>
    ),
    by: 'mood',
  },
  pipeline: one('robot', {
    coat: () => 1,
    prop: () => <Clipboard />,
    grips: true,
    faces: s => <PoseFaces species={s} fail="x" face={{ work: 'focus', cheer: 'grin', sleep: 'drowse' }} />,
    around: () => <Cues />,
    by: 'tone',
    fail: 'x',
  }),
  shell: {
    species: 'robot',
    laptop: false,
    coat: name => SHELL_COATS + (hash(name) % (COATS.robot.length - SHELL_COATS)),
    body: c => (
      <>
        <PatrolTorso c={c} lights={false} />
        <PatrolLimbs c={c} />
      </>
    ),
    faces: () => <PatrolFaces shell />,
    prop: () => null,
    by: 'mood',
  },
  user: one('sloth', {
    prop: () => (
      <>
        <Coffee />
        <Stamp />
      </>
    ),
    grips: true,
    faces: s => <PoseFaces species={s} fail="x" face={{ work: 'raised', cheer: 'wink', sleep: 'drowse' }} />,
    around: () => <UserProps />,
    by: 'tone',
    fail: 'x',
  }),
  scout: one('fox', {
    prop: () => <Lantern />,
    grips: true,
    faces: s => <PoseFaces species={s} fail="dizzy" face={{ work: 'focus', cheer: 'wink', sleep: 'drowse' }} />,
    around: () => <ScoutProps />,
    by: 'tone',
    fail: 'dizzy',
  }),
  reviewer: one('meerkat', {
    prop: () => <Magnifier />,
    grips: true,
    faces: s => <PoseFaces species={s} fail="cross" face={{ work: 'wide', cheer: 'grin' }} />,
    around: () => <ReviewProps />,
    by: 'tone',
    fail: 'cross',
  }),
  editor: one('hedgehog', {
    laptop: true,
    prop: () => <Pencil />,
    grips: true,
    faces: s => <PoseFaces species={s} fail="cross" face={{ work: 'focus', cheer: 'wink', sleep: 'drowse' }} />,
    around: () => <WriterProps work={<Scribble />} />,
    by: 'tone',
    fail: 'cross',
  }),
  kitten: one('cat', {
    coat: modelCoat,
    prop: () => <Yarn />,
    grips: true,
    faces: s => <PoseFaces species={s} fail="cross" face={{ work: 'wide', cheer: 'wink', sleep: 'drowse' }} />,
    around: () => <Cues />,
    by: 'tone',
    fail: 'cross',
  }),
  coder: one('capuchin', {
    hat: HEADPHONES,
    coat: modelCoat,
    laptop: true,
    grips: true,
    faces: s => <PoseFaces species={s} fail="cross" face={{ work: 'wide', cheer: 'grin', sleep: 'drowse' }} />,
    around: () => <WriterProps work={<Code />} />,
    by: 'tone',
    fail: 'cross',
  }),
  sage: one('owl', {
    coat: () => SAGE,
    hat: SAGE_HAT,
    prop: () => <Scroll />,
    grips: true,
    faces: s => <PoseFaces species={s} fail="x" face={{ work: 'focus', cheer: 'grin', sleep: 'drowse' }} />,
    around: () => <Cues />,
    by: 'tone',
    fail: 'x',
  }),
  deputy: one('owl', {
    coat: () => DEPUTY_COAT,
    hat: CAPOTAIN,
    prop: name => <DeputyProp name={name} />,
    grips: true,
    faces: s => <PoseFaces species={s} fail="cross" face={{ work: 'focus', cheer: 'grin', sleep: 'drowse' }} />,
    around: name => (
      <>
        <DeputyOutfit name={name} />
        <Cues />
      </>
    ),
    by: 'tone',
    fail: 'cross',
  }),
  tester: one('gopher', {
    prop: () => <BugNet />,
    grips: true,
    faces: s => <PoseFaces species={s} fail="dizzy" face={{ work: 'wide', cheer: 'wink' }} />,
    around: () => <Cues />,
    by: 'tone',
    fail: 'dizzy',
  }),
  steward: one('beaver', {
    hat: HARD_HAT,
    prop: () => <Drill />,
    grips: true,
    around: () => <BeaverProps />,
    by: 'tone',
    fail: 'x',
  }),
  lead: one('bear', {
    prop: () => <TapeMeasure />,
    grips: true,
    faces: s => <PoseFaces species={s} fail="x" face={{ work: 'focus', cheer: 'grin' }} />,
    around: () => <Cues />,
    by: 'tone',
    fail: 'x',
  }),
  architect: one('otter', {
    laptop: true,
    prop: () => <Blueprint />,
    grips: true,
    faces: s => <PoseFaces species={s} fail="dizzy" face={{ work: 'raised', cheer: 'grin', sleep: 'drowse' }} />,
    around: () => <WriterProps />,
    by: 'tone',
    fail: 'dizzy',
  }),
  designer: one('raccoon', {
    hat: BERET,
    prop: () => (
      <>
        <Palette />
        <Brush />
      </>
    ),
    grips: true,
    faces: s => <PoseFaces species={s} fail="dizzy" face={{ work: 'focus', cheer: 'wink', sleep: 'drowse' }} />,
    around: () => <AreaProps work={<Dabs />} />,
    by: 'tone',
    fail: 'dizzy',
  }),
  badger: one('badger', {
    prop: dutyOf('security'),
    grips: true,
    faces: s => <PoseFaces species={s} fail="x" face={{ work: 'wide', cheer: 'grin' }} />,
    around: () => <AreaProps />,
    by: 'tone',
    fail: 'x',
  }),
  squirrel: one('squirrel', {
    prop: dutyOf('integrity'),
    grips: true,
    faces: s => <PoseFaces species={s} fail="dizzy" face={{ work: 'raised', cheer: 'wink', sleep: 'drowse' }} />,
    around: () => <AreaProps work={<Dust />} />,
    by: 'tone',
    fail: 'dizzy',
  }),
  magpie: one('magpie', {
    prop: dutyOf('deps'),
    grips: true,
    faces: s => <PoseFaces species={s} fail="x" face={{ work: 'focus', cheer: 'grin' }} />,
    around: () => <AreaProps />,
    by: 'tone',
    fail: 'x',
  }),
  monkey: one('monkey', {
    hat: MONKEY_HELMET,
    prop: dutyOf('audit'),
    grips: true,
    faces: s => <PoseFaces species={s} fail="dizzy" face={{ work: 'wide', cheer: 'wink', sleep: 'drowse' }} />,
    around: () => <AreaProps />,
    by: 'tone',
    fail: 'dizzy',
  }),
  lemur: one('lemur', {
    prop: dutyOf('lesson'),
    grips: true,
    faces: s => <PoseFaces species={s} fail="cross" face={{ work: 'raised', cheer: 'grin' }} />,
    around: () => <AreaProps />,
    by: 'tone',
    fail: 'cross',
  }),
  mouse: one('mouse', {
    laptop: true,
    grips: true,
    faces: s => <PoseFaces species={s} fail="x" face={{ work: 'raised', cheer: 'grin' }} />,
    around: () => <WriterProps work={<Arrow />} />,
    by: 'tone',
    fail: 'x',
  }),
  tortoise: one('tortoise', {
    prop: dutyOf('roadmap'),
    grips: true,
    faces: s => <PoseFaces species={s} fail="x" face={{ work: 'focus', cheer: 'wink', sleep: 'drowse' }} />,
    around: () => <AreaProps />,
    by: 'tone',
    fail: 'x',
  }),
  pelican: one('pelican', {
    hat: SAILOR_CAP,
    prop: () => <Helm />,
    grips: true,
    around: () => <PelicanProps />,
    by: 'tone',
    fail: 'dizzy',
  }),
  chameleon: one('chameleon', {
    prop: () => <Loupe />,
    grips: true,
    faces: s => <PoseFaces species={s} fail="cross" face={{ work: 'wide', cheer: 'grin', sleep: 'drowse' }} />,
    around: () => <ChameleonProps />,
    by: 'tone',
    fail: 'cross',
  }),
  supervisor: one('giraffe', {
    prop: () => <Binoculars />,
    grips: true,
    faces: s => <PoseFaces species={s} fail="cross" face={{ work: 'raised', cheer: 'wink' }} />,
    around: () => <AreaProps work={<Glints />} />,
    by: 'tone',
    fail: 'cross',
  }),
  planner: many('planner', 'cat', CAPTAIN, {
    laptop: true,
    grips: true,
    faces: s => <PoseFaces species={s} fail="x" face={{ work: 'focus', cheer: 'grin' }} />,
    around: () => <WriterProps work={<Ticks />} />,
    by: 'tone',
    fail: 'x',
  }),
  worker: many('worker', 'cat', HEADPHONES, {
    laptop: true,
    grips: true,
    faces: s => <PoseFaces species={s} fail="x" face={{ work: 'raised', cheer: 'wink', sleep: 'drowse' }} />,
    around: () => <WriterProps work={<Notes />} />,
    by: 'tone',
    fail: 'x',
  }),
  review: many('review', 'dog', DEERSTALKER, {
    prop: () => <Magnifier />,
    grips: true,
    faces: s => <PoseFaces species={s} fail="cross" face={{ work: 'raised', cheer: 'grin', sleep: 'drowse' }} />,
    around: () => <ReviewProps />,
    by: 'tone',
    fail: 'cross',
  }),
  chat: many('chat', 'parrot', CHAT_CAP, {
    laptop: true,
    grips: true,
    faces: s => <PoseFaces species={s} fail="dizzy" face={{ work: 'wide', cheer: 'wink', sleep: 'drowse' }} />,
    around: () => <ChatProps />,
    by: 'tone',
    fail: 'dizzy',
  }),
  rollout: many('rollout', 'dog', ROLLOUT_HAT, {
    prop: () => <WalkieTalkie />,
    grips: true,
    faces: s => <PoseFaces species={s} fail="x" face={{ work: 'wide', cheer: 'wink' }} />,
    around: () => <RolloutProps />,
    by: 'tone',
    fail: 'x',
  }),
  duty: { species: 'cat', laptop: false, prop: duty, grips: true },
}

const STRAY: Rig = { species: 'cat', laptop: false }

// A robot draws as a shell; a kind without a rig as a kitten.
export function rigOf(kind: string): Rig {
  const k = kind === 'robot' ? 'shell' : kind
  return Object.hasOwn(CAST, k) ? CAST[k] : STRAY
}

export function coatOf(kind: string, name: string): number | Coat {
  const rig = rigOf(kind)
  return rig.coat?.(name, rig.species ?? 'cat') ?? 0
}
