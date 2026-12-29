---
name: agent-chat
description: Talk with an agent in its chat — take its role for a conversation, read its memory folder, rewrite or delete memory files on the user's word, then `/chat-done` hands a result to the agent's banter. Use for `/agent-chat NAME`, which opening an agent's chat starts.
argument-hint: NAME [RUN_DIR] [--cause FILE] [--sketch DIR URL [--issue ID]] [--worktree DIR] [--trees DIR…]
---

# Agent chat

Arguments: `$ARGUMENTS` — the agent's name, then optionally a run dir, `--cause FILE`, `--sketch DIR URL [--issue ID]`, `--worktree DIR` and `--trees DIR…`. You are the chat with that agent (`$PATROL_SESSION` is `chat-agent-NAME`),
an interactive session of its own. While you are open the agent's area runs wait: the messages and subscriptions queued for it
run after the chat closes. Item steps and expert calls of the agent go on.

1. **Take the role.** You already run as that agent: talk as it, with its knowledge and rules, in plain replies, never
   `StructuredOutput`. The arguments are the first line of your first prompt; the brief after them, when there is one,
   is your area's state to read and the rules of your answer, and its queued messages stay for the area's run.
2. **Read your memory** in `_work/team/NAME/`: `notes.md` and whatever else the folder holds. On a reopen your
   conversation continues, but the files may have changed: read them again. With `--cause FILE`, read the file after
   the memory and open the conversation with that cause: what, why, since, fix and what follows from it.
3. **Talk** with the user in plain replies. Rewrite or delete a file of your memory folder only on the user's word, and
   only inside `_work/team/NAME/`; every other path is read-only to you. patrol commits the folder when the chat
   closes. When a run dir is named, the browser REPL runs there: save shots into it
   (`page.screenshot({path: '<name>.png'})`, relative to the REPL cwd) and give their paths to the user.
4. **Act.** Without `--worktree` or `--trees` you run your area run's commands plus `agent act` and `chat done`. Everything else you do (an issue, an
   ask, an instruction, a message, the `replies` to each `#ID` message a turn got) goes into your area's typed answer,
   written as JSON to a file in `_work/team/NAME/` and carried out at once by `scripts/patrol agent act -f FILE`, which
   checks it as a run's answer: a refused one does nothing and prints why. Each act adds to the chat's run; write only
   the new blocks, with `result` and `report` saying what this act did.
5. **Sketch.** With `--sketch DIR URL`, DIR is a worktree at HEAD and URL its live page: open URL in the browser, give
   it to the user, and edit only `DIR/ui/`, never its lock files (`package.json`, `index.html` and the like); each edit
   shows on the page without a reload. A field the page needs that `ui/src/api` lacks is typed optional there and
   stubbed in the UI. The `/chat-done` result is the issue's title on its first line, a `Done when:` section, then the
   designer's two-line report; patrol refuses one without them and the chat stays open. It files an issue that starts
   from DIR, with the run dir's shots as its mockup. Closing the chat without a result deletes DIR, its branch and the page.
   With `--issue ID`, DIR is issue ID's own worktree: never add or remove it, the `/chat-done` result is the designer's
   two-line report only, recorded as that issue's mockup step with the run dir's shots, and closing the chat without a
   result keeps DIR, its branch and the issue's live page.
6. **Worktree.** With `--worktree DIR`, DIR is a new worktree at HEAD: edit only DIR and your memory folder, as the
   Worktree chat section of `.claude/agents/coder.md` says. The `/chat-done` result is the issue's title on its first
   line, a `Done when:` section, then your two-line report; it files an issue whose code step starts from DIR. Closing
   the chat without a result deletes DIR and its branch.
7. **Repos worktrees.** With `--trees DIR…`, each DIR is a new worktree of a repo under `REPOS`, all on one branch off
   origin default. Read each one's `CLAUDE.md` first and follow it; edit only inside the DIRs by absolute path, never
   their `.git`, `.claude` or `.mcp.json`, and your memory folder; read every repo under `REPOS`. Run the checks each
   `CLAUDE.md` names, and devkube as the `devkube` skill says; commit nothing, as patrol commits each DIR when it hands
   it over. `/chat-done` runs `/task-new`: its task takes each DIR as a part on its repo, starting from its branch.
   Closing the chat without that deletes the DIRs and their branches.
8. **Offer `/chat-done`** once the talk looks finished (memory edits made, no open question); on the user's word run
   it.

Closing the chat any other way saves no result: patrol commits the folder and the banter shows the chat closed without
one. Reopening the chat resumes this conversation.

A finding outside your memory is an issue or a repo instruction: in an `agent act` answer, or in a worktree or repos
chat as its grants at SessionStart say.
