import type { ReactNode } from 'react'

import { Bot } from 'lucide-react'

import type { Coat } from './species'

// The steward's drill, pointing down, with its own paws on the handles. Its pose rules key on `drill` and `bit`.
export const Drill = () => (
  <g className="drill">
    <path d="M13 37.5 L51 37.5" stroke="#3d4250" strokeWidth="4.4" strokeLinecap="round" />
    <path d="M13 37.5 L51 37.5" stroke="#aeb4c0" strokeWidth="2.8" strokeLinecap="round" />
    <path d="M12.5 37.5 L19.5 37.5 M44.5 37.5 L51.5 37.5" stroke="#3d4250" strokeWidth="4.6" strokeLinecap="round" />
    <rect x="28" y="32.5" width="8" height="4" rx="1.5" fill="#3d4250" />
    <rect x="24" y="35" width="16" height="12" rx="3" fill="#f08a24" stroke="#b5600f" strokeWidth=".8" />
    <path d="M26.5 40 L37.5 40 M26.5 43 L37.5 43" stroke="#b5600f" strokeWidth=".8" />
    <path d="M27 46.5 L37 46.5 L35 50 L29 50 Z" fill="#8a8f9c" />
    <g className="bit" stroke="#a9aeb9" strokeWidth="4.4" strokeDasharray="2.4 1.8" fill="none">
      <path d="M32 50 L32 53.5" />
    </g>
    <path d="M29.4 53.2 L34.6 53.2 L32 56 Z" fill="#8a8f9c" />
    <ellipse className="paw-l" cx="16" cy="37.5" rx="4" ry="3" fill="var(--cb)" stroke="#5e3b20" strokeWidth=".9" />
    <ellipse className="paw-r" cx="48" cy="37.5" rx="4" ry="3" fill="var(--cb)" stroke="#5e3b20" strokeWidth=".9" />
  </g>
)

const PAW = { fill: 'var(--cb)', stroke: '#5e3b20', strokeWidth: '.9' }

// A held prop's paws; the outline is light enough for the monkey's brown.
const HELD = { ...PAW, stroke: '#6b4526' }
const PL = ({ x, y }: { x: number; y: number }) => (
  <ellipse className="paw-l" cx={x} cy={y} rx="3.4" ry="2.6" {...HELD} />
)
const PR = ({ x, y }: { x: number; y: number }) => (
  <ellipse className="paw-r" cx={x} cy={y} rx="3.4" ry="2.6" {...HELD} />
)

// The designer's palette, a paw through its thumb hole, and the brush in the other paw dipping into it.
export const Palette = () => (
  <g className="palette grip">
    <path
      d="M15 41 Q14 33 26 32 Q38 31 42 38 Q44 43 38 43 Q33 43 34 46 Q35 50 28 50 Q16 50 15 41 Z"
      fill="#e9d3a8"
      stroke="#b89a68"
      strokeWidth=".7"
    />
    <circle cx="30" cy="45.6" r="1.6" fill="var(--panel, #fff)" />
    <circle cx="20.5" cy="38" r="2" fill="#e5484d" />
    <circle cx="27" cy="35" r="2" fill="#3e8fe0" />
    <circle cx="34" cy="36.5" r="2" fill="#f5c542" />
    <circle cx="20.5" cy="44.5" r="2" fill="#3fae6a" />
    <PL x={30} y={46} />
  </g>
)

export const Brush = () => (
  <g className="brush grip">
    <g transform="translate(-6 -2) rotate(32 47 41)">
      <rect x="45.5" y="31" width="3" height="13" rx="1.5" fill="#d9a05b" />
      <rect x="45.2" y="43.5" width="3.6" height="3" fill="#b9bec9" />
      <path d="M45.2 46.5 L48.8 46.5 Q48.8 50.5 47 52 Q45.2 50.5 45.2 46.5 Z" fill="#3e8fe0" />
    </g>
    <PR x={43} y={36} />
  </g>
)

// The architect's blueprint roll with its own paw; the sheet unrolls off it while it works.
export const Blueprint = () => (
  <g className="blueprint grip">
    <g className="sheet">
      <rect x="31" y="35" width="18" height="10" rx=".8" fill="#cfe2f8" stroke="#3d7cc9" strokeWidth=".6" />
      <path d="M33.5 38 L45 38 M33.5 41 L42 41 M36 43.3 L45 43.3" stroke="#3d7cc9" strokeWidth=".6" />
    </g>
    <g transform="rotate(28 51 40)">
      <rect x="48.5" y="32" width="5" height="15" rx="2.5" fill="#3d7cc9" />
      <ellipse cx="51" cy="32.4" rx="2.5" ry="1.1" fill="#9cc3ef" />
      <path d="M49.6 36 L52.4 36 M49.6 39 L52.4 39 M49.6 42 L52.4 42" stroke="#cfe2f8" strokeWidth=".5" />
    </g>
    <ellipse className="paw-r" cx="51.5" cy="40" rx="3.4" ry="2.6" {...PAW} />
  </g>
)

// A pencil upright in the right paw, its tip to the screen.
export const Pencil = () => (
  <g className="pencil grip">
    <g transform="rotate(40 50 40)">
      <rect x="47.8" y="29.5" width="4.4" height="2.4" rx=".8" fill="#f2a3b0" />
      <rect x="47.8" y="31.9" width="4.4" height="1.6" fill="#b9bec9" />
      <rect x="47.8" y="33.5" width="4.4" height="10" fill="#d9473f" />
      <path d="M47.8 43.5 L52.2 43.5 L50 47.5 Z" fill="#f1d2a6" />
      <path d="M49.2 46 L50.8 46 L50 47.5 Z" fill="#333" />
    </g>
    <ellipse className="paw-r" cx="51.5" cy="39" rx="3.4" ry="2.6" {...PAW} />
  </g>
)

