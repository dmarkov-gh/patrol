// `covers`: the exports the demo renders besides the one the name starts with.
export type Named = { name: string; note: string; covers?: string[] }

export type Section = { id: string; title: string; items: Named[] }
