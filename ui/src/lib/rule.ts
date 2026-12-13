// The anchor of a docs/ui heading on the designer's member page.
export const ruleId = (heading: string) =>
  'rule-' +
  heading
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-|-$/g, '')