// The kitten's ball of yarn between both paws, its thread running off to the right.
export const Yarn = () => (
  <g className="yarn grip">
    <path
      className="thread"
      d="M37 47.5 Q44 53 53 49.5"
      stroke="#b83238"
      strokeWidth=".9"
      fill="none"
      strokeLinecap="round"
    />
    <circle cx="32" cy="46" r="5.4" fill="#e5484d" />
    <path d="M28 43.5 Q32 47.5 36.4 44.6 M27.2 46.8 Q32 50 37 47.6" stroke="#b83238" strokeWidth=".7" fill="none" />
    <ellipse className="paw-l" cx="25.5" cy="46.5" rx="3.4" ry="2.6" {...PAW} />
    <ellipse className="paw-r" cx="38.5" cy="46.5" rx="3.4" ry="2.6" {...PAW} />
  </g>
)

export const Coffee = () => (
  <g className="coffee grip" stroke="#b9b0a0" fill="none" strokeLinecap="round">
    <rect x="17" y="37" width="13" height="11" rx="2" fill="#e8e2d6" strokeWidth=".8" />
    <path d="M30 39 q5 0 5 3.5 q0 3.5 -5 3.5" strokeWidth="1.6" />
    <path className="steam" d="M21 35 q-1.6 -2 0 -4 M25.5 35 q-1.6 -2 0 -4" strokeWidth="1" opacity=".7" />
    <ellipse
      className="paw-l"
      cx="33.5"
      cy="42.5"
      rx="3.4"
      ry="2.8"
      fill="var(--cb)"
      stroke="#5e3b20"
      strokeWidth=".9"
    />
  </g>
)

// The user's rubber stamp, a paw on its knob.
export const Stamp = () => (
  <g className="stamp grip">
    <rect x="41" y="31" width="5" height="5" rx="2.5" fill="#8f5e2e" />
    <rect x="42.6" y="35" width="1.8" height="7" fill="#6b4423" />
    <rect x="38.5" y="41.5" width="12" height="4" rx="1" fill="#b07a3f" />
    <rect x="37.5" y="46.5" width="14" height="3.5" rx="1" fill="#e5484d" />
    <ellipse
      className="paw-r"
      cx="43.5"
      cy="33.5"
      rx="3.4"
      ry="2.8"
      fill="var(--cb)"
      stroke="#5e3b20"
      strokeWidth=".9"
    />
  </g>
)

// The foreman's big helm with its own paws on the rim. Its pose rules key on `helm` and `wheel`, and need both symmetric about the hub.
export const Helm = () => (
  <g className="helm">
    <g className="wheel">
      <path
        d="M32 32.5 L32 56.5 M20 44.5 L44 44.5 M23.5 36 L40.5 53 M40.5 36 L23.5 53"
        stroke="#8f5e2e"
        strokeWidth="2.6"
        strokeLinecap="round"
      />
      <g fill="#b07a3f" stroke="#8f5e2e" strokeWidth=".7">
        <circle cx="32" cy="32.5" r="1.5" />
        <circle cx="32" cy="56.5" r="1.5" />
        <circle cx="20" cy="44.5" r="1.5" />
        <circle cx="44" cy="44.5" r="1.5" />
        <circle cx="23.5" cy="36" r="1.5" />
        <circle cx="40.5" cy="53" r="1.5" />
        <circle cx="40.5" cy="36" r="1.5" />
        <circle cx="23.5" cy="53" r="1.5" />
      </g>
      <circle cx="32" cy="44.5" r="9.5" fill="none" stroke="#8f5e2e" strokeWidth="4" />
      <circle cx="32" cy="44.5" r="9.5" fill="none" stroke="#c48d4c" strokeWidth="2.4" />
      <circle cx="32" cy="44.5" r="3" fill="#f5c542" stroke="#8f5e2e" strokeWidth="1" />
    </g>
    <ellipse className="paw-l" cx="22" cy="44.5" rx="4" ry="3" fill="#f2b33d" stroke="#a8721c" strokeWidth=".8" />
    <ellipse className="paw-r" cx="42" cy="44.5" rx="4" ry="3" fill="#f2b33d" stroke="#a8721c" strokeWidth=".8" />
  </g>
)

// The inspector's loupe: a brass ring on a short handle, a paw on the handle and one on the rim.
export const Loupe = () => (
  <g className="loupe grip">
    <path d="M34 43 L21 48.5" stroke="#6b5a3f" strokeWidth="2.6" strokeLinecap="round" />
    <circle cx="40" cy="38" r="7.2" fill="#bfe6f5" fillOpacity=".4" stroke="#b08a3a" strokeWidth="2.2" />
    <path d="M36.4 35 Q37.6 33 40 32.6" stroke="#fff" strokeWidth="1.1" strokeLinecap="round" fill="none" />
    <PL x={25} y={46.8} />
    <PR x={46} y={43} />
  </g>
)

// The pipeline's clipboard held at both edges; its three checks tick one by one.
export const Clipboard = () => (
  <g className="clipboard grip">
    <rect x="22" y="31" width="20" height="19" rx="2" fill="#c99a5b" />
    <rect x="24" y="34" width="16" height="14" fill="#fbf7ee" />
    <rect x="28" y="29.5" width="8" height="4" rx="1" fill="#8a8f9c" />
    <g stroke="#3fae6a" strokeWidth="1.1" fill="none" strokeLinecap="round" strokeLinejoin="round">
      <path className="ck c0" d="M25.4 37.6 L26.6 38.8 L28.4 36.6" />
      <path className="ck c1" d="M25.4 41.6 L26.6 42.8 L28.4 40.6" />
      <path className="ck c2" d="M25.4 45.6 L26.6 46.8 L28.4 44.6" />
    </g>
    <path d="M30.4 37.8 L38 37.8 M30.4 41.8 L38 41.8 M30.4 45.8 L35.5 45.8" stroke="#9aa0ac" strokeWidth=".8" />
    <PL x={22} y={43} />
    <PR x={42} y={43} />
  </g>
)

