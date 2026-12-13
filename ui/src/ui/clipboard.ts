import { toast } from 'sonner'

export async function copyToClipboard(text: string, done: () => void): Promise<void> {
  try {
    await navigator.clipboard.writeText(text)
    done()
  } catch {
    toast.error('Copy failed')
  }
}
