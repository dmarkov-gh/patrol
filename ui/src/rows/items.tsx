import {
  ArrowUpFromLine,
  CircleSlash,
  Copy,
  ExternalLink,
  Eye,
  EyeOff,
  FileText,
  GitMerge,
  GitPullRequest,
  GitPullRequestDraft,
  Hash,
  LayoutGrid,
  MessageSquareText,
  OctagonX,
  Pause,
  Play,
  RefreshCw,
  RotateCcw,
  Rocket,
  Square,
  SquareTerminal,
  Stamp,
  Trash2,
  Users,
} from 'lucide-react'

import { go } from '../lib/route'
import { asCall } from '../ui/cmd'

import type { Cans } from '../api/web'
import type { CmdProps } from '../ui/cmd'
import type { MenuItem } from '../ui/menu'
import type { ChatRow, MRRow, ReleaseRow, ResearchRow, RolloutRow, TaskRow } from '../lib/types'

const i = 'size-3.5'

export type Inline = {
  key: string
  cmd?: CmdProps
  link?: { href: string; title: string; ci?: boolean }
  merge?: MRRow // the Merge & tag button, which opens its window
  view?: { title: string; onOpen: () => void } // a quiet document icon
}

export type Acts = { inline: Inline[]; menu: (MenuItem | false | undefined | '')[] }

// An inline act as a `⋯` item; false for one with nothing to run or open.
export function inlineItem({ cmd, link, merge, view }: Inline, onMerge?: () => void): MenuItem | false {
  if (view) return { label: view.title, icon: <FileText className={i} />, onSelect: view.onOpen, opens: true }
  if (merge)
    return {
      label: 'Merge & tag',
      icon: <GitMerge className={i} />,
      tone: 'done',
      onSelect: onMerge,
      opens: true,
      sends: true,
    }
  if (link) return { label: link.title, icon: <ExternalLink className={i} />, href: link.href }
  if (!cmd) return false
  const label = typeof cmd.label === 'string' ? cmd.label : (cmd.title ?? cmd.cmd)
  const disabled = cmd.inert ? cmd.title : undefined
  return {
    label,
    icon: cmd.icon,
    ...(asCall(cmd.cmd, cmd.args) ?? { onSelect: cmd.onPress, sends: true }),
    confirm: cmd.confirm,
    tone: cmd.tone,
    safe: cmd.safe,
    start: cmd.start,
    disabled,
  }
}

const some = <T,>(xs: (T | false | undefined | '')[]): T[] => xs.filter((x): x is T => !!x)

const stopIcon = <Square className={i + ' fill-current'} />

export const seenArgs = (t: TaskRow) => (t.seen_id ? { task: t.key, upto: t.seen_id } : { task: t.key })

// Release stays mounted through a running or refused release, so its spinner and error stay on the button.
const releaseSlot = (t: TaskRow) =>
  t.can.release ||
  (!t.closed && !!t.hold?.length) ||
  (['release', 'done'].includes(t.stage ?? '') &&
    (!!t.stopping || (t.act?.cmd === 'release' && t.act.state !== 'done')))

function releaseTitle(t: TaskRow) {
  if (t.can.release) return 'Move to Released and purge'
  if (t.hold?.length) return 'Release held\n\n' + t.hold.join('\n')
  return 'Release waits for the running command'
}