// The tester's net: paws on the handle, a beetle in the net while it works.
export const BugNet = () => (
  <g className="net grip">
    <path d="M39 43 L17 50" stroke="#8f5e2e" strokeWidth="2.2" strokeLinecap="round" />
    <circle cx="44" cy="38" r="7" fill="#e3f1ea" fillOpacity=".55" stroke="#6b7a70" strokeWidth="1.6" />
    <path d="M38 35 L50 41 M38 41 L50 35 M44 31 L44 45" stroke="#9fb3a7" strokeWidth=".6" />
    <g className="bug">
      <ellipse cx="44" cy="39" rx="2.4" ry="1.7" fill="#3d4250" />
      <path
        d="M42 37.6 L40.8 36.4 M46 37.6 L47.2 36.4 M42 40.4 L40.8 41.6 M46 40.4 L47.2 41.6"
        stroke="#3d4250"
        strokeWidth=".5"
      />
    </g>
    <ellipse className="paw-l" cx="22" cy="48.6" rx="3.4" ry="2.6" fill="var(--cb)" stroke="#5e3b20" strokeWidth=".9" />
    <ellipse className="paw-r" cx="31" cy="45.6" rx="3.4" ry="2.6" fill="var(--cb)" stroke="#5e3b20" strokeWidth=".9" />
  </g>
)

// The lead's tape: the strip runs out and back between the paws, the reel turns.
export const TapeMeasure = () => (
  <g className="tape grip">
    <g className="tape-strip">
      <rect x="14" y="46" width="36" height="4.2" rx="1" fill="#f5e08a" stroke="#c99a1a" strokeWidth=".6" />
      <path
        d="M17 46 L17 48 M21 46 L21 48.4 M25 46 L25 48 M29 46 L29 48.4 M35 46 L35 48 M39 46 L39 48.4 M43 46 L43 48 M47 46 L47 48.4"
        stroke="#8f6a1a"
        strokeWidth=".6"
      />
    </g>
    <g className="reel">
      <circle cx="32" cy="40" r="8" fill="#f5c542" stroke="#c99a1a" strokeWidth="1" />
      <circle cx="32" cy="40" r="3" fill="var(--panel, #fff)" stroke="#c99a1a" strokeWidth=".8" />
      <path d="M32 33 L32 37" stroke="#c99a1a" strokeWidth="1" />
    </g>
    <ellipse className="paw-l" cx="15" cy="48" rx="3.4" ry="2.8" fill="var(--cb)" stroke="#5e3b20" strokeWidth=".9" />
    <ellipse className="paw-r" cx="49" cy="48" rx="3.4" ry="2.8" fill="var(--cb)" stroke="#5e3b20" strokeWidth=".9" />
  </g>
)

// The supervisor's binoculars, a paw under each barrel.
export const Binoculars = () => (
  <g className="binoc grip">
    <rect x="27" y="39.5" width="10" height="5" rx="1.5" fill="#2e323d" />
    <circle cx="22.5" cy="42" r="6.5" fill="#3d4250" />
    <circle cx="41.5" cy="42" r="6.5" fill="#3d4250" />
    <circle cx="22.5" cy="42" r="4" fill="#8fd3ec" />
    <circle cx="41.5" cy="42" r="4" fill="#8fd3ec" />
    <path
      d="M20.5 40 Q21.5 38.8 23 38.6 M39.5 40 Q40.5 38.8 42 38.6"
      stroke="#fff"
      strokeWidth=".9"
      strokeLinecap="round"
      fill="none"
    />
    <PL x={22.5} y={47.5} />
    <PR x={41.5} y={47.5} />
  </g>
)

// The scout's lantern, a paw on each end of the bail; its pose rules key on `lantern` and `flame`.
export const Lantern = () => (
  <g className="lantern grip">
    <path d="M25 35 Q32 27 39 35" stroke="#8a8f9c" strokeWidth="1.4" fill="none" />
    <rect x="22" y="34.5" width="20" height="3" rx="1" fill="#5a4a3a" />
    <rect x="23.5" y="37.5" width="17" height="10" fill="#ffd87a" fillOpacity=".75" stroke="#5a4a3a" strokeWidth=".8" />
    <path className="flame" d="M32 46 Q28.8 42.5 32 38.6 Q35.2 42.5 32 46 Z" fill="#f08a24" />
    <path d="M28 37.5 L28 47.5 M36 37.5 L36 47.5" stroke="#5a4a3a" strokeWidth=".6" />
    <rect x="22" y="47.5" width="20" height="3" rx="1" fill="#5a4a3a" />
    <ellipse className="paw-l" cx="25.5" cy="34" rx="3.4" ry="2.6" fill="var(--cb)" stroke="#5e3b20" strokeWidth=".9" />
    <ellipse className="paw-r" cx="38.5" cy="34" rx="3.4" ry="2.6" fill="var(--cb)" stroke="#5e3b20" strokeWidth=".9" />
  </g>
)

// The rollout's walkie-talkie, a paw each side of the body; the whip antenna sways.
export const WalkieTalkie = () => (
  <g className="walkie grip">
    <rect className="whip" x="37" y="26" width="2.4" height="8" rx="1.2" fill="#2e323d" />
    <rect x="25" y="33" width="15" height="17" rx="2.5" fill="#3d4250" />
    <path d="M28 36.5 L37 36.5 M28 38.5 L37 38.5 M28 40.5 L37 40.5" stroke="#6b7180" strokeWidth=".8" />
    <rect x="28" y="43" width="9" height="3" rx=".8" fill="#3fae6a" />
    <circle cx="29" cy="48" r="1" fill="#e5484d" />
    <PL x={24.5} y={42} />
    <PR x={40.5} y={42} />
  </g>
)

// The sage's scroll, a paw on each roller; the ink lines show while it works.
export const Scroll = () => (
  <g className="scroll grip">
    <rect x="18" y="38" width="28" height="12" fill="#f3e6c8" stroke="#b89a68" strokeWidth=".6" />
    <ellipse cx="18" cy="44" rx="2.6" ry="6" fill="#d9bf8c" stroke="#b89a68" strokeWidth=".6" />
    <ellipse cx="46" cy="44" rx="2.6" ry="6" fill="#d9bf8c" stroke="#b89a68" strokeWidth=".6" />
    <path d="M22 41.5 L42 41.5 M22 44 L42 44 M22 46.5 L36 46.5" stroke="#b89a68" strokeWidth=".7" />
    <path
      className="script"
      d="M22 42.8 L40 42.8 M22 45.3 L38 45.3 M22 47.8 L32 47.8"
      stroke="#3d2f6b"
      strokeWidth=".8"
    />
    <rect x="30" y="38" width="4" height="12" fill="#6d4ba8" />
    <ellipse className="paw-l" cx="18" cy="44" rx="3.4" ry="3" fill="var(--cb)" stroke="#5e3b20" strokeWidth=".9" />
    <ellipse className="paw-r" cx="46" cy="44" rx="3.4" ry="3" fill="var(--cb)" stroke="#5e3b20" strokeWidth=".9" />
  </g>
)

