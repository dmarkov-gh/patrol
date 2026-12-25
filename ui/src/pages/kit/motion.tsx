import { RotateCcw } from 'lucide-react'
import { useState, type CSSProperties } from 'react'

import { Cmd } from '../../ui/cmd'
import { KEYFRAMES, type Keyframe } from '../../features/page'
import { Item, KitSection, ThemeCell, themesOf, type MotionFilter, type ThemeFilter } from './item'
import { themeVar } from './theme-vars'

type Theme = 'dark' | 'light'

function style(k: Keyframe, hex: string): { cls: string; css: CSSProperties } {
  const css: CSSProperties = { animation: `${k.name} ${k.timing}`, transformOrigin: k.origin }
  switch (k.shape) {
    case 'dot':
      return {
        cls: 'size-2 rounded-full',
        css: { ...css, background: hex, boxShadow: `0 0 0 0 color-mix(in srgb, ${hex} 60%, transparent)` },
      }
    case 'bar':
      return {
        cls: 'h-1.5 w-10 rounded',
        css: {
          ...css,
          background: `linear-gradient(90deg, transparent, ${hex}, transparent)`,
          backgroundSize: '200% 100%',
        },
      }
    case 'ring':
      return { cls: 'size-4 rounded-full border-2', css: { ...css, borderColor: hex } }
    case 'box':
      return { cls: 'size-4 rounded', css: { ...css, background: hex } }
    case 'stripes':
      return {
        cls: 'h-4 w-10 rounded',
        css: {
          ...css,
          backgroundColor: hex,
          backgroundImage: 'repeating-linear-gradient(-45deg, transparent 0 6px, rgb(0 0 0 / 0.2) 6px 12px)',
          backgroundSize: '16.97px 16.97px',
        },
      }
  }
}

// `run` is the node's key: Replay mounts a fresh one, which starts its animation again.
function Sample({ k, theme, run }: { k: Keyframe; theme: Theme; run: number }) {
  const { cls, css } = style(k, themeVar(theme, 'accent'))
  return (
    <ThemeCell theme={theme} className="flex h-9 w-16 items-center justify-center overflow-hidden">
      <span key={run} data-kit-anim={k.name} className={cls} style={css} />
    </ThemeCell>
  )
}

function KeyframeItem({ k, themes, motion }: { k: Keyframe; themes: Theme[]; motion: MotionFilter }) {
  const [run, setRun] = useState(0)
  const off = motion === 'off'
  return (
    <Item
      name={k.name}
      note={k.note}
      right={
        <>
          {themes.map(t => (
            <Sample key={t} k={k} theme={t} run={run} />
          ))}
          <Cmd
            cmd=""
            icon={<RotateCcw className="size-3.5" />}
            title={off ? 'Motion is off' : 'Replay ' + k.name}
            ariaLabel={'Replay ' + k.name}
            inert={off}
            onPress={() => setRun(n => n + 1)}
          />
        </>
      }
    />
  )
}

export function Motion({ theme, motion }: { theme: ThemeFilter; motion: MotionFilter }) {
  const themes = themesOf(theme)
  return (
    <KitSection names={KEYFRAMES.map(i => i.name)} id="kit-keyframes" title="Keyframes" fixed flush>
      {KEYFRAMES.map(k => (
        <KeyframeItem key={k.name} k={k} themes={themes} motion={motion} />
      ))}
    </KitSection>
  )
}
