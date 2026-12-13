import { HardHat } from 'lucide-react'

import { defineFeature, STEWARD } from '../../sdk/feature'

export const feature = defineFeature({
  name: 'issues',
  nav: {
    id: 'issues',
    label: 'Issues',
    order: 20,
    leader: STEWARD,
    meta: 'Issues in work and in the queue',
    icon: HardHat,
  },
})
