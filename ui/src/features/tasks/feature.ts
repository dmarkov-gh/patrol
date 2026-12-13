import { Ship } from 'lucide-react'

import { defineFeature, FOREMAN } from '../../sdk/feature'

export const feature = defineFeature({
  name: 'tasks',
  nav: { id: 'tasks', label: 'Tasks', order: 30, leader: FOREMAN, meta: 'Tasks in work and queued', icon: Ship },
})
