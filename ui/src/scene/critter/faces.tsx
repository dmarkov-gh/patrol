import { EYE, EYES, type Species } from './species'

export type Fail = 'x' | 'dizzy' | 'cross'

// A path number as the hand-written paths spell it: two decimals at most, no leading zero.
const n = (v: number) => String(+v.toFixed(2)).replace(/^(-?)0\./, '$1.')

// The faces a pose shows over the eyes (shut, happy, worried brows, the rig's fail face), widened for eyes bigger
// than the default.
export function PoseFaces({ species, fail }: { species: Species; fail: Fail }) {
  const w = Math.max((EYES[species] ?? EYE).er, EYE.er)
  const k = w / EYE.er
  const pair = (one: (x: number) => string) => `${one(26.5)} ${one(37.5)}`
  const arc = (y: number, top: number) => (x: number) => `M${n(x - w)} ${y} Q${x} ${top} ${n(x + w)} ${y}`
  const by = 21 - w - 2 - 16.5
  const brow = (x: number, side: number) =>
    side < 0
      ? `M${n(x - 3 * k)} ${n(16.5 + by)} Q${n(x - 0.5 * k)} ${n(15 + by)} ${n(x + 2.5 * k)} ${n(16 + by)}`
      : `M${n(x - 2.5 * k)} ${n(16 + by)} Q${n(x + 0.5 * k)} ${n(15 + by)} ${n(x + 3 * k)} ${n(16.5 + by)}`
  const cross = (x: number) => {
    const d = 2 * k
    return `M${n(x - d)} ${n(21 - d)} L${n(x + d)} ${n(21 + d)} M${n(x + d)} ${n(21 - d)} L${n(x - d)} ${n(21 + d)}`
  }
  const spiral = (x: number) => {
    const [a, b, c] = [0.8 * k, 1.6 * k, 2.4 * k].map(n)
    return `M${x} 21 m-${a} 0 a${a} ${a} 0 1 1 ${n(1.6 * k)} 0 a${b} ${b} 0 1 1 -${n(3.2 * k)} 0 a${c} ${c} 0 1 1 ${n(4.8 * k)} 0`
  }
  return (
    <g fill="none" stroke="#1b1b22" strokeWidth="1.4" strokeLinecap="round">
      <g className="face-shut">
        <path d={pair(arc(21.5, 23))} />
      </g>
      <g className="face-happy">
        <path d={pair(arc(22.5, 19))} />
      </g>
      <g className="face-brows" strokeWidth="1.1">
        <path d={`${brow(26.5, -1)} ${brow(37.5, 1)}`} />
      </g>
      <g className={'face-fail fail-' + fail}>
        {fail === 'x' && <path d={pair(cross)} />}
        {fail === 'dizzy' && <path d={pair(spiral)} strokeWidth="1" />}
        {fail === 'cross' && (
          <g stroke="none" fill="#1b1b22">
            <circle cx={n(26.5 + 1.7 * k)} cy="21.6" r={n(1.6 * k)} />
            <circle cx={n(37.5 - 1.7 * k)} cy="21.6" r={n(1.6 * k)} />
          </g>
        )}
      </g>
    </g>
  )
}

// patrol's faces over its screens: shut, happy arcs, dark screens (off) and a blue screen with a sad face (broken).
export function PatrolFaces() {
  return (
    <g fill="none" stroke="#1b1b22" strokeWidth="1.4" strokeLinecap="round">
      <g className="face-shut">
        <path d="M24 21.5 L29 21.5 M35 21.5 L40 21.5" />
      </g>
      <g className="face-happy">
        <path d="M24 22.5 Q26.5 19 29 22.5 M35 22.5 Q37.5 19 40 22.5" />
      </g>
      <g className="face-off" stroke="none" fill="#2a2d38">
        <rect x="23.5" y="18.5" width="6" height="5" rx="1.5" />
        <rect x="34.5" y="18.5" width="6" height="5" rx="1.5" />
      </g>
      <g className="face-bsod" stroke="none">
        <rect x="21" y="14" width="22" height="13.5" rx="3" fill="#2563eb" />
        <text x="23.5" y="22.5" fontSize="6.5" fontWeight="800" fill="#fff" fontFamily="ui-monospace, monospace">
          :(
        </text>
        <path d="M33 19.5 H40.5 M33 22 H39 M33 24.5 H40" stroke="#bcd3ff" strokeWidth=".9" />
      </g>
    </g>
  )
}