// The deputy's critter name is its level, then the moment it plays: `2 judging`.
const deputyLook = (name: string) => {
  const [level, moment] = name.split(' ')
  return { rank: Number(level) || 0, off: level === 'off', moment }
}

// What the deputy wears over its feathers: the coat from level 1, the seal and the book from 2.
export function DeputyOutfit({ name }: { name: string }) {
  const { rank } = deputyLook(name)
  return (
    <>
      {rank >= 1 && (
        <g className="robe">
          <path d="M19 37.5 Q32 33.5 45 37.5 L51 57 L37 57 L32 44 L27 57 L13 57 Z" fill="#7d5d8f" />
          <path d="M32 44 L24.5 36.2 Q32 34.4 39.5 36.2 Z" fill="#c9a45c" />
        </g>
      )}
      {rank >= 2 && (
        <>
          <path d="M18.4 45 L17 55 L20 53.4 L22.6 55.4 L23.4 45 Z" fill="#eadfc0" />
          <circle cx="21" cy="44.6" r="3" fill="#c24b45" />
          <rect x="41" y="47" width="9.4" height="8" rx="1.2" fill="#8a5a32" />
          <path d="M42.6 49.4 L48.8 49.4" stroke="#eadfc0" strokeWidth="1.2" />
        </>
      )}
    </>
  )
}

const Medallion = () => (
  <>
    <circle className="aura" cx="32" cy="41.5" r="7" fill="#ffd166" opacity=".4" />
    <path d="M25.5 35.5 Q32 42.5 38.5 35.5" stroke="#ffd166" strokeWidth="1.2" fill="none" />
    <circle cx="32" cy="41.5" r="3.3" fill="#ffd166" stroke="#8a5a32" strokeWidth=".6" />
    <circle cx="32" cy="41.5" r="1.4" fill="#7fd1c7" />
  </>
)

// Level 3 hangs its medallion over what the paws hold.
export const DeputyProp = ({ name }: { name: string }) => (
  <>
    <DeputyHeld name={name} />
    {deputyLook(name).rank >= 3 && <Medallion />}
  </>
)

const Parchment = ({ children }: { children: ReactNode }) => (
  <g className="decree grip" transform="translate(0 3)">
    <rect x="22" y="42" width="20" height="12" rx="1" fill="#f3e6c8" stroke="#b89a68" strokeWidth=".6" />
    <path d="M25 45 L39 45 M25 47.6 L39 47.6 M25 50.2 L33 50.2" stroke="#b89a68" strokeWidth=".8" />
    {children}
    <PL x={22} y={48} />
    <PR x={42} y={48} />
  </g>
)

// What the deputy holds: the parchment it judges by, sealed on a verdict or burnt on a rework, else the ledger it only
// records in or its own paws.
function DeputyHeld({ name }: { name: string }) {
  const { rank, off, moment } = deputyLook(name)
  if (moment === 'judging')
    return (
      <Parchment>
        <path className="script" d="M25 46.3 L38 46.3 M25 48.9 L36 48.9" stroke="#3d2f6b" strokeWidth=".9" />
      </Parchment>
    )
  if (moment === 'verdict')
    return (
      <Parchment>
        <g className="sealing">
          <path d="M35.4 50 L34.4 55.4 L36.8 54.2 L39 55.6 L38.6 50 Z" fill="#a83c37" />
          <circle cx="37" cy="49.6" r="3.2" fill="#c24b45" />
          <circle cx="37" cy="49.6" r="1.4" fill="#eadfc0" />
        </g>
      </Parchment>
    )
  if (moment === 'rework')
    return (
      <Parchment>
        <path d="M42 42 L34 42 L36.5 45 L35 48 L38.5 50 L38 54 L42 54 Z" fill="#3a2a22" />
        <path
          className="ember"
          d="M37 44 Q34.5 39.5 38 35.5 Q38.4 38.4 40.6 39.6 Q42.6 42 40.6 44.6 Z"
          fill="#f08a24"
        />
        <path className="ember e1" d="M38 44 Q37 41.6 38.8 39.8 Q40.6 42 39.8 44.4 Z" fill="#ffd166" />
      </Parchment>
    )
  if (rank || off)
    return (
      <g className="clasp grip">
        <PL x={26.5} y={49} />
        <PR x={37.5} y={49} />
      </g>
    )
  return (
    <>
      <g className="ledger grip">
        <rect x="20" y="43" width="18" height="11" rx="1" fill="#8a5a32" />
        <rect x="21.4" y="44.2" width="15.2" height="8.6" fill="#f3e6c8" />
        <path d="M29 44.2 L29 52.8 M23 46.6 L27.4 46.6 M23 49 L27.4 49" stroke="#b89a68" strokeWidth=".7" />
        <PL x={20.5} y={49} />
      </g>
      <g className="quill grip">
        <path
          d="M34 50 L43 36 Q47 34.6 46.4 39 Q43 44.6 36.4 47.6 Z"
          fill="#eadfc0"
          stroke="#b89a68"
          strokeWidth=".6"
        />
        <PR x={40.5} y={48} />
      </g>
    </>
  )
}

export const DUTY_TOOLS = [
  'debriefs',
  'audit',
  'lesson',
  'security',
  'integrity',
  'deps',
  'recheck',
  'design',
  'prompts',
  'roadmap',
]

