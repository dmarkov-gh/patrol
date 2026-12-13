import type { ReactNode } from 'react'

import { Bot } from 'lucide-react'

import type { Coat } from './species'

// The steward's drill across both paws, auger to the right; at work it turns to point down. Its pose rules key on `drill` and `bit`.
export const Drill = () => (
  <g className="drill">
    <rect x="13" y="40" width="8" height="5" rx="2" fill="#3d4250" />
    <rect x="20" y="37.5" width="19" height="9" rx="2.5" fill="#f08a24" stroke="#b5600f" strokeWidth=".7" />
    <rect x="25" y="46" width="5" height="5" rx="1.2" fill="#3d4250" />
    <rect x="38" y="39.5" width="4" height="5" fill="#8a8f9c" />
    <g className="bit" stroke="#a9aeb9" strokeWidth="2.6" strokeDasharray="2.4 1.8" fill="none">
      <path d="M42 42 L55 42" />
    </g>
    <path d="M55 40.4 L59 42 L55 43.6 Z" fill="#8a8f9c" />
  </g>
)

export const Palette = () => (
  <g className="palette">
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
  </g>
)

export const Brush = () => (
  <g className="brush" transform="rotate(32 47 41)">
    <rect x="45.5" y="31" width="3" height="13" rx="1.5" fill="#d9a05b" />
    <rect x="45.2" y="43.5" width="3.6" height="3" fill="#b9bec9" />
    <path d="M45.2 46.5 L48.8 46.5 Q48.8 50.5 47 52 Q45.2 50.5 45.2 46.5 Z" fill="#3e8fe0" />
  </g>
)

export const Blueprint = () => (
  <g transform="rotate(28 51 40)">
    <rect x="48.5" y="32" width="5" height="15" rx="2.5" fill="#3d7cc9" />
    <ellipse cx="51" cy="32.4" rx="2.5" ry="1.1" fill="#9cc3ef" />
    <path d="M49.6 36 L52.4 36 M49.6 39 L52.4 39 M49.6 42 L52.4 42" stroke="#cfe2f8" strokeWidth=".5" />
  </g>
)

export const Pencil = () => (
  <g transform="rotate(-50 13 43)">
    <rect x="8" y="41.7" width="9.5" height="2.6" fill="#d9473f" />
    <rect x="6.6" y="41.7" width="1.6" height="2.6" fill="#f2a3b0" />
    <path d="M17.5 41.7 L20.6 43 L17.5 44.3 Z" fill="#f1d2a6" />
    <path d="M19.8 42.6 L20.6 43 L19.8 43.4 Z" fill="#333" />
  </g>
)

export const Coffee = () => (
  <g className="coffee" stroke="#b9b0a0" fill="none" strokeLinecap="round">
    <rect x="17" y="37" width="13" height="11" rx="2" fill="#e8e2d6" strokeWidth=".8" />
    <path d="M30 39 q5 0 5 3.5 q0 3.5 -5 3.5" strokeWidth="1.6" />
    <path className="steam" d="M21 35 q-1.6 -2 0 -4 M25.5 35 q-1.6 -2 0 -4" strokeWidth="1" opacity=".7" />
  </g>
)

// The user's rubber stamp.
export const Stamp = () => (
  <g className="stamp">
    <rect x="41" y="31" width="5" height="5" rx="2.5" fill="#8f5e2e" />
    <rect x="42.6" y="35" width="1.8" height="7" fill="#6b4423" />
    <rect x="38.5" y="41.5" width="12" height="4" rx="1" fill="#b07a3f" />
    <rect x="37.5" y="46.5" width="14" height="3.5" rx="1" fill="#e5484d" />
  </g>
)

// The foreman's helm in both paws, over the waves.
export const Helm = () => (
  <g className="helm">
    <g stroke="#8f5e2e" strokeLinecap="round">
      <path d="M32 31 L32 51 M22 41 L42 41 M25 34 L39 48 M39 34 L25 48" strokeWidth="1.8" />
      <circle cx="32" cy="41" r="7" fill="none" stroke="#b07a3f" strokeWidth="2.2" />
      <circle cx="32" cy="41" r="2" fill="#f5c542" strokeWidth=".6" />
    </g>
  </g>
)

