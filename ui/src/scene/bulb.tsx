import clsx from 'clsx'

// A bulb on a cord; `warm` paints it and its glow in the you tone, as a lamp's own light.
function Bulb({ lit, scale = 1, warm }: { lit: boolean; scale?: number; warm?: boolean }) {
  const glow = warm ? 'fill-[var(--you)]' : 'fill-fg'
  return (
    <svg
      className="bulb-sway self-start"
      width={28 * scale}
      height={32 * scale}
      viewBox="0 0 28 32"
      aria-hidden="true"
      style={{ overflow: 'visible' }}
    >
      <circle className={clsx('bulb-glow', glow)} cx="14" cy="21" r="13" opacity={lit ? 0.13 : 0} />
      <circle className={clsx('bulb-glow', glow)} cx="14" cy="21" r="9" opacity={lit ? 0.12 : 0} />
      <line x1="14" y1="-1" x2="14" y2="9" strokeWidth="1.5" className="stroke-faint" />
      <rect x="11" y="9" width="6" height="4.5" rx="1" className="fill-faint" />
      <path
        d="M11.6 13.5 C11.6 15 7.5 16.5 7.5 21 a6.5 6.5 0 0 0 13 0 c0 -4.5 -4.1 -6 -4.1 -7.5 Z"
        strokeWidth="1.5"
        strokeLinejoin="round"
        className={clsx(
          !lit && 'fill-hover stroke-mute',
          lit && (warm ? 'fill-[var(--you)] stroke-[var(--you)]' : 'fill-fg stroke-fg'),
        )}
      />
      <path
        d="M12 21.5 l1 -2.5 1 2.5 1 -2.5 1 2.5"
        fill="none"
        strokeWidth="1.1"
        strokeLinecap="round"
        strokeLinejoin="round"
        className={lit ? 'stroke-panel' : 'stroke-faint'}
      />
    </svg>
  )
}

// A wall switch beside a bulb; the switch lights the bulb.
export function BulbScene({
  lit,
  onToggle,
  scale = 1,
  warm,
}: {
  lit: boolean
  onToggle: () => void
  scale?: number
  warm?: boolean
}) {
  return (
    <span className={clsx('relative flex flex-none items-center gap-3', scale === 1 ? 'h-8' : 'items-start')}>
      <button
        type="button"
        aria-label="Light switch"
        aria-pressed={lit}
        title="Light switch"
        onClick={onToggle}
        className={clsx(
          'flex h-6 w-5 cursor-pointer items-center justify-center rounded-md focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none',
          scale !== 1 && 'order-last mt-8',
        )}
      >
        <svg width="12" height="18" viewBox="0 0 12 18" aria-hidden="true">
          <rect
            x="0.75"
            y="0.75"
            width="10.5"
            height="16.5"
            rx="2.5"
            strokeWidth="1.5"
            className="fill-hover stroke-faint"
          />
          <rect x="3.5" y={lit ? 3.5 : 9} width="5" height="5.5" rx="1.2" className={lit ? 'fill-fg' : 'fill-faint'} />
        </svg>
      </button>
      <Bulb lit={lit} scale={scale} warm={warm} />
    </span>
  )
}
