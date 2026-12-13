import { FolderGit2 } from 'lucide-react'

import { defineFeature } from '../../sdk/feature'

export const feature = defineFeature({
  name: 'repositories',
  pages: [{ id: 'list', label: 'List', meta: 'Every repo under the repos dir', icon: FolderGit2 }],
})