// Each area's critter holds its own tool in its own paws, named by its critter name; a name without one takes `fallback`.
export function DutyTool({ name, fallback }: { name: string; fallback?: string }) {
  switch (DUTY_TOOLS.includes(name) ? name : (fallback ?? name)) {
    case 'debriefs':
      return (
        <g className="grip" stroke="#8a8f9c" strokeWidth=".7">
          <path d="M22 41 L25 36.5 L39 36.5 L42 41 L42 47 L22 47 Z" fill="#e3e6ec" />
          <path d="M22 41 L27 41 L28.5 43 L35.5 43 L37 41 L42 41" fill="none" />
          <PL x={22} y={44} />
          <PR x={42} y={44} />
        </g>
      )
    case 'audit':
      return (
        <g className="grip">
          <g className="clip">
            <path
              d="M16 38 L26 38 L28 41 L28 49 Q28 50 27 50 L17 50 Q16 50 16 49 Z"
              fill="#c99a5b"
              stroke="#8f6a38"
              strokeWidth=".7"
            />
            <path d="M26 39.5 L33 36 L34 37.8 L28 41.5" fill="#c99a5b" stroke="#8f6a38" strokeWidth=".7" />
            <rect x="19" y="35.5" width="5" height="2.6" rx=".8" fill="#8a8f9c" />
            <rect x="18.5" y="42" width="7" height="4" fill="#fbf7ee" />
            <PL x={22} y={47.5} />
          </g>
          <g className="audit-key">
            <path d="M37 49 L47 37" stroke="#8a8f9c" strokeWidth="2.6" strokeLinecap="round" />
            <path
              d="M47.5 33.5 A4 4 0 1 1 45 40"
              stroke="#8a8f9c"
              strokeWidth="2.2"
              fill="none"
              strokeLinecap="round"
            />
            <PR x={40.6} y={45.4} />
          </g>
        </g>
      )
    case 'lesson':
      return (
        <g className="abacus grip">
          <rect x="14" y="32" width="36" height="18" rx="2" fill="#8f5e2e" />
          <path d="M14 38 L50 38 M14 44 L50 44" stroke="#6b4423" strokeWidth=".8" />
          <path
            d="M20 32 L20 50 M26 32 L26 50 M32 32 L32 50 M38 32 L38 50 M44 32 L44 50"
            stroke="#b07a3f"
            strokeWidth=".9"
          />
          <g fill="#e3b341">
            <circle className="bead" cx="17" cy="35" r="1.8" />
            <circle className="bead" cx="23" cy="35" r="1.8" />
            <circle className="bead" cx="29" cy="41" r="1.8" />
            <circle className="bead" cx="35" cy="41" r="1.8" />
            <circle className="bead" cx="41" cy="47" r="1.8" />
            <circle className="bead" cx="47" cy="35" r="1.8" />
          </g>
          <PL x={14.5} y={41} />
          <PR x={49.5} y={41} />
        </g>
      )
    case 'security':
      return (
        <g className="grip">
          <g className="shield">
            <path d="M26 31 L38 34 Q38 44 26 50 Q14 44 14 34 Z" fill="#3e8fe0" stroke="#2a6db3" strokeWidth=".8" />
            <path
              d="M20 40 L24.5 44.5 L32 36"
              stroke="#fff"
              strokeWidth="2"
              fill="none"
              strokeLinecap="round"
              strokeLinejoin="round"
            />
            <PL x={18} y={46} />
          </g>
          <g className="torch">
            <rect x="41" y="40" width="4.5" height="9" rx="1" fill="#3d4250" />
            <rect x="40" y="37" width="6.5" height="4" rx="1" fill="#8a8f9c" />
            <path d="M43.2 36 Q40.8 33 43.2 30.5 Q45.6 33 43.2 36 Z" fill="#f08a24" />
            <PR x={43.2} y={45} />
          </g>
        </g>
      )
    case 'integrity':
      return (
        <g className="broom grip">
          <path d="M33 31 L31 44" stroke="#8f5e2e" strokeWidth="2.2" strokeLinecap="round" />
          <path d="M22 44 L42 44 L47 51 L17 51 Z" fill="#d9a05b" stroke="#8f6a38" strokeWidth=".7" />
          <path
            d="M23 45 L21 50.5 M28 45 L27 50.5 M33 45 L33 50.5 M38 45 L39 50.5 M42 45 L45 50.5"
            stroke="#8f6a38"
            strokeWidth=".6"
          />
          <PL x={32.6} y={35} />
          <PR x={31.6} y={40.5} />
        </g>
      )
    case 'deps':
      return (
        <g className="grip" stroke="#8f6a38" strokeWidth=".7">
          <g className="box">
            <rect x="14" y="40" width="26" height="10" rx="1.2" fill="#c99a5b" />
            <path d="M14 43.5 L40 43.5" />
            <path d="M27 40 L27 43.5" stroke="#f3e2c0" strokeWidth="2" />
            <rect x="16" y="36" width="4" height="4" fill="#f5c542" />
            <rect x="22" y="35" width="4" height="5" fill="#3e8fe0" />
            <rect x="29" y="36.5" width="4" height="3.5" fill="#e5484d" />
            <PL x={18} y={47} />
          </g>
          <g className="loupe-d">
            <circle cx="42" cy="36" r="6.5" fill="#bfe6f5" fillOpacity=".45" stroke="#8a8f9c" strokeWidth="1.6" />
            <path d="M46.6 40.6 L51 46" stroke="#6b5a3f" strokeWidth="2.2" strokeLinecap="round" />
            <PR x={49} y={44} />
          </g>
        </g>
      )
    case 'recheck':
      return (
        <g className="grip" stroke="#3fae6a" fill="none" strokeLinecap="round" strokeLinejoin="round">
          <path d="M39 42 A7 7 0 1 1 36.5 36.6" strokeWidth="2" />
          <path d="M32.9 36.2 L36.5 36.6 L35.5 33.2" strokeWidth="1.8" />
          <PL x={25} y={43} />
          <PR x={39} y={43} />
        </g>
      )
    case 'design':
      return (
        <g className="grip">
          <path d="M25 49 L25 34 L40 49 Z" fill="#f5c542" stroke="#c99a1a" strokeWidth=".6" />
          <path d="M27.6 46 L27.6 40.4 L33.2 46 Z" fill="var(--panel, #fff)" />
          <PL x={24.5} y={42} />
          <PR x={36} y={48} />
        </g>
      )
    case 'prompts':
      return (
        <g className="sheets grip">
          <rect x="26" y="36" width="12" height="11" fill="#f3e6c8" stroke="#b89a68" strokeWidth=".5" />
          <rect x="25" y="35" width="14" height="2" rx="1" fill="#d9bf8c" />
          <rect x="25" y="45.5" width="14" height="2" rx="1" fill="#d9bf8c" />
          <path d="M28 39.5 L36 39.5 M28 41.5 L36 41.5 M28 43.5 L33 43.5" stroke="#b89a68" strokeWidth=".5" />
          <PL x={25} y={41} />
          <PR x={39} y={41} />
        </g>
      )
    case 'roadmap':
      return (
        <g className="map grip">
          <path
            d="M14 34 L23 31.8 L32 34 L41 31.8 L50 34 L50 49 L41 51.2 L32 49 L23 51.2 L14 49 Z"
            fill="#e6efd8"
            stroke="#9fb38a"
            strokeWidth=".6"
          />
          <path d="M23 31.8 L23 51.2 M32 34 L32 49 M41 31.8 L41 51.2" stroke="#9fb38a" strokeWidth=".6" />
          <path
            className="route"
            d="M18 46 Q23 38 28 43 Q33 47 38 40 Q41 36 45 38"
            stroke="#e5484d"
            strokeWidth="1.4"
            strokeDasharray="2.6 1.8"
            fill="none"
            strokeLinecap="round"
          />
          <path d="M43 35 L47 38 L43 41 Z" fill="#e5484d" />
          <PL x={14.5} y={48} />
          <PR x={49.5} y={48} />
        </g>
      )
  }
  return null
}

