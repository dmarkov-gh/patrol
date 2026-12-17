import { EYE, EYES, type Species } from './species'

export type Fail = 'x' | 'dizzy' | 'cross'

// A path number as the hand-written paths spell it: two decimals at most, no leading zero.
const n = (v: number) => String(+v.toFixed(2)).replace(/^(-?)0\./, '$1.')

// A rig's own looks: brows at work, the happy eyes of cheer, the shut eyes of sleep.
export type Face = { work?: 'focus' | 'raised' | 'wide'; cheer?: 'wink' | 'grin'; sleep?: 'drowse' }

// The faces a pose shows over the eyes (shut, happy, worried brows, the rig's fail face), widened for eyes bigger
// than the default; `face` swaps in the rig's own work brows, happy and shut eyes.
export function PoseFaces({ species, fail, face }: { species: Species; fail: Fail; face?: Face }) {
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
  const yb = 21 - w - 2
  const workBrow = (x: number, side: number) => {
    const a = x - 2.5 * k
    const b = x + 2.5 * k
    if (face?.work === 'focus') {
      const [outer, inner] = [n(yb - 1), n(yb + 0.8)]
      return side < 0 ? `M${n(a)} ${outer} L${n(b)} ${inner}` : `M${n(a)} ${inner} L${n(b)} ${outer}`
    }
    if (face?.work === 'raised') return `M${n(a)} ${n(yb - 0.6)} Q${x} ${n(yb - 3)} ${n(b)} ${n(yb - 0.6)}`
    return `M${n(x - 2 * k)} ${n(yb - 1.8)} L${n(x + 2 * k)} ${n(yb - 1.8)}`
  }
  const happies = {
    wink: `${arc(22.5, 19)(26.5)} ${arc(21.8, 22.8)(37.5)}`,
    grin: pair(arc(22.8, 17)),
  }
  const happy = face?.cheer ? happies[face.cheer] : pair(arc(22.5, 19))
  const shut = face?.sleep === 'drowse' ? arc(22.2, 23.2) : arc(21.5, 23)
  return (
    <g fill="none" stroke="#1b1b22" strokeWidth="1.4" strokeLinecap="round">
      <g className="face-shut">
        <path d={shut(26.5)} />
        <path d={shut(37.5)} />
      </g>
      <g className="face-happy">
        <path d={happy} />
      </g>
      {face?.work && (
        <g className="face-work" strokeWidth="1.1">
          <path d={`${workBrow(26.5, -1)} ${workBrow(37.5, 1)}`} />
        </g>
      )}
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

// patrol's faces over its screens: scan bars at work (the shell's `>` marks), shut, happy arcs, dark screens (off) and a
// blue screen with a sad face (broken).
export function PatrolFaces({ shell }: { shell?: boolean }) {
  return (
    <g fill="none" stroke="#1b1b22" strokeWidth="1.4" strokeLinecap="round">
      <g className="face-work">
        {shell ? (
          <path d="M24.5 19 L28 21.5 L24.5 24 M35.5 19 L39 21.5 L35.5 24" strokeWidth="1.2" strokeLinejoin="round" />
        ) : (
          <>
            <rect x="23.5" y="20.2" width="6" height="2.6" rx="1.3" fill="#2a2d38" stroke="none" />
            <rect x="34.5" y="20.2" width="6" height="2.6" rx="1.3" fill="#2a2d38" stroke="none" />
            <rect
              className="scanline"
              x="25.5"
              y="19"
              width="1.2"
              height="5"
              rx=".6"
              fill="var(--work)"
              stroke="none"
            />
          </>
        )}
      </g>
      <g className="face-shut">
        <path d="M24 21.5 L29 21.5" />
        <path d="M35 21.5 L40 21.5" />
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
