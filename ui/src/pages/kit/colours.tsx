import { SURFACES, TONES, type ToneItem } from '../../features/page'
import { Item, KitSection, themesOf, type ThemeFilter } from './item'
import { themeVar } from './theme-vars'

type Theme = 'dark' | 'light'

const hexes = (name: string, themes: Theme[]) => themes.map(t => themeVar(t, name)).join(' · ')

// Half dark, half light; one half when a theme is picked.
function Swatch({ name, themes }: { name: string; themes: Theme[] }) {
  const [a, b = a] = themes.map(t => themeVar(t, name))
  return (
    <span
      data-kit-swatch={name}
      className="size-5 rounded-full border border-line"
      style={{ background: `linear-gradient(90deg, ${a} 50%, ${b} 50%)` }}
    />
  )
}

// The tone's chip and its solid mark as the page draws them in `theme`, from that theme's own values.
function ToneChips({ item, theme }: { item: ToneItem; theme: Theme }) {
  const hex = themeVar(theme, item.name)
  const mix =
    theme === 'light' ? `color-mix(in srgb, ${hex} ${item.tone === 'idle' ? 60 : 80}%, ${themeVar(theme, 'fg')})` : hex
  return (
    <span
      data-kit-theme={theme}
      className="inline-flex items-center gap-1 rounded-lg border border-line p-1"
      style={{ background: themeVar(theme, 'panel') }}
    >
      <span
        className="inline-flex h-5 items-center rounded-md px-1.5 text-[11px]"
        style={{ color: mix, background: `color-mix(in srgb, ${hex} ${theme === 'dark' ? 13 : 10}%, transparent)` }}
      >
        {item.sample}
      </span>
      <span
        className="inline-flex h-5 items-center rounded-md px-1.5 text-[11px] font-medium"
        style={{ color: themeVar(theme, 'on-' + item.name), background: hex }}
      >
        Aa
      </span>
    </span>
  )
}

export function Colours({ theme }: { theme: ThemeFilter }) {
  const themes = themesOf(theme)
  return (
    <>
      <KitSection names={SURFACES.map(i => i.name)} id="kit-surfaces" title="Surfaces and text">
        {SURFACES.map(s => (
          <Item
            key={s.name}
            {...s}
            lead={<Swatch name={s.name} themes={themes} />}
            right={<span className="font-mono text-[11px] text-faint">{hexes(s.name, themes)}</span>}
          />
        ))}
      </KitSection>
      <KitSection names={TONES.map(i => i.name)} id="kit-tones" title="Tones">
        {TONES.map(t => (
          <Item
            key={t.name}
            {...t}
            lead={<Swatch name={t.name} themes={themes} />}
            right={
              <>
                <span className="font-mono text-[11px] text-faint">{hexes(t.name, themes)}</span>
                {themes.map(th => (
                  <ToneChips key={th} item={t} theme={th} />
                ))}
              </>
            }
          />
        ))}
      </KitSection>
    </>
  )
}