// The reviewer's magnifier: a paw on the lens rim, one on the handle.
export const Magnifier = () => (
  <g className="magnifier grip">
    <path d="M36 43.5 L46 49" stroke="#6b5a3f" strokeWidth="2.6" strokeLinecap="round" />
    <g className="lens">
      <circle cx="29" cy="39" r="8.5" fill="#bfe6f5" fillOpacity=".4" stroke="#8a8f9c" strokeWidth="2.2" />
      <path d="M23.6 36 Q25 32.8 28.6 32" stroke="#fff" strokeWidth="1.3" strokeLinecap="round" fill="none" />
    </g>
    <ellipse className="paw-l" cx="21.5" cy="43" rx="3.4" ry="2.6" fill="var(--cb)" stroke="#5e3b20" strokeWidth=".9" />
    <ellipse className="paw-r" cx="43" cy="47.4" rx="3.4" ry="2.6" fill="var(--cb)" stroke="#5e3b20" strokeWidth=".9" />
  </g>
)

// The writers' laptop with its own paws on the base; a rig with a pencil or a blueprint takes only the left one.
export const Laptop = ({ paws = 'both' }: { paws?: 'both' | 'left' }) => (
  <g className="laptop grip">
    <g className="lid">
      <rect x="14" y="31" width="36" height="16" rx="2.5" fill="#c9cdd6" className="dark:fill-[#3a3a46]" />
      <Bot className="screen" x={28.5} y={35.5} width={7} height={7} stroke="var(--accent)" />
      <path
        className="scr-ok"
        d="M26 39 L30.5 43.5 L38.5 34.5"
        stroke="var(--done)"
        strokeWidth="2.4"
        fill="none"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <g className="scr-bad">
        <rect x="14" y="31" width="36" height="16" rx="2.5" fill="#2f6fdb" />
        <path
          d="M19 36 L33 36 M19 39.5 L40 39.5 M19 43 L28 43"
          stroke="#cfe2f8"
          strokeWidth="1"
          strokeLinecap="round"
        />
      </g>
    </g>
    <rect x="7" y="46" width="50" height="5" rx="2" fill="#a9aeb9" className="dark:fill-[#2c2c36]" />
    <ellipse className="paw-l" cx="16" cy="47.5" rx="3.4" ry="2.3" {...PAW} />
    {paws === 'both' && <ellipse className="paw-r" cx="48" cy="47.5" rx="3.4" ry="2.3" {...PAW} />}
  </g>
)

// A sweat drop by the head, shown on fail.
const Drop = () => (
  <path
    className="drop"
    d="M47 15 Q49.5 19 47 20.5 Q44.5 19 47 15 Z"
    fill="#8fd3ec"
    stroke="#4a9fc4"
    strokeWidth=".5"
  />
)

// The cue under the critter pointing down at the your-move row, shown on you.
const Point = () => (
  <path
    className="point"
    d="M50 47 L53 50 L56 47 M50 51 L53 54 L56 51"
    stroke="var(--you)"
    strokeWidth="1.4"
    fill="none"
    strokeLinecap="round"
    strokeLinejoin="round"
  />
)

// A sparkle over the shoulder, shown on done.
const Sparkle = ({ x = 50, y = 10 }: { x?: number; y?: number }) => (
  <path
    className="sparkle"
    d={`M${x} ${y - 4} L${x + 1} ${y - 1} L${x + 4} ${y} L${x + 1} ${y + 1} L${x} ${y + 4} L${x - 1} ${y + 1} L${x - 4} ${y} L${x - 1} ${y - 1} Z`}
    fill="var(--done)"
  />
)

// The cues every posed rig shares: a sparkle on done, a sweat drop on fail, the your-move arrows on you.
export const Cues = () => (
  <>
    <Sparkle />
    <Drop />
    <Point />
  </>
)

// The editor's pencil trail across the screen.
export const Scribble = () => (
  <path
    className="scribble"
    d="M17 36 Q19 34.5 21 36 T25 36 M17 40 L26 40 M17 43.5 L23 43.5"
    stroke="var(--work)"
    strokeWidth="1.2"
    fill="none"
    strokeLinecap="round"
  />
)

// The coder's lines of code on the screen.
export const Code = () => (
  <g className="code" fill="var(--work)">
    <rect className="ln l0" x="16" y="34" width="8" height="1.6" rx=".8" />
    <rect className="ln l1" x="19" y="38" width="6" height="1.6" rx=".8" />
    <rect className="ln l2" x="16" y="42" width="9" height="1.6" rx=".8" />
  </g>
)

// The worker's music notes off the headphones.
export const Notes = () => (
  <g className="notes" fill="var(--work)" stroke="var(--work)" strokeWidth=".8">
    {[
      [51, 17],
      [6, 19],
      [55, 11],
    ].map(([x = 0, y = 0], n) => (
      <g key={n} className={'note n' + n}>
        <ellipse cx={x} cy={y} rx="1.8" ry="1.3" stroke="none" />
        <path
          d={`M${x + 1.6} ${y - 0.4} L${x + 1.6} ${y - 6} L${x + 4} ${y - 4.5}`}
          fill="none"
          strokeLinecap="round"
        />
      </g>
    ))}
  </g>
)