// The inspector's loupe: a brass ring on a short handle.
export const Loupe = () => (
  <g>
    <path d="M34 43 L21 48.5" stroke="#6b5a3f" strokeWidth="2.6" strokeLinecap="round" />
    <circle cx="40" cy="38" r="7.2" fill="#bfe6f5" fillOpacity=".4" stroke="#b08a3a" strokeWidth="2.2" />
    <path d="M36.4 35 Q37.6 33 40 32.6" stroke="#fff" strokeWidth="1.1" strokeLinecap="round" fill="none" />
  </g>
)

export const Clipboard = () => (
  <g className="clipboard">
    <rect x="22" y="31" width="20" height="19" rx="2" fill="#c99a5b" />
    <rect x="24" y="34" width="16" height="14" fill="#fbf7ee" />
    <rect x="28" y="29.5" width="8" height="4" rx="1" fill="#8a8f9c" />
    <g stroke="#3fae6a" strokeWidth="1.1" fill="none" strokeLinecap="round" strokeLinejoin="round">
      <path d="M25.4 37.6 L26.6 38.8 L28.4 36.6 M25.4 41.6 L26.6 42.8 L28.4 40.6 M25.4 45.6 L26.6 46.8 L28.4 44.6" />
    </g>
    <path d="M30.4 37.8 L38 37.8 M30.4 41.8 L38 41.8 M30.4 45.8 L35.5 45.8" stroke="#9aa0ac" strokeWidth=".8" />
  </g>
)

export const BugNet = () => (
  <g className="net">
    <path d="M39 43 L17 50" stroke="#8f5e2e" strokeWidth="2.2" strokeLinecap="round" />
    <circle cx="44" cy="38" r="7" fill="#e3f1ea" fillOpacity=".55" stroke="#6b7a70" strokeWidth="1.6" />
    <path d="M38 35 L50 41 M38 41 L50 35 M44 31 L44 45" stroke="#9fb3a7" strokeWidth=".6" />
  </g>
)

export const TapeMeasure = () => (
  <g className="tape">
    <rect x="14" y="46" width="36" height="4.2" rx="1" fill="#f5e08a" stroke="#c99a1a" strokeWidth=".6" />
    <path
      d="M17 46 L17 48 M21 46 L21 48.4 M25 46 L25 48 M29 46 L29 48.4 M35 46 L35 48 M39 46 L39 48.4 M43 46 L43 48 M47 46 L47 48.4"
      stroke="#8f6a1a"
      strokeWidth=".6"
    />
    <circle cx="32" cy="40" r="8" fill="#f5c542" stroke="#c99a1a" strokeWidth="1" />
    <circle cx="32" cy="40" r="3" fill="var(--panel, #fff)" stroke="#c99a1a" strokeWidth=".8" />
  </g>
)

export const Binoculars = () => (
  <g className="binoc">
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
  </g>
)

export const Lantern = () => (
  <g className="lantern">
    <path d="M25 35 Q32 27 39 35" stroke="#8a8f9c" strokeWidth="1.4" fill="none" />
    <rect x="22" y="34.5" width="20" height="3" rx="1" fill="#5a4a3a" />
    <rect x="23.5" y="37.5" width="17" height="10" fill="#ffd87a" fillOpacity=".75" stroke="#5a4a3a" strokeWidth=".8" />
    <path d="M32 46 Q28.8 42.5 32 38.6 Q35.2 42.5 32 46 Z" fill="#f08a24" />
    <path d="M28 37.5 L28 47.5 M36 37.5 L36 47.5" stroke="#5a4a3a" strokeWidth=".6" />
    <rect x="22" y="47.5" width="20" height="3" rx="1" fill="#5a4a3a" />
  </g>
)

export const WalkieTalkie = () => (
  <g className="walkie">
    <rect x="37" y="26" width="2.4" height="8" rx="1.2" fill="#2e323d" />
    <rect x="25" y="33" width="15" height="17" rx="2.5" fill="#3d4250" />
    <path d="M28 36.5 L37 36.5 M28 38.5 L37 38.5 M28 40.5 L37 40.5" stroke="#6b7180" strokeWidth=".8" />
    <rect x="28" y="43" width="9" height="3" rx=".8" fill="#3fae6a" />
    <circle cx="29" cy="48" r="1" fill="#e5484d" />
  </g>
)

