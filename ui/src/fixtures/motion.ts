import { isFixture } from './fixture'

const query = /\(\s*prefers-reduced-motion\s*(?::\s*(reduce|no-preference)\s*)?\)/g

const hasMedia = (rule: CSSRule): rule is CSSMediaRule => 'media' in rule
// Style rules group too: CSS nesting puts @media inside them.
const isGroup = (rule: CSSRule): rule is CSSGroupingRule => 'cssRules' in rule

const rewrite = (rules: CSSRuleList) => {
  for (const rule of rules) {
    if (hasMedia(rule)) {
      const text = rule.media.mediaText
      const next = text.replace(query, (_, v) => (v === 'no-preference' ? '(max-width: 0px)' : '(min-width: 0px)'))
      if (next !== text) rule.media.mediaText = next
    }
    if (isGroup(rule)) rewrite(rule.cssRules)
  }
}

const walk = () => {
  for (const sheet of document.styleSheets) rewrite(sheet.cssRules)
}

// ?motion=reduce on a preview page stands in for the system setting, which the designer's browser cannot change.
export function installReducedMotion() {
  if (!isFixture() || new URLSearchParams(location.search).get('motion') !== 'reduce') return
  const original = window.matchMedia.bind(window)
  window.matchMedia = q => {
    const list = original(q)
    if (q.includes('prefers-reduced-motion'))
      Object.defineProperty(list, 'matches', { value: !q.includes('no-preference') })
    return list
  }
  walk()
  new MutationObserver(walk).observe(document.head, { childList: true, subtree: true, characterData: true })
  // A stylesheet's load does not bubble.
  document.addEventListener('load', walk, true)
}