// The planner's checklist ticks on the screen.
export const Ticks = () => (
  <g className="ticks" stroke="var(--done)" fill="none" strokeWidth="1.3" strokeLinecap="round" strokeLinejoin="round">
    {[35, 39.5, 44].map((y, n) => (
      <g key={n} className={'tk k' + n}>
        <path d={`M16 ${y} L18 ${y + 2} L21 ${y - 2.5}`} />
        <path d={`M23 ${y} L27 ${y}`} stroke="var(--work)" strokeWidth=".8" />
      </g>
    ))}
  </g>
)

// The mouse's pointer on the screen.
export const Arrow = () => (
  <path
    className="arrow"
    d="M17 33.5 L17 41 L19.2 39 L20.8 42.4 L22.2 41.7 L20.6 38.4 L23.5 38.2 Z"
    fill="#fff"
    stroke="#24304d"
    strokeWidth=".6"
    strokeLinejoin="round"
  />
)

// The writers' keycaps light up while they type; `work` is the job's own detail.
export function WriterProps({ work }: { work?: ReactNode }) {
  return (
    <>
      {work}
      <g className="keys" fill="var(--work)">
        <rect className="key k0" x="20" y="47.6" width="4" height="1.8" rx=".6" />
        <rect className="key k1" x="30" y="47.6" width="4" height="1.8" rx=".6" />
        <rect className="key k2" x="40" y="47.6" width="4" height="1.8" rx=".6" />
      </g>
      <Cues />
    </>
  )
}

// A chat's speech bubble with three dots by the head, shown while it talks.
export function ChatProps() {
  return (
    <>
      <g className="talk">
        <rect
          x="46"
          y="4"
          width="15"
          height="9"
          rx="3"
          fill="var(--raised, #fff)"
          stroke="var(--work)"
          strokeWidth=".8"
        />
        <circle className="tdot t0" cx="50.5" cy="8.5" r="1" fill="var(--work)" />
        <circle className="tdot t1" cx="53.5" cy="8.5" r="1" fill="var(--work)" />
        <circle className="tdot t2" cx="56.5" cy="8.5" r="1" fill="var(--work)" />
      </g>
      <Cues />
    </>
  )
}

// A glint across the review magnifier's lens while it looks.
export function ReviewProps() {
  return (
    <>
      <path className="glint" d="M33 35 L34 37 L36 38 L34 39 L33 41 L32 39 L30 38 L32 37 Z" fill="#fff" />
      <Cues />
    </>
  )
}

// Signal arcs off the rollout's antenna while it transmits.
export function RolloutProps() {
  return (
    <>
      <g className="signal" stroke="var(--work)" strokeWidth="1.1" fill="none" strokeLinecap="round">
        <path className="arc a0" d="M41.5 25 Q43.5 27 41.5 29" />
        <path className="arc a1" d="M44.5 22.5 Q48 27 44.5 31.5" />
      </g>
      <Cues />
    </>
  )
}

// A warm circle of light round the scout's lantern, under it.
export function ScoutProps() {
  return (
    <>
      <circle className="glow" cx="32" cy="42" r="14" fill="#ffd87a" fillOpacity=".35" />
      <Cues />
    </>
  )
}

// The mark the user's stamp leaves under it.
export function UserProps() {
  return (
    <>
      <rect className="imprint" x="38" y="51.2" width="13" height="1.6" rx=".6" fill="#e5484d" />
      <Cues />
    </>
  )
}

// The steward's beaver: the drill enters a hole in a mound and dirt flies off it while it works, smoke rises off the toppled drill when it fails.
export function BeaverProps() {
  return (
    <>
      <g className="ground">
        <path
          d="M7 58 Q11 53.5 21 54 Q32 51.5 43 54 Q53 53.5 57 58 Q32 62 7 58 Z"
          fill="#8a5a33"
          stroke="#c08a52"
          strokeWidth=".8"
        />
        <ellipse cx="32" cy="55.5" rx="6.5" ry="1.9" fill="#3e2817" />
      </g>
      <g className="dirt" fill="#c9925a">
        <path className="dirt-c c0" d="M25.5 52.5 L29 51.5 L30.8 54.5 L28 56.8 L25.3 55.3 Z" />
        <path className="dirt-c c1" d="M34 51.8 L37.8 52.3 L38.8 55.3 L35.6 56.6 L33.4 54.5 Z" />
        <path className="dirt-c c2" d="M27 51.5 L30.5 52 L30 55 L26.8 54.6 Z" fill="#a86f3c" />
        <path className="dirt-c c3" d="M33.5 52.5 L36.8 51.4 L37.6 54.6 L34.4 55.6 Z" fill="#a86f3c" />
        <path className="dirt-c c4" d="M26 53.5 L29.5 53 L28.6 56.4 Z" />
        <path className="dirt-c c5" d="M35 53 L38.4 54 L36 56.6 Z" fill="#a86f3c" />
      </g>
      <g className="smoke" fill="#c9ced8">
        <circle className="puff s0" cx="18" cy="44" r="3.2" />
        <circle className="puff s1" cx="22" cy="42" r="2.6" />
        <circle className="puff s2" cx="14" cy="45" r="2.2" />
      </g>
      <Sparkle />
      <Drop />
      <Point />
    </>
  )
}

// The broom's dust, the binoculars' glints, the palette's dabs: shown while they work.
export const Dust = () => (
  <g className="dust" fill="#c9b79a">
    <circle cx="14" cy="50" r="1.2" />
    <circle cx="19" cy="51" r="1" />
    <circle cx="24" cy="50.5" r="1.3" />
  </g>
)

export const Glints = () => (
  <g className="binoc-glint" stroke="#fff" strokeWidth=".9" strokeLinecap="round">
    <path d="M18 37 L20 35 M45 37 L47 35 M22 49 L22 51" />
  </g>
)

export const Dabs = () => (
  <g className="dab">
    <circle cx="51" cy="52" r="1.4" fill="#e5484d" />
    <circle cx="55" cy="50" r="1.2" fill="#3e8fe0" />
    <circle cx="53" cy="55" r="1" fill="#f5c542" />
  </g>
)

