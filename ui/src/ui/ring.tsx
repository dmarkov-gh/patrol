const SIZE = 14
const R = (SIZE - 3) / 2
const CIRC = Math.PI * (SIZE - 3)

// A small gauge ring: the share `fraction` (0 to 1) filled, in the accent, the fail tone or muted.
export function Ring({ fraction, tone = 'accent' }: { fraction: number; tone?: 'accent' | 'fail' | 'mute' }) {
  const f = Math.min(1, Math.max(0, fraction))
  const stroke = { accent: 'stroke-accent', fail: 'stroke-fail', mute: 'stroke-faint' }[tone]
  return (
    <svg width={SIZE} height={SIZE} viewBox={`0 0 ${SIZE} ${SIZE}`} className="flex-none -rotate-90" aria-hidden>
      <circle cx={SIZE / 2} cy={SIZE / 2} r={R} fill="none" strokeWidth="2.5" className="stroke-line" />
      <circle
        cx={SIZE / 2}
        cy={SIZE / 2}
        r={R}
        fill="none"
        strokeWidth="2.5"
        strokeLinecap="round"
        strokeDasharray={`${f * CIRC} ${CIRC}`}
        className={stroke}
      />
    </svg>
  )
}
