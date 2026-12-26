import type { ReactNode } from 'react'

import type { Box } from './species'

// A hat with its drawn extent, which the head crop fits with the species' head.
export type Hat = { draw: (name: string) => ReactNode; box: Box }

// The planner's captain cap.
function CaptainHat() {
  return (
    <g className="captain">
      <path d="M19.5 11 Q19 4.8 32 4.5 Q45 4.8 44.5 11 Z" fill="#f3f4f7" stroke="#c5c9d3" strokeWidth=".6" />
      <rect x="20.5" y="9.6" width="23" height="3.2" rx="1" fill="#24304d" />
      <path d="M21.5 12.6 Q32 17.4 42.5 12.6 Q32 14.6 21.5 12.6 Z" fill="#141a2b" />
      <circle className="badge" cx="32" cy="10.6" r="1.7" fill="#f5c542" stroke="#d9a520" strokeWidth=".4" />
    </g>
  )
}

// The coder's and worker's headphones: the band and each cup move on their own.
function Headphones() {
  return (
    <g>
      <path
        className="hp-band"
        d="M17.5 22 Q16.5 5.5 32 5.5 Q47.5 5.5 46.5 22"
        stroke="#5b6274"
        strokeWidth="2.4"
        fill="none"
      />
      <g className="hp-cup cup-l">
        <rect x="13.6" y="17" width="6.4" height="10" rx="2.6" fill="#5b6274" />
        <rect className="led" x="14.8" y="19.5" width="1.6" height="5" rx=".8" fill="var(--accent)" />
      </g>
      <g className="hp-cup cup-r">
        <rect x="44" y="17" width="6.4" height="10" rx="2.6" fill="#5b6274" />
        <rect className="led" x="47.6" y="19.5" width="1.6" height="5" rx=".8" fill="var(--accent)" />
      </g>
    </g>
  )
}

function ChatCap() {
  return (
    <g className="chatcap">
      <path d="M19.5 12.5 Q19 4.2 32 4.2 Q45 4.2 44.5 12.5 Z" fill="#3d7fd6" />
      <path className="cbrim" d="M30 12.5 Q42 10.6 50 12.6 Q50 14.4 44 14.2 L30 14 Z" fill="#2b5fa8" />
      <path
        d="M26 6.8 H38 Q39 6.8 39 7.8 V10 Q39 11 38 11 H33 L30.5 13 V11 H26 Q25 11 25 10 V7.8 Q25 6.8 26 6.8 Z"
        fill="#fff"
      />
    </g>
  )
}

// A rollout's orange hard hat: the red top is its `beacon`, the white stripe its `hstripe`.
function RolloutHat() {
  return (
    <g className="rhat">
      <path d="M19 12 Q18.5 5.6 32 5.4 Q45.5 5.6 45 12 Z" fill="#f08a24" stroke="#c76a12" strokeWidth=".5" />
      <rect x="18" y="10.8" width="28" height="3" rx="1.4" fill="#f08a24" stroke="#c76a12" strokeWidth=".5" />
      <path className="hstripe" d="M20.5 9 Q32 6.4 43.5 9 L43.2 10.4 Q32 8 20.8 10.4 Z" fill="#fff" />
      <path className="beacon" d="M29.5 5.6 Q29.5 2.8 32 2.8 Q34.5 2.8 34.5 5.6 Z" fill="#e0394b" />
    </g>
  )
}

// The monkey's helmet and its `lamp`.
function MonkeyHelmet() {
  return (
    <g className="mhelmet">
      <path d="M20 12 Q20 3.8 32 3.8 Q44 3.8 44 12 Z" fill="#f5c542" stroke="#d9a520" strokeWidth=".6" />
      <rect x="17.5" y="11.2" width="29" height="2.8" rx="1.4" fill="#e9b52c" stroke="#d9a520" strokeWidth=".5" />
      <path d="M32 4 L32 11.2" stroke="#d9a520" strokeWidth="1.4" />
      <circle className="lamp" cx="32" cy="7.6" r="1.5" fill="#fff6c8" stroke="#d9a520" strokeWidth=".5" />
    </g>
  )
}

