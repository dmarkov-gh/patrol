import { Bot, FileCode, Settings } from 'lucide-react'

import { defineFeature } from '../../sdk/feature'

export const feature = defineFeature({
  name: 'app',
  nav: { id: 'patrol', label: 'Patrol', order: 10, meta: 'Crew, Garage, Engine and Runtime', icon: Bot },
  pages: [
    { id: 'config', label: 'Config', meta: 'Every setting in effect', icon: FileCode },
    { id: 'settings', label: 'Settings', meta: 'Theme and switches', icon: Settings },
  ],
})
