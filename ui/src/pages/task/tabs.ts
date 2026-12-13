export const ACTIVITY = 'activity'
// The wide view of the chains beside a worktree's diff; in the panel it opens Activity under the chains.
export const CHANGES = 'changes'
export const FILES = 'files'

// Older tab ids, kept for old links.
export const RENAMED: Record<string, string> = { overview: ACTIVITY, docs: FILES, diff: CHANGES }

// `part/ID` opens a part's card.
export const PART = 'part'

// `parts` opens the task's Board: every part.
export const PARTS = 'parts'

export const TASK_TAB_IDS: string[] = [ACTIVITY, CHANGES, FILES, ...Object.keys(RENAMED), PART, PARTS]
