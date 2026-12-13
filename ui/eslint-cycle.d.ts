import type { ESLint, Rule } from 'eslint'

export function cycleRule(sources?: Record<string, string>): Rule.RuleModule
export const cyclePlugin: ESLint.Plugin