// The task page (`big`) starts the planner from its own form and is already the details.
export function taskActions(t: TaskRow, big?: boolean): Acts {
  return {
    inline: some<Inline>([
      !t.asks &&
        !big &&
        t.can.begin && {
          key: 'start',
          cmd: {
            cmd: 'start',
            args: { task: t.key },
            icon: <Play className={i} />,
            label: 'Start',
            start: 'tasks',
            tone: 'accent',
            solid: true,
            title: 'Start planner',
          },
        },
      !big &&
        t.chat && {
          key: 'chat',
          cmd: {
            cmd: 'focus',
            args: { name: t.chat },
            icon: <SquareTerminal className={i} />,
            label: 'Focus',
            title: "Bring the research chat's workspace forward",
          },
        },
      t.can['task-resume'] && {
        key: 'resume',
        cmd: {
          cmd: 'task-resume',
          args: { task: t.key },
          icon: <Play className={i} />,
          label: 'Continue',
          size: big ? 'md' : 'sm',
          title: 'Continue work on this task',
        },
      },
      t.can.force
        ? {
            key: 'force',
            cmd: {
              cmd: 'force',
              args: { name: t.key },
              icon: <OctagonX className={i} />,
              label: 'Force stop',
              tone: 'fail',
              confirm: 'End its sessions now?',
              size: big ? 'md' : 'sm',
              title: 'End its sessions now',
            },
          }
        : t.can.stop && {
            key: 'stop',
            cmd: {
              cmd: 'stop',
              args: { task: t.key },
              icon: stopIcon,
              label: 'Stop',
              size: big ? 'md' : 'sm',
              title: 'Stop work on this task; running steps finish',
            },
          },
      big &&
        releaseSlot(t) && {
          key: 'release',
          cmd: {
            cmd: 'release',
            args: { task: t.key },
            icon: <Stamp className={i} />,
            label: 'Release',
            tone: 'done',
            size: 'md',
            confirm: 'Move to Released and purge?',
            inert: !t.can.release,
            title: releaseTitle(t),
          },
        },
      !big &&
        t.can.seen && {
          key: 'seen',
          cmd: {
            cmd: 'seen',
            args: seenArgs(t),
            icon: <Eye className={i} />,
            tone: 'you',
            title: 'Mark the MR news seen',
          },
        },
    ]),
    menu: [
      !big && { label: 'Open details', icon: <LayoutGrid className={i} />, onSelect: () => go('task', t.key) },
      { label: 'Copy ' + t.key, icon: <Copy className={i} />, copy: t.key },
      !big &&
        t.chat && {
          label: 'Focus research chat',
          icon: <MessageSquareText className={i} />,
          cmd: 'focus',
          args: { name: t.chat },
        },
      !big &&
        t.can['task-chat'] && {
          label: 'Research chat',
          icon: <MessageSquareText className={i} />,
          onSelect: () => go('task', t.key),
        },
      t.can.card && {
        label: 'Open card in cmux',
        icon: <FileText className={i} />,
        cmd: 'card',
        args: { task: t.key },
      },
      t.can.restart && {
        label: 'Restart planner',
        icon: <RotateCcw className={i} />,
        cmd: 'restart',
        args: { task: t.key },
        start: 'tasks',
        confirm: 'Save and start anew?',
        safe: true,
      },
      t.url && { label: 'Open in Jira', icon: <ExternalLink className={i} />, href: t.url },
      t.can.release && {
        label: 'Release',
        icon: <Stamp className={i} />,
        cmd: 'release',
        args: { task: t.key },
        tone: 'done',
        confirm: 'Move to Released and purge?',
      },
      t.can.purge && {
        label: 'Purge',
        icon: <Trash2 className={i} />,
        cmd: 'purge',
        args: { task: t.key },
        tone: 'fail',
        confirm: 'Purge everything of it?',
      },
      t.can.drop && {
        label: 'Drop card',
        icon: <Trash2 className={i} />,
        cmd: 'drop',
        args: { task: t.key },
        tone: 'fail',
        confirm: 'Drop this card?',
      },
    ],
  }
}

const ci = (url?: string): Inline[] => (url ? [{ key: 'ci', link: { href: url, title: 'Pipeline', ci: true } }] : [])

export function mrActions(m: MRRow, onReviewers?: () => void): Acts {
  const tags = m.can.tags
  return {
    inline: some<Inline>([
      (m.can.stage || m.stage_wait) && {
        key: 'stage',
        cmd: {
          cmd: 'stage',
          args: { mr: m.url },
          icon: <ArrowUpFromLine className={i} />,
          label: 'Stage',
          tone: 'work',
          confirm: 'Deploy branch to stage?',
          inert: !m.can.stage,
          title: m.can.stage
            ? 'Deploy branch to stage'
            : 'pipeline running · Stage opens when the head pipeline finishes',
        },
      },
      m.can.merge &&
        (tags
          ? { key: 'merge', merge: m }
          : {
              key: 'merge',
              cmd: {
                cmd: 'merge',
                args: { mr: m.url, sha: m.sha },
                icon: <GitMerge className={i} />,
                label: 'Merge',
                tone: 'done',
                solid: true,
                confirm: 'Squash and merge?',
                title: 'Merge',
              },
            }),
      m.can.rebase && {
        key: 'rebase',
        cmd: {
          cmd: 'rebase',
          args: { mr: m.url },
          icon: <RefreshCw className={i} />,
          label: 'Rebase',
          tone: 'work',
          confirm: 'Rebase onto target?',
          title: 'Rebase onto target',
        },
      },
      ...ci(m.pipeline_url),
      { key: 'open', link: { href: m.url, title: 'Open the MR' } },
    ]),
    menu: [
      m.can.draft && {
        label: m.draft ? 'Mark ready' : 'Mark as draft',
        icon: m.draft ? <GitPullRequest className={i} /> : <GitPullRequestDraft className={i} />,
        cmd: 'mr-draft',
        args: { mr: m.url, draft: !m.draft },
        // Turning a draft ready tells the reviewers.
        outward: m.draft ? 'Mark ready?' : 'Mark as draft?',
        safe: true,
      },
      m.can.reviewers && {
        label: 'Reviewers',
        icon: <Users className={i} />,
        onSelect: onReviewers,
        opens: true,
        sends: true,
      },
    ],
  }
}

