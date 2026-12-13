const W = 100
const H = 24
const PAD = 2

// A line over a series scaled 0..max; an undefined point is a gap and breaks the line, a lone point is a dot.
export function Spark({
  points,
  max,
  label,
  className,
}: {
  points: (number | undefined)[]
  max: number
  label?: string
  className?: string
}) {
  const x = (i: number) => (points.length > 1 ? (i / (points.length - 1)) * W : W / 2)
  const y = (v: number) => H - PAD - (Math.min(Math.max(v, 0), max) / (max || 1)) * (H - 2 * PAD)
  const runs: [number, number][][] = []
  points.forEach((v, i) => {
    if (v === undefined) {
      runs.push([])
      return
    }
    if (!runs.length) runs.push([])
    runs[runs.length - 1].push([x(i), y(v)])
  })
  return (
    <svg
      viewBox={`0 0 ${W} ${H}`}
      preserveAspectRatio="none"
      role="img"
      aria-label={label}
      data-spark
      className={className ?? 'h-6 w-full min-w-0 text-accent'}
    >
      {runs
        .filter(r => r.length)
        .map((r, k) =>
          r.length === 1 ? (
            <circle key={k} cx={r[0][0]} cy={r[0][1]} r={1.5} fill="currentColor" />
          ) : (
            <polyline
              key={k}
              points={r.map(p => p.join(',')).join(' ')}
              fill="none"
              stroke="currentColor"
              strokeWidth={1.5}
              vectorEffect="non-scaling-stroke"
              strokeLinejoin="round"
            />
          ),
        )}
    </svg>
  )
}
