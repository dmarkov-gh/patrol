Owner: designer; loads when a step works on a page it names.

# Your move, messages and boxes

- Your move holds the agents' open asks: the area's title, the text, a monospace command block with a copy button, then
  Done and Refuse (outline) and the AskReply field below them. The block wraps and shows exactly what is copied:
  `cd DIR && COMMAND` in zsh or `cd DIR; COMMAND` in nushell (`app.languages.shell`), the command alone without a
  directory.
- An ask an open approval waits on, in Your move and on the issue page, has instead the field `What to change, or why
  wontfix` over outline Approve (green), Rework and Wontfix (red), the last two inert while it is empty; it has no Send,
  and Enter sends Rework. Its Your move row's verb is `Approve, rework or wontfix`.
- A task offer is a row in Tasks with the same Start, No and requests as on Instructions; a proposed request with a free
  repo has Start task. Both are the Mac's: the pocket page says so and draws no button.
- A message to the user stays open until they press Read; opening a page reads nothing. It shows in three places, each
  capped at 5 rows with `Show more N` for the rest, and an open one counts in the `✋ N` counter and the Your move tab.
  In the sender's Banter it is a turn `Sender → You · MESSAGE` with a `you` dot, its text and a Read button under the
  text; a read one is muted and marked `read`. In Your move it is a row in a group named by the sender: `Read`, the text,
  `message · age` and a Read button at the row's end, never a `you` fill. On the user's member page it is the first tab,
  Messages (the open count), the open ones first with Read and the read ones muted; nothing sits between the tab strip
  and the tab body. Deliveries gives a message to the user Read, and no row to the user Cancel.
- On the pocket page an opened row's card holds what the phone may do. One press: Read on a message and an unseen
  review, Seen on a task's MR news. A second press, Send, `Approve this split` or `Land this change`, under exactly what
  goes: a planner's options and Reply, an issue ask's options below, Refuse and Reply on an agent's ask (Done too when it
  has no command and no bind), Approve on a waiting design under its whole split. A text takes 1000 characters and no
  file. Each send asks Face ID, but for `remote.confirm_minutes` after an accepted one Read and Seen go without it. On a
  phone with a passkey one line of a fixed height at the top of the page says which:
  `Read and Seen need no Face ID until HH:MM`, else `Read and Seen ask Face ID`. A refusal or a cancelled Face ID shows
  red under the buttons and keeps the text; on a phone without a passkey the buttons are inert over a line that points
  to the top of the page.
- An issue ask's card on the pocket page leads with what it is about (`Mockup of #ID`, `Land of #ID`) over the question
  and `Open #ID →`, and takes a groom's and a mockup's approve and reply, a steward question's reply and Continue, and a
  plain Land. A mockup ask shows every shot of its step three in a row with no fold (an exception to `folded`); Approve
  and Rework stay inert until all have loaded. A land ask shows the report, the checks, the review verdict and the
  changed files, the first 8 and then `Show N more`. When the shots or the change moved after the screen loaded, a faint
  line, not a red one, says that nothing went, and the card is read again. The line stays over the reason when the Mac
  takes the ask now; else it also says to look again and press.
- What the phone does not take says why in one faint line: `Drop: only on the Mac, it closes the issue.` for an option,
  the options with one reason together; `Act on the Mac: REASON.` for an ask it refuses whole and for a row it has no
  action for, each kind of row with its own reason.
- The pocket page's tabs filter these rows by where a row leads, each with its count: `Your move` all of them, `Issues`
  an issue's, `Tasks` a task's with its MRs, releases and deploys, `Reviews` a review's. A tab whose one group carries
  its name drops the group header; an empty tab says so. The tabs are a bar fixed at the bottom above the home
  indicator, each with an icon, a label and its count as a badge on the icon (zero muted), the current one in accent
  with a line on top. Each tab keeps its scroll position; a press on the current one scrolls to the top. The bar is
  hidden while a text field has focus. No swipe between tabs.
- The pocket page, also as the app added to the home screen, keeps clear of the status bar and the home indicator. The
  page ends with Reload, on a phone entry in one row with Forget this device. While patrol does not answer, a `fail`
  banner `patrol is not answering · retrying` with Reload stands above the page. A toast stands 12px above the tab bar.
- The app on the home screen with no paired device shows `Pair this app`: iOS keeps its cookies apart from Safari, then
  three steps: pair in Safari from the LAN or Tailnet block, whichever serves the page, delete the icon, add it again.
- Under the waiting rows the pocket page's Issues tab lists every other open issue in `In work · N`, `Queued · N` and
  `Landed · N`, 10 rows each with `Show N more`; an issue with a waiting row is not repeated and the badge counts the
  waiting rows alone. A row holds the state's dot, the title, the state, `#ID`, the running step and the age; a new or
  groomed issue reads `queued`, one held by a dep `waits for #ID`. The stream carries these rows; the issue itself loads
  when opened.
- On that tab a round `New issue` button floats at the right, 12px above the tab bar, and hides with it; the page's end
  stays clear of it. It opens a form over the list: a Back bar, Kind, one text whose first line is the title, its count
  and File issue. An open issue ends with the same field for a comment. A text takes 2000 characters and no file; the
  second press, Send, stands under the kind and the whole text as it goes, and asks Face ID every time. A device files
  10 issues and writes 30 comments an hour. A filed issue opens. An unsent text stays, one for the new issue and one per
  issue, after a refusal, a cancelled Face ID, another tab or a lost stream, until the page reloads; nothing is sent
  again by itself. Such an issue and comment read `from the phone` here, in the issue's Banter and in `issue show`.
- A tap on such a row, or `Open #ID →` in the card of a Your move row that leads to an issue, opens the issue full
  screen: a Back bar named by the tab with `#ID`, the title, the state line, an open ask in a `you` box, the body,
  Done when, Triage, Groom, Shots and mockups (6 of a kind, then `Show N more`), Steps (the last 8), Asks with their
  answers or `closed unanswered`, Conversation (the last 10) and the comment field last; `Earlier N` opens the older
  steps and comments. A comment answers no ask: the open ask holds the controls of its Your move row, and an action is
  answered from that row alone. A shot's caption is its file name when it is plain, else
  `Shot N` or `Mockup N`, and it opens whole with Prev and Next in a bar at the bottom. The list stays under the open
  issue, so Back returns to the same place with typed texts kept; the page's Reload and Forget this device are the
  list's alone. A closed issue does not open: it reads `This issue is closed or gone.`, over the
  comment not sent yet, read-only, when there is one.
- Who a box writes to: task Activity and the planner's question in Your move to the planner; a part's ask to the foreman; a review's
  Banter to the reviewer once a review step started, else to the inspector, and its pick to the inspector; an issue's
  Banter box and the reply field of its ask to the steward; a member page's box to that member.