export function releaseActions(r: ReleaseRow): Acts {
  return {
    inline: some<Inline>([
      r.can.tag && {
        key: 'tag',
        cmd: {
          cmd: 'tag',
          args: { mr: r.url, tag: r.next },
          icon: <Hash className={i} />,
          label: 'Tag ' + r.next,
          confirm: 'Create ' + r.next + '?',
          safe: true,
          title: 'Tag ' + r.next,
        },
      },
      r.can.prod && {
        key: 'prod',
        cmd: {
          cmd: 'prod',
          args: { mr: r.url, version: r.tag },
          icon: <Rocket className={i} />,
          label: 'Prod ' + r.tag,
          tone: 'you',
          outline: true,
          confirm: 'Deploy ' + r.tag + ' to prod?',
          title: 'Prod ' + r.tag,
        },
      },
      ...ci(r.pipeline_url),
      { key: 'open', link: { href: r.url, title: 'Open the MR' } },
    ]),
    menu: [
      r.can.tag && {
        label: 'Tag minor',
        icon: <Hash className={i} />,
        cmd: 'tag',
        args: { mr: r.url, minor: true },
        confirm: 'Create a minor tag?',
        safe: true,
      },
      r.can.untrack && {
        label: 'No release',
        icon: <EyeOff className={i} />,
        cmd: 'untrack',
        args: { mr: r.url },
        confirm: 'Drop ' + r.name + ' from releases?',
      },
    ],
  }
}

// The chats on a finished result: its own conversation, or a new one that knows the result.
export function resultActs(id: string, kind: 'research' | 'rollout' | 'deep', can?: Cans): Inline[] {
  return some<Inline>([
    can?.continue && {
      key: 'continue',
      cmd: {
        cmd: 'result-chat',
        args: { id, kind },
        icon: <Play className={i} />,
        label: 'Continue',
        start: 'patrol',
        title: 'Continue the conversation that wrote this result',
      },
    },
    can?.fresh && {
      key: 'fresh',
      cmd: {
        cmd: 'result-chat',
        args: { id, kind, session: 'new' },
        icon: <MessageSquareText className={i} />,
        label: 'Fresh',
        start: 'patrol',
        title: 'Open a new chat on this result',
      },
    },
  ])
}

export function rolloutActions(r: RolloutRow, onReport?: () => void): Acts {
  const id = r.id
  const chats = resultActs(String(id), 'rollout', r.can).map(a => {
    const item = inlineItem(a)
    const label = a.key === 'continue' ? 'Continue chat' : 'New chat'
    return item && { ...item, label, title: a.cmd?.title }
  })
  return {
    inline: some<Inline>([
      r.can.now && {
        key: 'now',
        cmd: {
          cmd: 'rollout-now',
          args: { id },
          icon: <Play className={i} />,
          label: 'Check now',
          title: 'Run the next check now',
        },
      },
      r.can.stop && {
        key: 'stop',
        cmd: {
          cmd: 'rollout-stop',
          args: { id },
          icon: stopIcon,
          label: 'Stop',
          title: 'End the running check',
        },
      },
      onReport && { key: 'report', view: { title: 'Report', onOpen: onReport } },
      ...ci(r.job_url),
      r.mr_url && { key: 'open', link: { href: r.mr_url, title: "Open the deploy's MR" } },
    ]),
    menu: [
      ...chats,
      r.can.shell && {
        label: 'Follow the check',
        icon: <SquareTerminal className={i} />,
        cmd: 'rollout-shell',
        args: { id },
      },
      r.can.extend && { label: 'Check later', icon: <Play className={i} />, cmd: 'rollout-extend', args: { id } },
      r.can.cancel && {
        label: 'Unschedule',
        icon: <CircleSlash className={i} />,
        cmd: 'rollout-cancel',
        args: { id },
        confirm: 'Skip the remaining checks?',
      },
      r.can.delete && {
        label: 'Delete',
        icon: <Trash2 className={i} />,
        cmd: 'rollout-delete',
        args: { id },
        tone: 'fail',
        confirm: 'Delete this deploy?',
      },
    ],
  }
}

export function researchActions(r: ResearchRow): Acts {
  return {
    inline: resultActs(r.slug, 'research', r.can),
    menu: [
      {
        label: 'Delete',
        icon: <Trash2 className={i} />,
        cmd: 'research-delete',
        args: { slug: r.slug },
        tone: 'fail',
        confirm: 'Delete?',
      },
    ],
  }
}

export function chatActions(s: ChatRow): Acts {
  return {
    inline: some<Inline>([
      s.parked
        ? {
            key: 'resume',
            cmd: {
              cmd: 'resume',
              args: { name: s.name },
              icon: <Play className={i} />,
              label: 'Resume',
              start: 'patrol',
              title: 'Resume the chat',
            },
          }
        : {
            key: 'park',
            cmd: {
              cmd: 'park',
              args: { name: s.name },
              icon: <Pause className={i} />,
              label: 'Park',
              title: 'Close it and keep the conversation',
            },
          },
    ]),
    menu: [
      {
        label: 'Delete',
        icon: <Trash2 className={i} />,
        cmd: 'delete',
        args: { name: s.name },
        tone: 'fail',
        confirm: 'Delete?',
      },
    ],
  }
}