// The area critters' cues; `work` is the detail of the job's pose.
export function AreaProps({ work }: { work?: ReactNode }) {
  return (
    <>
      {work}
      <Sparkle />
      <Drop />
      <Point />
    </>
  )
}

// One side of the pelican's bow wave: two foam crests rolling outwards and the drops they throw up.
const BowWave = ({ mirror }: { mirror?: boolean }) => (
  <g transform={mirror ? 'matrix(-1 0 0 1 64 0)' : undefined}>
    {[0, 1].map(n => (
      <g key={n} className={'waves w' + n}>
        <path
          d={
            n
              ? 'M-6 58 Q-5 51 1 50.5 Q6 50.5 5 54.5 Q8 53 11 58 Z'
              : 'M2 58 Q3 48 11 47.5 Q17 47.5 15.5 52.5 Q18.5 52 20 58 Z'
          }
          fill={n ? '#4a9fc4' : '#3d7ea8'}
        />
        <path
          d={n ? 'M-5 54 Q-3 50.5 1 50.5 Q6 50.5 5 54.5' : 'M3.5 52.5 Q6 47.5 11 47.5 Q17 47.5 15.5 52.5'}
          stroke="#e3f6fd"
          strokeWidth="1.6"
          fill="none"
          strokeLinecap="round"
        />
      </g>
    ))}
    <g fill="#8fd3ec" stroke="#4a9fc4" strokeWidth=".4">
      <path className="splash p0" d="M5 40 Q7.4 44 5 45.2 Q2.6 44 5 40 Z" />
      <path className="splash p1" d="M-1 45 Q0.8 48 -1 49 Q-2.8 48 -1 45 Z" />
      <path className="splash p2" d="M10 45.5 Q11.6 48 10 49 Q8.4 48 10 45.5 Z" />
    </g>
  </g>
)

// The foreman's pelican: bow waves and splashes beside the helm while it steers.
export function PelicanProps() {
  return (
    <>
      <BowWave />
      <BowWave mirror />
      <Sparkle />
      <Drop />
      <Point />
    </>
  )
}

// The inspector's chameleon: a scan line over its eyes while it reads.
export function ChameleonProps() {
  return (
    <>
      <path className="scan" d="M20 21 L44 21" stroke="var(--work)" strokeWidth=".6" opacity=".7" />
      <Sparkle />
      <Drop />
      <Point />
    </>
  )
}

// patrol's robot: a torso with a panel of three lights the pose colours, in place of the laptop the others hold.
export function PatrolTorso({ c, lights = true }: { c: Coat; lights?: boolean }) {
  return (
    <g className="torso">
      <rect x="23" y="44.5" width="5" height="5" rx="1.5" fill={c.dark} />
      <rect x="36" y="44.5" width="5" height="5" rx="1.5" fill={c.dark} />
      <rect x="20.5" y="30.5" width="23" height="16" rx="5" fill={c.body} />
      <rect x="25" y="35" width="14" height="7" rx="2.5" fill={c.dark} />
      {lights ? (
        <g className="lights">
          <circle className="light l1" cx="28.5" cy="38.5" r="1.25" />
          <circle className="light l2" cx="32" cy="38.5" r="1.25" />
          <circle className="light l3" cx="35.5" cy="38.5" r="1.25" />
        </g>
      ) : (
        <g className="prompt" fill="none" stroke="var(--work)" strokeWidth="1" strokeLinecap="round">
          <path d="M27 36.8 L29.4 38.5 L27 40.2" strokeLinejoin="round" />
          <rect className="caret" x="31" y="39.6" width="4" height="1.2" rx=".4" fill="var(--work)" stroke="none" />
        </g>
      )}
    </g>
  )
}

// What patrol sends while it works: zeros and ones rising off its panel.
export function PatrolBits() {
  return (
    <g className="bits" fontSize="7.5" fontWeight="800" fontFamily="ui-monospace, monospace" fill="var(--work)">
      {['1', '0', '1', '0', '1'].map((d, n) => (
        <text key={n} className={'bit b' + n} x={[47, 53, 44, 56, 50][n]} y="36">
          {d}
        </text>
      ))}
    </g>
  )
}

// What stands round the robot by pose: the charging pad and its cable, the sparks of a broken antenna, the dots of a wait.
export function PatrolProps() {
  return (
    <>
      <g className="dock">
        <rect x="15" y="49" width="34" height="3.5" rx="1.75" fill="#3a3f4d" />
        <rect x="27" y="49.6" width="10" height="1.2" rx=".6" fill="var(--done)" className="dock-led" />
        <path d="M49 51 Q55 51 56 55" stroke="#3a3f4d" strokeWidth="1.4" fill="none" strokeLinecap="round" />
      </g>
      <g className="sparks" stroke="var(--gold)" strokeWidth="1.1" fill="none" strokeLinecap="round">
        <path d="M27 3 L25.5 1.5 M37 3 L38.5 1.2 M36.5 6.5 L39 7" />
      </g>
      <g className="loader">
        <circle cx="52" cy="8" r="6" fill="var(--raised, #2a2d38)" stroke="var(--gold)" strokeWidth=".8" />
        <circle className="dot d0" cx="49.4" cy="8" r="1" fill="var(--gold)" />
        <circle className="dot d1" cx="52" cy="8" r="1" fill="var(--gold)" />
        <circle className="dot d2" cx="54.6" cy="8" r="1" fill="var(--gold)" />
      </g>
    </>
  )
}

// Jointed arms from the shoulders, each turning about its shoulder by pose.
export function PatrolLimbs({ c }: { c: Coat }) {
  return (
    <>
      <g className="arm arm-l">
        <rect x="16.5" y="32" width="4.2" height="11" rx="2.1" fill={c.dark} />
        <circle className="hand" cx="18.6" cy="44" r="2.4" fill={c.lb ?? c.body} />
      </g>
      <g className="arm arm-r">
        <rect x="43.3" y="32" width="4.2" height="11" rx="2.1" fill={c.dark} />
        <circle className="hand h2" cx="45.4" cy="44" r="2.4" fill={c.lb ?? c.body} />
      </g>
    </>
  )
}