// The designer's beret and its `pom`.
function Beret() {
  return (
    <g className="beret" fill="#c0394b">
      <path d="M18.5 12.5 Q19 4.5 32 4.6 Q45.5 4.8 46 11 Q39 9 32 9.6 Q24 10.2 18.5 12.5 Z" />
      <circle className="pom" cx="33" cy="4.6" r="1.3" />
    </g>
  )
}

// The steward's yellow hard hat; its pose rules key on `hardhat`.
export function HardHat() {
  return (
    <g className="hardhat">
      <path d="M19.5 14 Q19.5 3.2 32 3.2 Q44.5 3.2 44.5 14 Z" fill="#f5c542" stroke="#d9a520" strokeWidth=".6" />
      <path d="M32 3.4 L32 13.6" stroke="#d9a520" strokeWidth="1.6" />
      <rect x="16.5" y="12.6" width="31" height="2.8" rx="1.4" fill="#e9b52c" stroke="#d9a520" strokeWidth=".5" />
    </g>
  )
}

// A review's deerstalker; its pose rules key on `stalker` and the two `flap`s.
function Deerstalker() {
  return (
    <g className="stalker">
      <path
        d="M21 14.5 Q20.5 3.8 32 3.8 Q43.5 3.8 43 14.5 Q32 11.2 21 14.5 Z"
        fill="#8b6f47"
        stroke="#5e4a33"
        strokeWidth=".6"
      />
      <path
        d="M25.5 6.5 Q25 10 24.5 12.4 M38.5 6.5 Q39 10 39.5 12.4 M32 3.9 L32 11.6"
        stroke="#5e4a33"
        strokeWidth=".7"
        fill="none"
        opacity=".6"
      />
      <path
        d="M23 13.2 Q32 10.6 41 13.2 L42.6 15.6 Q32 12.8 21.4 15.6 Z"
        fill="#a98a5c"
        stroke="#5e4a33"
        strokeWidth=".5"
      />
      <circle cx="32" cy="3.6" r="1.4" fill="#5e4a33" />
      <path
        className="flap flap-l"
        d="M22.6 14 Q20.8 14.6 21.6 15.6 L24.4 14.8 Z"
        fill="#8b6f47"
        stroke="#5e4a33"
        strokeWidth=".5"
      />
      <path
        className="flap flap-r"
        d="M41.4 14 Q43.2 14.6 42.4 15.6 L39.6 14.8 Z"
        fill="#8b6f47"
        stroke="#5e4a33"
        strokeWidth=".5"
      />
    </g>
  )
}

// The foreman's sailor cap; its pose rules key on `sailor`.
function SailorCap() {
  return (
    <g className="sailor">
      <path d="M21 11.5 Q20.5 6.2 32 6 Q43.5 6.2 43 11.5 Z" fill="#2c3f73" />
      <rect x="20.5" y="10" width="23" height="3" rx="1.2" fill="#1d2b52" />
      <path d="M21.2 11.5 L42.8 11.5" stroke="#f3f4f7" strokeWidth=".6" />
      <circle cx="32" cy="5.6" r="2" fill="#d9473f" />
    </g>
  )
}

