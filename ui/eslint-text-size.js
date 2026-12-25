// A pixel size class: sizes are the tokens of `src/index.css`.
// No slash may appear in the pattern: esquery cannot parse it.
const SIZED = String.raw`/text-\[[0-9.]+px\]/`
const message =
  'A font size is a token of src/index.css: text-body, text-title, text-meta, text-time, text-label, text-prose or text-N.'

export const TEXT_SIZE_SELECTORS = [
  { selector: `Literal[value=${SIZED}]`, message },
  { selector: `TemplateElement[value.raw=${SIZED}]`, message },
]