// The sage's scroll, held where the others' laptops sit; `paw-l` keeps the busy bob.
export const Scroll = () => (
  <g className="paw-l scroll">
    <rect x="18" y="38" width="28" height="12" fill="#f3e6c8" stroke="#b89a68" strokeWidth=".6" />
    <ellipse cx="18" cy="44" rx="2.6" ry="6" fill="#d9bf8c" stroke="#b89a68" strokeWidth=".6" />
    <ellipse cx="46" cy="44" rx="2.6" ry="6" fill="#d9bf8c" stroke="#b89a68" strokeWidth=".6" />
    <path d="M22 41.5 L42 41.5 M22 44 L42 44 M22 46.5 L36 46.5" stroke="#b89a68" strokeWidth=".7" />
    <rect x="30" y="38" width="4" height="12" fill="#6d4ba8" />
  </g>
)

const DUTY_TOOLS = [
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

// Each area's critter holds its own tool, named by its critter name; a name without one takes `fallback`.
export function DutyTool({ name, fallback }: { name: string; fallback?: string }) {
  switch (DUTY_TOOLS.includes(name) ? name : (fallback ?? name)) {
    case 'debriefs':
      return (
        <g stroke="#8a8f9c" strokeWidth=".7">
          <path d="M7 41 L9 37 L17 37 L19 41 L19 46 L7 46 Z" fill="#e3e6ec" />
          <path d="M7 41 L11 41 L12 42.6 L14 42.6 L15 41 L19 41" fill="none" />
        </g>
      )
    case 'audit':
      return (
        <g>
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
          </g>
        </g>
      )
    case 'lesson':
      return (
        <g>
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
        </g>
      )
    case 'security':
      return (
        <g>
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
          </g>
          <g className="torch">
            <rect x="41" y="40" width="4.5" height="9" rx="1" fill="#3d4250" />
            <rect x="40" y="37" width="6.5" height="4" rx="1" fill="#8a8f9c" />
            <path d="M43.2 36 Q40.8 33 43.2 30.5 Q45.6 33 43.2 36 Z" fill="#f08a24" />
          </g>
        </g>
      )
    case 'integrity':
      return (
        <g className="broom">
          <path d="M33 31 L31 44" stroke="#8f5e2e" strokeWidth="2.2" strokeLinecap="round" />
          <path d="M22 44 L42 44 L47 51 L17 51 Z" fill="#d9a05b" stroke="#8f6a38" strokeWidth=".7" />
          <path
            d="M23 45 L21 50.5 M28 45 L27 50.5 M33 45 L33 50.5 M38 45 L39 50.5 M42 45 L45 50.5"
            stroke="#8f6a38"
            strokeWidth=".6"
          />
        </g>
      )
    case 'deps':
      return (
        <g stroke="#8f6a38" strokeWidth=".7">
          <g className="box">
            <rect x="14" y="40" width="26" height="10" rx="1.2" fill="#c99a5b" />
            <path d="M14 43.5 L40 43.5" />
            <path d="M27 40 L27 43.5" stroke="#f3e2c0" strokeWidth="2" />
            <rect x="16" y="36" width="4" height="4" fill="#f5c542" />
            <rect x="22" y="35" width="4" height="5" fill="#3e8fe0" />
            <rect x="29" y="36.5" width="4" height="3.5" fill="#e5484d" />
          </g>
          <g className="loupe-d">
            <circle cx="42" cy="36" r="6.5" fill="#bfe6f5" fillOpacity=".45" stroke="#8a8f9c" strokeWidth="1.6" />
            <path d="M46.6 40.6 L51 46" stroke="#6b5a3f" strokeWidth="2.2" strokeLinecap="round" />
          </g>
        </g>
      )
    case 'recheck':
      return (
        <g stroke="#3fae6a" fill="none" strokeLinecap="round" strokeLinejoin="round">
          <path d="M17.5 41 A4.8 4.8 0 1 1 15.6 37.2" strokeWidth="1.6" />
          <path d="M14.2 35.6 L16.4 37.2 L14.6 39.2" strokeWidth="1.4" />
        </g>
      )
    case 'design':
      return (
        <g>
          <path d="M7.5 46.5 L7.5 35.5 L18.5 46.5 Z" fill="#f5c542" stroke="#c99a1a" strokeWidth=".6" />
          <path d="M9.6 44 L9.6 40.6 L13 44 Z" fill="var(--panel, #fff)" />
        </g>
      )
    case 'prompts':
      return (
        <g className="sheets">
          <rect x="8.5" y="36" width="9" height="10.5" fill="#f3e6c8" stroke="#b89a68" strokeWidth=".5" />
          <rect x="7.5" y="35" width="11" height="2" rx="1" fill="#d9bf8c" />
          <rect x="7.5" y="45.5" width="11" height="2" rx="1" fill="#d9bf8c" />
          <path d="M10 39.5 L16 39.5 M10 41.5 L16 41.5 M10 43.5 L14 43.5" stroke="#b89a68" strokeWidth=".5" />
        </g>
      )
    case 'roadmap':
      return (
        <g className="map">
          <path
            d="M14 34 L23 31.8 L32 34 L41 31.8 L50 34 L50 49 L41 51.2 L32 49 L23 51.2 L14 49 Z"
            fill="#e6efd8"
            stroke="#9fb38a"
            strokeWidth=".6"
          />
          <path d="M23 31.8 L23 51.2 M32 34 L32 49 M41 31.8 L41 51.2" stroke="#9fb38a" strokeWidth=".6" />
          <path
            d="M18 46 Q23 38 28 43 Q33 47 38 40 Q41 36 45 38"
            stroke="#e5484d"
            strokeWidth="1.4"
            strokeDasharray="2.6 1.8"
            fill="none"
            strokeLinecap="round"
          />
          <path d="M43 35 L47 38 L43 41 Z" fill="#e5484d" />
        </g>
      )
  }
  return null
}

// The reviewer's magnifier, lens over the left paw and handle to the right.
export const Magnifier = () => (
  <g className="magnifier">
    <path d="M36 43.5 L46 49" stroke="#6b5a3f" strokeWidth="2.6" strokeLinecap="round" />
    <circle cx="29" cy="39" r="8.5" fill="#bfe6f5" fillOpacity=".4" stroke="#8a8f9c" strokeWidth="2.2" />
    <path d="M23.6 36 Q25 32.8 28.6 32" stroke="#fff" strokeWidth="1.3" strokeLinecap="round" fill="none" />
  </g>
)

export const Laptop = () => (
  <g className="laptop">
    <rect x="14" y="31" width="36" height="16" rx="2.5" fill="#c9cdd6" className="dark:fill-[#3a3a46]" />
    <Bot className="screen" x={28.5} y={35.5} width={7} height={7} stroke="var(--accent)" />
    <rect x="7" y="46" width="50" height="5" rx="2" fill="#a9aeb9" className="dark:fill-[#2c2c36]" />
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

// The writers' keys (planner, coder, architect, editor): three keycaps on the laptop base light up while it types.
export function WriterProps() {
  return (
    <>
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

// A ball of yarn at the kitten's paw.
export function KittenProps() {
  return (
    <>
      <g className="yarn">
        <circle cx="49" cy="48" r="3.6" fill="#e5484d" />
        <path d="M46.5 46 Q49 49 51.5 47 M46.4 48.8 Q49 51 52 49.5" stroke="#b83238" strokeWidth=".6" fill="none" />
      </g>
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

// The steward's beaver: the drill enters a patch of ground and dirt flies off it while it works, smoke rises off the drill when it fails.
export function BeaverProps() {
  return (
    <>
      <ellipse className="ground" cx="32" cy="55.5" rx="10" ry="2.4" fill="#7a5230" />
      <g className="dirt" fill="#7a5230">
        <circle className="dirt-c c0" cx="31" cy="53" r="1.3" />
        <circle className="dirt-c c1" cx="33" cy="52.5" r="1.1" />
        <circle className="dirt-c c2" cx="32" cy="53.5" r="1.2" />
      </g>
      <g className="smoke" fill="#c9ced8">
        <circle className="puff s0" cx="27" cy="42" r="2.8" />
        <circle className="puff s1" cx="31" cy="42" r="2.3" />
        <circle className="puff s2" cx="23" cy="42" r="2" />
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

// The foreman's pelican: waves under the helm while it steers.
export function PelicanProps() {
  return (
    <>
      <path
        className="waves"
        d="M3 52 Q5.5 50 8 52 T13 52 T18 52 T23 52"
        stroke="#4a9fc4"
        strokeWidth="1.1"
        fill="none"
        strokeLinecap="round"
      />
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
      {lights && (
        <g className="lights">
          <circle className="light l1" cx="28.5" cy="38.5" r="1.25" />
          <circle className="light l2" cx="32" cy="38.5" r="1.25" />
          <circle className="light l3" cx="35.5" cy="38.5" r="1.25" />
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
        <circle cx="18.6" cy="44" r="2.4" fill={c.lb ?? c.body} />
      </g>
      <g className="arm arm-r">
        <rect x="43.3" y="32" width="4.2" height="11" rx="2.1" fill={c.dark} />
        <circle cx="45.4" cy="44" r="2.4" fill={c.lb ?? c.body} />
      </g>
    </>
  )
}
