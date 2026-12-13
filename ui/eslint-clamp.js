// One class string with both a line clamp and a display utility: the utility overrides the clamp's `-webkit-box`.
const CLASS = String.raw`(?<!\S)(?:\S*:)?`
const DISPLAY = '(?:block|inline|inline-block|flex|inline-flex|grid|inline-grid|contents|table|flow-root)'
// No slash may appear in the pattern: esquery cannot parse it.
const CLAMPED = String.raw`/^(?=[\s\S]*${CLASS}line-clamp-[\d\[\(])(?=[\s\S]*${CLASS}${DISPLAY}(?!\S))/`
const message = 'A line-clamp element carries no display utility: put the clamp on the innermost text.'

export const CLAMP_SELECTORS = [
  { selector: `Literal[value=${CLAMPED}]`, message },
  { selector: `TemplateElement[value.raw=${CLAMPED}]`, message },
]