// The sage: round gold spectacles (`specs`) and a starry wizard hat (`wiz`).
function SageHat() {
  return (
    <>
      <g className="specs" fill="none" stroke="#c9a227" strokeWidth="1">
        <circle cx="26.5" cy="21" r="4.6" />
        <circle cx="37.5" cy="21" r="4.6" />
        <path d="M31.1 20.6 Q32 19.6 32.9 20.6" />
      </g>
      <g className="wiz">
        <g transform="translate(0 13) scale(1 .56) translate(0 -13)">
          <path d="M20 13 Q27 4 31 -3 Q33 -8 38 -9 Q35.5 -5 36.5 0 Q39 7 44 13 Z" fill="#5b4bb0" />
          <path d="M38 -9 L39.6 -10.4" stroke="#f5c542" strokeWidth="1.4" strokeLinecap="round" />
          <ellipse cx="32" cy="13" rx="15.5" ry="2.8" fill="#4a3b98" />
          <path d="M29 5 l.8 1.7 1.8.2 -1.4 1.2 .4 1.8 -1.6 -.9 -1.6 .9 .4 -1.8 -1.4 -1.2 1.8 -.2 Z" fill="#f5c542" />
          <circle cx="36" cy="7" r=".9" fill="#f5c542" />
          <circle cx="33.5" cy="-1.5" r=".7" fill="#f5c542" />
        </g>
      </g>
    </>
  )
}

export function Beard() {
  return (
    <>
      <path
        d="M24.5 26 Q32 30.5 39.5 26 Q41 33 37.5 39 Q35 44 32 50 Q29 44 26.5 39 Q23 33 24.5 26 Z"
        fill="#d6d6d3"
        stroke="#a9a9a5"
        strokeWidth=".5"
      />
      <path
        d="M29 31 Q30 37 31 43 M35 31 Q34 37 33 43 M32 31 L32 46"
        stroke="#a9a9a5"
        strokeWidth=".6"
        fill="none"
        strokeLinecap="round"
      />
      <path d="M29.6 24.6 L34.4 24.6 L32 28.4 Z" fill="#e0a84a" />
    </>
  )
}

// The deputy's critter name is its level, then the moment it plays: `2 judging`.
export const deputyLook = (name: string) => {
  const [level, moment] = name.split(' ')
  return { rank: Number(level) || 0, moment }
}

// The outline of the deputy's black cloth.
export const EDGE = { stroke: 'var(--grim-edge)', strokeWidth: 0.8, strokeLinejoin: 'round' } as const

const BUCKLES = ['#80848f', '#e3e6ee', '#e3e6ee', '#ffc94a']

