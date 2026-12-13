import { Check, Copy } from 'lucide-react'

import { useCopied } from './chat'
import { copyToClipboard } from './clipboard'

// Copies a problem's whole text; the icon turns into a check for a moment.
export function CopyText({ text }: { text: string }) {
  const [copied, flash] = useCopied()
  const label = copied ? 'Copied' : 'Copy the text'
  return (
    <button
      type="button"
      title={label}
      aria-label={label}
      onClick={() => void copyToClipboard(text, flash)}
      className="flex size-7 flex-none cursor-pointer items-center justify-center rounded-lg text-mute hover:bg-hover hover:text-fg"
    >
      {copied ? <Check className="size-3.5 text-done" /> : <Copy className="size-3.5" />}
    </button>
  )
}
