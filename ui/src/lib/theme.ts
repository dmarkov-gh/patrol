export type Theme = 'system' | 'light' | 'dark'

export const parseTheme = (v: unknown): Theme => (v === 'dark' || v === 'light' ? v : 'system')

// A bad stored value must not blank the page before React mounts.
export function readTheme(): Theme {
  try {
    return parseTheme(JSON.parse(localStorage.getItem('patrol:theme') ?? 'null'))
  } catch {
    return 'system'
  }
}

export const isDark = (theme: Theme, sysDark = matchMedia('(prefers-color-scheme: dark)').matches) =>
  theme === 'dark' || (theme === 'system' && sysDark)

export const applyTheme = (dark: boolean) => {
  const root = document.documentElement
  root.classList.toggle('dark', dark)
  const bg = getComputedStyle(root).getPropertyValue('--bg').trim()
  if (!bg) return
  for (const m of document.querySelectorAll('meta[name="theme-color"]')) m.setAttribute('content', bg)
}
