import clsx from 'clsx'
import { Check, Copy } from 'lucide-react'

import { useBoard } from '../lib/store'
import { useCopied } from './chat'
import { copyToClipboard } from './clipboard'

const PLAIN = /^[A-Za-z0-9_./-]+$/

function nushellDir(dir: string): string {
  if (PLAIN.test(dir)) return dir
  if (!dir.includes("'")) return "'" + dir + "'"
  return '"' + dir.replaceAll('\\', '\\\\').replaceAll('"', '\\"') + '"'
}

export function copyText(command: string, dir?: string, shell?: string): string {
  if (!dir) return command
  if (shell === 'nushell') return 'cd ' + nushellDir(dir) + (command.includes('\n') ? '\n' : '; ') + command
  const where = PLAIN.test(dir) ? dir : "'" + dir.replaceAll("'", "'\\''") + "'"
  const body = /[\n;&|]/.test(command) ? '{\n' + command + '\n}' : command
  return 'cd ' + where + ' && ' + body
}

// A command to run: one raised mono block showing exactly what Copy writes, the `cd` in the user's shell included.
export function CommandBlock({ command, dir, className }: { command: string; dir?: string; className?: string }) {
  const [copied, flash] = useCopied()
  const text = copyText(command, dir, useBoard()?.shell)
  const Icon = copied ? Check : Copy
  const label = copied ? 'Copied' : 'Copy command'
  return (
    <div className={clsx('min-w-0', className)}>
      <div className="relative">
        <pre className="m-0 overflow-x-auto rounded-lg border border-line bg-raised py-1.5 pr-9 pl-2.5 font-mono text-[12px] leading-snug break-all whitespace-pre-wrap">
          {text}
        </pre>
        <button
          type="button"
          onClick={e => {
            e.stopPropagation()
            void copyToClipboard(text, flash)
          }}
          aria-label={label}
          title={label}
          className={clsx(
            'absolute top-1 right-1 grid size-6 cursor-pointer place-items-center rounded-md transition-colors duration-150 hover:bg-fg/10 focus-visible:outline-2 focus-visible:outline-accent',
            copied ? 'text-done' : 'text-mute hover:text-fg',
          )}
        >
          <Icon className="size-3.5" />
        </button>
      </div>
    </div>
  )
}
