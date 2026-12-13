import { Smartphone } from 'lucide-react'

import { defineFeature } from '../../sdk/feature'

export const feature = defineFeature({
  name: 'pocket',
  pages: [{ id: 'pocket', label: 'Pocket', meta: 'What waits for you, on the phone', icon: Smartphone }],
})
