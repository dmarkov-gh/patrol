import { Radio, Send } from 'lucide-react'

import { defineFeature } from '../../sdk/feature'

export const feature = defineFeature({
  name: 'bus',
  pages: [
    { id: 'deliveries', label: 'Deliveries', meta: 'Who told whom what, and what came of it', icon: Send },
    { id: 'subscriptions', label: 'Subscriptions', meta: 'Who listens for what', icon: Radio },
  ],
})
