import { ScrollText, SquareTerminal } from 'lucide-react'

import { defineFeature } from '../../sdk/feature'

export const feature = defineFeature({
  name: 'events',
  pages: [
    { id: 'events', label: 'Events', meta: 'What patrol did, as it happens', icon: ScrollText },
    { id: 'calls', label: 'Calls', meta: 'What the agents ran', icon: SquareTerminal },
  ],
})
