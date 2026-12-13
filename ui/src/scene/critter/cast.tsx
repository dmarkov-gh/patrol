import type { ReactNode } from 'react'

import { PatrolFaces, type Fail } from './faces'
import {
  BERET,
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
  BeaverProps,
  Binoculars,
  Blueprint,
  Brush,
  BugNet,
  ChameleonProps,
  ChatProps,
  Clipboard,
  Coffee,
  Cues,
  Dabs,
  Drill,
  Dust,
  DutyTool,
  Glints,
  Helm,
  KittenProps,
  Lantern,
  Loupe,
  Magnifier,
  Palette,
  PatrolBits,
  PatrolLimbs,
  PatrolProps,
  PatrolTorso,
  PelicanProps,
  Pencil,
  ReviewProps,
  RolloutProps,
  Scroll,
  ScoutProps,
  Stamp,
  TapeMeasure,
  UserProps,
  WalkieTalkie,
  WriterProps,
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
  around?: () => ReactNode
  by?: 'mood' | 'tone'
  fail?: Fail
}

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

const duty = (name: string) => <DutyTool name={name} />

// An area kind's own tool when its name picks none.
const dutyOf = (fallback: string) => (name: string) => <DutyTool name={name} fallback={fallback} />

// Only the writers hold the laptop; every other rig holds its job's prop in both paws at its size.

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
    faces: () => <PatrolFaces />,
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
    around: () => <UserProps />,
    by: 'tone',
    fail: 'x',
  }),
  scout: one('fox', { prop: () => <Lantern />, around: () => <ScoutProps />, by: 'tone', fail: 'dizzy' }),
  reviewer: one('meerkat', { prop: () => <Magnifier />, around: () => <ReviewProps />, by: 'tone', fail: 'cross' }),
  editor: one('hedgehog', {
    laptop: true,
    prop: () => <Pencil />,
    around: () => <WriterProps />,
    by: 'tone',
    fail: 'cross',
  }),
  kitten: one('cat', { coat: modelCoat, around: () => <KittenProps />, by: 'tone', fail: 'cross' }),
  coder: one('capuchin', {
    hat: HEADPHONES,
    coat: modelCoat,
    laptop: true,
    around: () => <WriterProps />,
    by: 'tone',
    fail: 'cross',
  }),
  sage: one('owl', {
    coat: () => SAGE,
    hat: SAGE_HAT,
    prop: () => <Scroll />,
    around: () => <Cues />,
    by: 'tone',
    fail: 'x',
  }),
  tester: one('gopher', { prop: () => <BugNet />, around: () => <Cues />, by: 'tone', fail: 'dizzy' }),
  steward: one('beaver', {
    hat: HARD_HAT,
    prop: () => <Drill />,
    around: () => <BeaverProps />,
    by: 'tone',
    fail: 'x',
  }),
  lead: one('bear', { prop: () => <TapeMeasure />, around: () => <Cues />, by: 'tone', fail: 'x' }),
  architect: one('otter', {
    laptop: true,
    prop: () => <Blueprint />,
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
    around: () => <AreaProps work={<Dabs />} />,
    by: 'tone',
    fail: 'dizzy',
  }),
  badger: one('badger', { prop: dutyOf('security'), around: () => <AreaProps />, by: 'tone', fail: 'x' }),
  squirrel: one('squirrel', {
    prop: dutyOf('integrity'),
    around: () => <AreaProps work={<Dust />} />,
    by: 'tone',
    fail: 'dizzy',
  }),
  magpie: one('magpie', { prop: dutyOf('deps'), around: () => <AreaProps />, by: 'tone', fail: 'x' }),
  monkey: one('monkey', {
    hat: MONKEY_HELMET,
    prop: dutyOf('audit'),
    around: () => <AreaProps />,
    by: 'tone',
    fail: 'dizzy',
  }),
  lemur: one('lemur', { prop: dutyOf('lesson'), around: () => <AreaProps />, by: 'tone', fail: 'cross' }),
  mouse: one('mouse', { laptop: true, around: () => <AreaProps />, by: 'tone', fail: 'x' }),
  tortoise: one('tortoise', { prop: dutyOf('roadmap'), around: () => <AreaProps />, by: 'tone', fail: 'x' }),
  pelican: one('pelican', {
    hat: SAILOR_CAP,
    prop: () => <Helm />,
    around: () => <PelicanProps />,
    by: 'tone',
    fail: 'dizzy',
  }),
  chameleon: one('chameleon', { prop: () => <Loupe />, around: () => <ChameleonProps />, by: 'tone', fail: 'cross' }),
  supervisor: one('giraffe', {
    prop: () => <Binoculars />,
    around: () => <AreaProps work={<Glints />} />,
    by: 'tone',
    fail: 'cross',
  }),
  planner: many('planner', 'cat', CAPTAIN, {
    laptop: true,
    around: () => <WriterProps />,
    by: 'tone',
    fail: 'x',
  }),
  worker: many('worker', 'cat', HEADPHONES, { laptop: true }),
  review: many('review', 'dog', DEERSTALKER, {
    prop: () => <Magnifier />,
    around: () => <ReviewProps />,
    by: 'tone',
    fail: 'cross',
  }),
  chat: many('chat', 'parrot', CHAT_CAP, {
    laptop: true,
    around: () => <ChatProps />,
    by: 'tone',
    fail: 'dizzy',
  }),
  rollout: many('rollout', 'dog', ROLLOUT_HAT, {
    prop: () => <WalkieTalkie />,
    around: () => <RolloutProps />,
    by: 'tone',
    fail: 'x',
  }),
  duty: { species: 'cat', laptop: false, prop: duty },
}

const STRAY: Rig = { species: 'cat', laptop: false }

// A robot draws as a shell; a kind without a rig as a kitten.
export function rigOf(kind: string): Rig {
  const k = kind === 'robot' ? 'shell' : kind
  return Object.hasOwn(CAST, k) ? CAST[k] : STRAY
}