// The deputy's buckled hat, red eye implant and scar by level; its pose rules key on `capotain`.
function Capotain({ rank }: { rank: number }) {
  const buckle = BUCKLES[Math.min(rank, 3)]
  return (
    <>
      {/* holds every level to the hat's one box */}
      <rect x="9" y="-7.5" width="46" height="38.9" fill="none" />
      <path d="M23.2 25 L27.6 30" stroke="#b3302c" strokeWidth="1" strokeLinecap="round" fill="none" />
      <path d="M21 15.6 L31 19.4 L30.8 17.4 L22 14.2 Z M43 15.6 L33 19.4 L33.2 17.4 L42 14.2 Z" fill="#241a18" />
      <path d="M41 17.5 L47.5 18 L46.2 26 L41 25.5 Z" fill="#8b8f9c" {...EDGE} />
      <circle cx="37.5" cy="21" r="4.3" fill="none" stroke="#a7abb8" strokeWidth="1.3" />
      <circle cx="44.5" cy="20" r=".7" fill="#22222a" />
      <circle cx="44" cy="23.8" r=".7" fill="#22222a" />
      {rank ? (
        <g className="implant">
          <circle cx="37.5" cy="21.4" r="4" fill="#ff3b30" opacity=".28" />
          <circle cx="37.5" cy="21.4" r="2.4" fill="#ff2a20" opacity=".8" />
          <circle cx="38.2" cy="20.6" r=".6" fill="#fff" />
        </g>
      ) : (
        <circle className="implant" cx="37.5" cy="21.4" r="2.4" fill="#8e1f1a" opacity=".6" />
      )}
      {rank >= 2 && (
        <>
          <path d="M45.5 25 Q51 25 49 13" fill="none" stroke="#a7abb8" strokeWidth="1.2" strokeLinecap="round" />
          <circle cx="45.5" cy="25" r="1.1" fill={rank >= 3 ? '#ffc94a' : '#ff3b30'} />
        </>
      )}
      <g className="capotain">
        <path d="M22.5 12.5 L24.5 -5 Q32 -7.5 39.5 -5 L41.5 12.5 Z" fill="#1d1a20" {...EDGE} />
        {rank ? (
          <path d="M22.9 7.4 L41.1 7.4 L41.6 12 L22.4 12 Z" fill="#c1272d" />
        ) : (
          <path d="M22.6 8.6 L41.3 8.6 L41.6 12 L22.4 12 Z" fill="#34323c" />
        )}
        <rect x="28.6" y="6.6" width="6.8" height="6.2" fill="none" stroke={buckle} strokeWidth="1.5" />
        <path d="M9 15.5 Q14 9.5 32 10.5 Q50 9.5 55 15.5 Q44 12.8 32 13.8 Q20 12.8 9 15.5 Z" fill="#1d1a20" {...EDGE} />
        {rank >= 2 && (
          <g className="scrolls">
            <path
              d="M11 14.6 L15 14 L15.6 31 L13.6 29.4 L11.4 31.4 Z M16.6 13.6 L20 13.4 L20.6 26 L18.8 24.8 L17 26.4 Z"
              fill="#efe3c4"
            />
            <path d="M12.2 20 h2 M12.3 23 h2 M12.4 26 h2 M17.6 19 h1.6" stroke="#7a6a48" strokeWidth=".7" />
            <circle cx="13" cy="14.4" r="2.2" fill="#b3222a" />
            <circle cx="18.3" cy="13.8" r="1.8" fill="#b3222a" />
          </g>
        )}
        {rank >= 3 && (
          <g className="plume">
            <path
              d="M24.5 9.5 Q12 9 10.5 -4.5 Q14 -2 15.5 -6 Q19 -2.5 21.5 -4.5 Q20.5 2 26 5.5 Z"
              fill="#e5383b"
              {...EDGE}
            />
            <path
              d="M10 15.3 Q15 10.4 32 11.1 Q49 10.4 54 15.3"
              fill="none"
              stroke="#ffc94a"
              strokeWidth="1.3"
              strokeLinecap="round"
            />
            <circle cx="24.2" cy="7.8" r="2" fill="#ffc94a" />
          </g>
        )}
      </g>
    </>
  )
}

export const CAPOTAIN: Hat = {
  draw: name => <Capotain rank={deputyLook(name).rank} />,
  box: [9, -7.5, 46, 38.9],
}
export const CAPTAIN: Hat = { draw: () => <CaptainHat />, box: [19, 4.5, 26, 12.9] }
export const HEADPHONES: Hat = { draw: () => <Headphones />, box: [13.6, 5.5, 36.8, 21.5] }
export const CHAT_CAP: Hat = { draw: () => <ChatCap />, box: [19, 4.2, 31, 10.2] }
export const ROLLOUT_HAT: Hat = { draw: () => <RolloutHat />, box: [18, 2.8, 28, 11] }
export const MONKEY_HELMET: Hat = { draw: () => <MonkeyHelmet />, box: [17.5, 3.8, 29, 10.2] }
export const BERET: Hat = { draw: () => <Beret />, box: [18.5, 3.3, 27.5, 9.2] }
export const HARD_HAT: Hat = { draw: () => <HardHat />, box: [16.5, 3.2, 31, 12.2] }
export const DEERSTALKER: Hat = { draw: () => <Deerstalker />, box: [20.5, 2.2, 23, 13.4] }
export const SAILOR_CAP: Hat = { draw: () => <SailorCap />, box: [20.5, 3.6, 23, 9.4] }
// The sage's spectacles and wizard hat, with the beard down to its tip.
export const SAGE_HAT: Hat = { draw: () => <SageHat />, box: [16.5, -0.1, 31, 50.1] }
