import { Sparkles } from 'lucide-react'

import { defineFeature } from '../../sdk/feature'

export const feature = defineFeature({
  name: 'prompts',
  pages: [
    { id: 'instructions', label: 'Instructions', meta: 'Standing instructions for repos and agents', icon: Sparkles },
  ],
})
