-- +migrate Up
-- replaces: 20261213071613_schema.sql 20261213120000_issue_epic.sql 20261213120001_feature_hidden.sql 20261213120002_item_pull.sql

CREATE TABLE jira_issue (
    key     TEXT    PRIMARY KEY,
    summary TEXT    NOT NULL,
    status  TEXT    NOT NULL,
    type    TEXT,
    is_epic INTEGER NOT NULL DEFAULT 0 CHECK (is_epic IN (0, 1)),
    open    INTEGER NOT NULL CHECK (open IN (0, 1)),
    rank    INTEGER NOT NULL DEFAULT 0
, epic_key TEXT NOT NULL DEFAULT '', epic_title TEXT NOT NULL DEFAULT '') STRICT;

CREATE TABLE task (
    key        TEXT    PRIMARY KEY,
    card       INTEGER NOT NULL DEFAULT 0 CHECK (card IN (0, 1)),
    title      TEXT    NOT NULL DEFAULT '',
    status     TEXT    NOT NULL DEFAULT '',
    epic       TEXT    NOT NULL DEFAULT '',
    epic_title TEXT    NOT NULL DEFAULT '',
    links      TEXT    NOT NULL DEFAULT '',
    merged     TEXT    NOT NULL DEFAULT '',
    ship_auto  INTEGER NOT NULL DEFAULT 0 CHECK (ship_auto IN (0, 1)),
    jira_scope TEXT    NOT NULL DEFAULT '',
    stage      TEXT    NOT NULL DEFAULT 'research' CHECK (stage IN ('research', 'design', 'parts', 'release', 'done')),
    stage_at   INTEGER NOT NULL DEFAULT 0,
    design     TEXT    NOT NULL DEFAULT '' CHECK (design = '' OR json_valid(design)),
    hold       TEXT    NOT NULL DEFAULT '',
    next_imported INTEGER NOT NULL DEFAULT 0, run TEXT NOT NULL DEFAULT '' CHECK (run IN ('', 'start', 'stop'))) STRICT;

CREATE TABLE debrief (
    task_key TEXT    PRIMARY KEY,
    at       INTEGER NOT NULL,
    journal  TEXT    NOT NULL,
    done_at  INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE mark (
    name  TEXT    PRIMARY KEY,
    value TEXT    NOT NULL,
    at    INTEGER NOT NULL
) STRICT;

CREATE TABLE intake (
    leader TEXT    PRIMARY KEY CHECK (leader IN ('steward', 'foreman', 'inspector')),
    "on"   INTEGER NOT NULL CHECK ("on" IN (0, 1)),
    by     TEXT    NOT NULL,
    at     INTEGER NOT NULL
) STRICT;

CREATE TABLE call (
    id      INTEGER PRIMARY KEY,
    at      INTEGER NOT NULL,
    session TEXT    NOT NULL,
    command TEXT    NOT NULL,
    verdict TEXT    NOT NULL,
    reason  TEXT    NOT NULL,
    result  TEXT    NOT NULL DEFAULT ''
, took_ms INTEGER, env TEXT NOT NULL DEFAULT '') STRICT;

CREATE TABLE security_result (
    id     TEXT    PRIMARY KEY,
    at     INTEGER NOT NULL,
    area   TEXT    NOT NULL,
    what   TEXT    NOT NULL,
    ok     INTEGER NOT NULL CHECK (ok IN (0, 1)),
    detail TEXT    NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE mr (
    url          TEXT    PRIMARY KEY,
    state        TEXT    NOT NULL,
    sha          TEXT    NOT NULL,
    pipeline     TEXT,
    pipeline_id  INTEGER NOT NULL DEFAULT 0,
    merge_status TEXT    NOT NULL,
    approved_by  TEXT    NOT NULL CHECK (json_valid(approved_by) AND json_type(approved_by) = 'array'),
    todo         TEXT    NOT NULL CHECK (json_valid(todo) AND json_type(todo) = 'array')
) STRICT;

CREATE TABLE mr_event (
    id         INTEGER PRIMARY KEY,
    task_key   TEXT    NOT NULL,
    text       TEXT    NOT NULL,
    action     INTEGER NOT NULL CHECK (action IN (0, 1)),
    at         INTEGER NOT NULL,
    cleared_at INTEGER NOT NULL DEFAULT 0,
    seen_at    INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE rollout (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    repo      TEXT    NOT NULL,
    service   TEXT    NOT NULL,
    env       TEXT    NOT NULL,
    ref       TEXT    NOT NULL,
    sha       TEXT    NOT NULL,
    base      TEXT    NOT NULL DEFAULT '',
    job_url   TEXT    NOT NULL DEFAULT '',
    status    TEXT    NOT NULL,
    claude_id TEXT    NOT NULL DEFAULT '',
    deploy_at INTEGER NOT NULL,
    run_at    INTEGER NOT NULL DEFAULT 0,
    done_at   INTEGER NOT NULL DEFAULT 0, profile TEXT NOT NULL DEFAULT '',
    UNIQUE (env, service, ref, sha)
) STRICT;

CREATE TABLE rollout_mr (
    rollout_id INTEGER NOT NULL REFERENCES rollout (id),
    mr_url     TEXT    NOT NULL,
    task_key   TEXT    NOT NULL,
    signals    TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (rollout_id, mr_url)
) STRICT;

CREATE TABLE rollout_check (
    rollout_id INTEGER NOT NULL REFERENCES rollout (id),
    name       TEXT    NOT NULL,
    delay      INTEGER NOT NULL DEFAULT 0,
    due_at     INTEGER NOT NULL,
    started_at INTEGER NOT NULL DEFAULT 0,
    attempts   INTEGER NOT NULL DEFAULT 0,
    routed     INTEGER NOT NULL DEFAULT 0,
    verdict    TEXT    NOT NULL DEFAULT '',
    text       TEXT    NOT NULL DEFAULT '',
    at         INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (rollout_id, name)
) STRICT;

CREATE TABLE instruction_repo (
    instruction_id INTEGER NOT NULL REFERENCES instruction (id),
    repo           TEXT    NOT NULL,
    task_key       TEXT    NOT NULL DEFAULT '',
    mr_url         TEXT    NOT NULL DEFAULT '',
    note           TEXT    NOT NULL DEFAULT '',
    done_at        INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (instruction_id, repo)
) STRICT;

CREATE TABLE proposal (
    id            INTEGER PRIMARY KEY,
    task          TEXT    NOT NULL DEFAULT '',
    item          INTEGER NOT NULL DEFAULT 0,
    author        TEXT    NOT NULL,
    target        TEXT    NOT NULL CHECK (target IN ('repo', 'lane', 'local', 'file')),
    repo          TEXT    NOT NULL DEFAULT '',
    branch        TEXT    NOT NULL DEFAULT '',
    root          TEXT    NOT NULL CHECK (root != ''),
    path          TEXT    NOT NULL CHECK (path != ''),
    why           TEXT    NOT NULL CHECK (why != ''),
    content       BLOB    NOT NULL,
    sha           TEXT    NOT NULL,
    base          TEXT    NOT NULL DEFAULT '',
    exec          INTEGER NOT NULL DEFAULT 0 CHECK (exec IN (0, 1)),
    state         TEXT    NOT NULL CHECK (state IN ('open', 'waiting', 'applied', 'rejected', 'superseded')),
    note          TEXT    NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    decided_at    INTEGER NOT NULL DEFAULT 0,
    applied_patch TEXT    NOT NULL DEFAULT '', fork TEXT NOT NULL DEFAULT '',
    CHECK (task = '' OR item = 0)
) STRICT;

CREATE TABLE item_doc (
    id      INTEGER PRIMARY KEY,
    item    INTEGER NOT NULL REFERENCES item (id),
    kind    TEXT    NOT NULL,
    version INTEGER NOT NULL,
    at      INTEGER NOT NULL,
    actor   TEXT    NOT NULL,
    body    TEXT    NOT NULL CHECK (json_valid(body)),
    UNIQUE (item, kind, version)
) STRICT;

CREATE TABLE item_step (
    id      INTEGER PRIMARY KEY,
    item    INTEGER NOT NULL REFERENCES item (id),
    attempt INTEGER NOT NULL,
    step    TEXT    NOT NULL,
    round   INTEGER NOT NULL CHECK (round > 0),
    role    TEXT    NOT NULL,
    model   TEXT    NOT NULL DEFAULT '',
    effort  TEXT    NOT NULL DEFAULT '',
    session TEXT    NOT NULL DEFAULT '',
    pid     INTEGER NOT NULL DEFAULT 0,
    started INTEGER NOT NULL,
    ended   INTEGER NOT NULL DEFAULT 0,
    result  TEXT    NOT NULL DEFAULT '',
    output  TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(output)),
    tree    TEXT    NOT NULL DEFAULT '',
    tokens  INTEGER NOT NULL DEFAULT 0,
    minutes INTEGER NOT NULL DEFAULT 0, base TEXT NOT NULL DEFAULT '', slept INTEGER NOT NULL DEFAULT 0,
    UNIQUE (item, attempt, step, round),
    CHECK ((ended = 0) = (result = ''))
) STRICT;

CREATE TABLE item_finding (
    item       INTEGER NOT NULL REFERENCES item (id),
    n          INTEGER NOT NULL CHECK (n > 0),
    step       INTEGER NOT NULL REFERENCES item_step (id),
    "check"    TEXT    NOT NULL,
    severity   TEXT    NOT NULL CHECK (severity IN ('blocker', 'should', 'nit', 'question')),
    path       TEXT    NOT NULL DEFAULT '',
    line       INTEGER NOT NULL DEFAULT 0,
    text       TEXT    NOT NULL,
    fix        TEXT    NOT NULL DEFAULT '',
    confidence INTEGER NOT NULL DEFAULT 0 CHECK (confidence BETWEEN 0 AND 100),
    verified   INTEGER NOT NULL DEFAULT 0 CHECK (verified IN (0, 1)),
    status     TEXT    NOT NULL DEFAULT '' CHECK (status IN ('', 'picked', 'posted', 'dropped', 'refuted')),
    PRIMARY KEY (item, n)
) STRICT;

CREATE TABLE item_early (
    item   INTEGER NOT NULL REFERENCES item (id),
    step   TEXT    NOT NULL,
    result TEXT    NOT NULL,
    output TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(output)),
    at     INTEGER NOT NULL,
    PRIMARY KEY (item, step)
) STRICT;

CREATE TABLE review_rule (
    id      INTEGER PRIMARY KEY,
    authors TEXT    NOT NULL DEFAULT '[]' CHECK (json_valid(authors) AND json_type(authors) = 'array'),
    repos   TEXT    NOT NULL DEFAULT '[]' CHECK (json_valid(repos) AND json_type(repos) = 'array'),
    level   TEXT    NOT NULL CHECK (level IN ('review', 'comment', 'approve')),
    created INTEGER NOT NULL,
    CHECK (json_array_length(authors) > 0 OR json_array_length(repos) > 0)
) STRICT;

CREATE TABLE "devkube_lease" (
    context    TEXT    NOT NULL,
    namespace  TEXT    NOT NULL,
    task       TEXT    NOT NULL,
    worktree   TEXT    NOT NULL,
    session    TEXT    NOT NULL,
    started_at INTEGER NOT NULL, part INTEGER NOT NULL DEFAULT 0, tools INTEGER NOT NULL DEFAULT 0, full INTEGER NOT NULL DEFAULT 0, host TEXT NOT NULL DEFAULT '', host_added INTEGER NOT NULL DEFAULT 0, sets TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (context, namespace)
) STRICT;

CREATE TABLE disk_sample (
    at        INTEGER NOT NULL,
    class     TEXT    NOT NULL,
    bytes     INTEGER NOT NULL,
    files     INTEGER NOT NULL,
    oldest_at INTEGER NOT NULL,
    PRIMARY KEY (at, class)
) STRICT;

CREATE TABLE area_cleared (
    area TEXT    PRIMARY KEY,
    run  INTEGER NOT NULL,
    at   INTEGER NOT NULL,
    by   TEXT    NOT NULL
) STRICT;

CREATE TABLE "devkube_wait" (
    context   TEXT    NOT NULL,
    namespace TEXT    NOT NULL,
    task      TEXT    NOT NULL,
    part      INTEGER NOT NULL DEFAULT 0,
    session   TEXT    NOT NULL,
    queued_at INTEGER NOT NULL,
    told_at   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (context, namespace, task, part)
) STRICT;

CREATE TABLE task_item (
    id         INTEGER PRIMARY KEY,
    task_key   TEXT    NOT NULL,
    kind       TEXT    NOT NULL DEFAULT 'plain' CHECK (kind IN ('plain', 'rollout')),
    env        TEXT    NOT NULL DEFAULT '',
    service    TEXT    NOT NULL DEFAULT '',
    part       TEXT    NOT NULL DEFAULT '',
    text       TEXT    NOT NULL,
    state      TEXT    NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'done', 'dropped')),
    closed_by  TEXT    NOT NULL DEFAULT '',
    why        TEXT    NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    closed_at  INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE session (
    name       TEXT    PRIMARY KEY,
    kind       TEXT    NOT NULL CHECK (kind IN ('planner', 'rollout', 'chat', 'shell', 'step')),
    item_kind  TEXT    NOT NULL DEFAULT '' CHECK (item_kind IN ('', 'issue', 'part', 'review')),
    state      TEXT    NOT NULL,
    task_key   TEXT    NOT NULL DEFAULT '',
    repo       TEXT    NOT NULL DEFAULT '',
    branch     TEXT    NOT NULL DEFAULT '',
    cwd        TEXT    NOT NULL DEFAULT '',
    title      TEXT    NOT NULL DEFAULT '',
    claude_id  TEXT    NOT NULL DEFAULT '',
    workspace  TEXT    NOT NULL DEFAULT '',
    surface    TEXT    NOT NULL DEFAULT '',
    pid        INTEGER NOT NULL DEFAULT 0,
    chrome     INTEGER NOT NULL DEFAULT 0 CHECK (chrome IN (0, 1)),
    clear      TEXT    NOT NULL DEFAULT '',
    wind       TEXT    NOT NULL DEFAULT '',
    wind_at    INTEGER NOT NULL DEFAULT 0,
    wind_note  TEXT    NOT NULL DEFAULT '',
    busy_at    INTEGER NOT NULL DEFAULT 0,
    idle_at    INTEGER NOT NULL DEFAULT 0,
    started_at INTEGER NOT NULL,
    ended_at   INTEGER NOT NULL DEFAULT 0,
    browser    INTEGER NOT NULL DEFAULT 0 CHECK (browser IN (0, 1))
, caller TEXT NOT NULL DEFAULT '', hand_in TEXT NOT NULL DEFAULT '', pid_start INTEGER NOT NULL DEFAULT 0, profile TEXT NOT NULL DEFAULT '') STRICT;

CREATE TABLE "instruction" (
    id         INTEGER PRIMARY KEY,
    text       TEXT    NOT NULL CHECK (text != ''),
    detail     TEXT    NOT NULL DEFAULT '',
    target     TEXT    NOT NULL DEFAULT '',
    source     TEXT    NOT NULL,
    state      TEXT    NOT NULL DEFAULT 'on' CHECK (state IN ('proposed', 'on', 'off-asked', 'off')),
    ask_off    INTEGER NOT NULL DEFAULT 0 CHECK (ask_off IN (0, 1)),
    reason     TEXT    NOT NULL DEFAULT '',
    asker      TEXT    NOT NULL DEFAULT '',
    repo       TEXT    NOT NULL DEFAULT '',
    rejected   TEXT    NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;

CREATE TABLE area_run (
    id      INTEGER PRIMARY KEY,
    area    TEXT    NOT NULL,
    kind    TEXT    NOT NULL CHECK (kind IN ('call', 'deep', 'message', 'chat')),
    session TEXT    NOT NULL DEFAULT '',
    head    TEXT    NOT NULL DEFAULT '',
    started INTEGER NOT NULL,
    ended   INTEGER NOT NULL DEFAULT 0,
    result  TEXT    NOT NULL DEFAULT '',
    output  TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(output)),
    outcome TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(outcome)),
    tokens  INTEGER NOT NULL DEFAULT 0,
    minutes INTEGER NOT NULL DEFAULT 0,
    daily   INTEGER NOT NULL DEFAULT 0, item INTEGER NOT NULL DEFAULT 0, sketch TEXT NOT NULL DEFAULT '', cause TEXT NOT NULL DEFAULT '', messages INTEGER NOT NULL DEFAULT 0, asked INTEGER NOT NULL DEFAULT 0,
    CHECK ((ended = 0) = (result = ''))
) STRICT;

CREATE TABLE power (
    feature   TEXT    PRIMARY KEY,
    "on"      INTEGER NOT NULL DEFAULT 0 CHECK ("on" IN (0, 1)),
    by        TEXT    NOT NULL DEFAULT '',
    at        INTEGER NOT NULL DEFAULT 0,
    wanted_at INTEGER NOT NULL DEFAULT 0,
    needed_at INTEGER NOT NULL DEFAULT 0,
    requested TEXT    NOT NULL DEFAULT '' CHECK (requested IN ('', 'start', 'stop')),
    tried_at  INTEGER NOT NULL DEFAULT 0,
    error     TEXT    NOT NULL DEFAULT '',
    slept_at  INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE worktree_base (
    repo   TEXT NOT NULL,
    branch TEXT NOT NULL,
    sha    TEXT NOT NULL,
    PRIMARY KEY (repo, branch)
);

CREATE TABLE task_item_dep (
    item    INTEGER NOT NULL REFERENCES task_item (id) ON DELETE CASCADE,
    part    INTEGER REFERENCES item (id) ON DELETE CASCADE,
    on_item INTEGER REFERENCES task_item (id) ON DELETE CASCADE,
    CHECK ((part IS NULL) != (on_item IS NULL))
) STRICT;

CREATE TABLE "item_artifact" (
    id      INTEGER PRIMARY KEY,
    item    INTEGER NOT NULL REFERENCES item (id),
    step    INTEGER REFERENCES item_step (id),
    comment INTEGER,
    ask     INTEGER,
    kind    TEXT    NOT NULL,
    path    TEXT    NOT NULL CHECK (path != ''),
    label   TEXT    NOT NULL DEFAULT '',
    at      INTEGER NOT NULL
) STRICT;

CREATE TABLE worktree_rebase (
    repo   TEXT NOT NULL,
    branch TEXT NOT NULL,
    PRIMARY KEY (repo, branch)
);

CREATE TABLE "event" (
    seq     INTEGER PRIMARY KEY AUTOINCREMENT,
    at      INTEGER NOT NULL,
    kind    TEXT    NOT NULL,
    actor   TEXT    NOT NULL,
    text    TEXT    NOT NULL DEFAULT '',
    item    INTEGER NOT NULL DEFAULT 0,
    step    INTEGER NOT NULL DEFAULT 0,
    task    TEXT    NOT NULL DEFAULT '',
    session TEXT    NOT NULL DEFAULT '',
    payload TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(payload))
) STRICT;

CREATE TABLE "launch" (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    session      TEXT    NOT NULL,
    kind         TEXT    NOT NULL,
    task_key     TEXT    NOT NULL DEFAULT '',
    claude_id    TEXT    NOT NULL,
    transcript   TEXT    NOT NULL,
    model        TEXT    NOT NULL DEFAULT '',
    effort       TEXT    NOT NULL DEFAULT '',
    started      INTEGER NOT NULL,
    last         INTEGER NOT NULL DEFAULT 0,
    tokens       INTEGER NOT NULL DEFAULT 0,
    minutes      INTEGER NOT NULL DEFAULT 0,
    calls        TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(calls)),
    size         INTEGER NOT NULL DEFAULT 0,
    done         INTEGER NOT NULL DEFAULT 0 CHECK (done IN (0, 1)),
    profile      TEXT    NOT NULL DEFAULT '',
    base_tokens  INTEGER NOT NULL DEFAULT 0,
    base_minutes INTEGER NOT NULL DEFAULT 0,
    base_calls   TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(base_calls)),
    usage        TEXT    NOT NULL DEFAULT '' CHECK (usage = '' OR json_valid(usage)),
    base_usage   TEXT    NOT NULL DEFAULT '' CHECK (base_usage = '' OR json_valid(base_usage)), expected TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(expected)), reported TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(reported)),
    UNIQUE (session, claude_id)
) STRICT;

CREATE TABLE "job_run" (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    job         TEXT    NOT NULL,
    owner       TEXT    NOT NULL,
    feature     TEXT    NOT NULL,
    started     INTEGER NOT NULL,
    ended       INTEGER,
    took        INTEGER NOT NULL DEFAULT 0,
    status      TEXT    NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'done', 'failed', 'lost')),
    error       TEXT    NOT NULL DEFAULT '',
    exit        INTEGER NOT NULL DEFAULT 0,
    fingerprint TEXT    NOT NULL DEFAULT '',
    fresh       INTEGER NOT NULL DEFAULT 0,
    output      TEXT    NOT NULL DEFAULT '',
    pid         INTEGER,
    spool       TEXT,
    deadline    INTEGER
) STRICT;

CREATE TABLE "item" (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    created        INTEGER NOT NULL,
    updated        INTEGER NOT NULL,
    kind           TEXT    NOT NULL DEFAULT 'issue' CHECK (kind IN ('issue', 'part', 'review')),
    category       TEXT    NOT NULL CHECK (kind = 'issue' OR category = ''),
    origin         TEXT    NOT NULL,
    parent         INTEGER REFERENCES item (id) ON DELETE SET NULL,
    task           TEXT    NOT NULL DEFAULT '' CHECK ((kind = 'part') = (task != '')),
    name           TEXT    NOT NULL DEFAULT '',
    repo           TEXT    NOT NULL DEFAULT '' CHECK ((kind = 'issue') = (repo = '')),
    branch         TEXT    NOT NULL DEFAULT '',
    mr             TEXT    NOT NULL DEFAULT '',
    transcript     TEXT    NOT NULL DEFAULT '',
    title          TEXT    NOT NULL CHECK (title != ''),
    body           TEXT    NOT NULL DEFAULT '',
    state          TEXT    NOT NULL DEFAULT 'new'
        CHECK (state IN ('new', 'groomed', 'waiting', 'working', 'asking', 'landed', 'done', 'wontfix', 'merged')),
    waiting_reason TEXT    NOT NULL DEFAULT '',
    waiting_ref    TEXT    NOT NULL DEFAULT '',
    size           TEXT    NOT NULL DEFAULT '',
    shape          TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(shape)),
    files          TEXT    NOT NULL DEFAULT '[]' CHECK (json_valid(files)),
    attempt        INTEGER NOT NULL DEFAULT 0,
    merged_into    INTEGER REFERENCES item (id),
    sha            TEXT    NOT NULL DEFAULT '',
    move           TEXT    NOT NULL DEFAULT '',
    closed         INTEGER NOT NULL DEFAULT 0,
    author         TEXT    NOT NULL DEFAULT '',
    head           TEXT    NOT NULL DEFAULT '',
    base           TEXT    NOT NULL DEFAULT '',
    reply_at       TEXT    NOT NULL DEFAULT '',
    replies        TEXT    NOT NULL DEFAULT '[]' CHECK (json_valid(replies) AND json_type(replies) = 'array'),
    verdict        TEXT    NOT NULL DEFAULT '',
    auto           INTEGER NOT NULL DEFAULT 0 CHECK (auto IN (0, 1)),
    ready          INTEGER NOT NULL DEFAULT 0 CHECK (ready IN (0, 1)),
    draft          INTEGER NOT NULL DEFAULT 0 CHECK (draft IN (0, 1)),
    pipeline       TEXT    NOT NULL DEFAULT '',
    reviewer       TEXT    NOT NULL DEFAULT '',
    described      TEXT    NOT NULL DEFAULT '',
    skips          TEXT    NOT NULL DEFAULT '{}',
    commented      INTEGER NOT NULL DEFAULT 0 CHECK (commented IN (0, 1)),
    unseen         INTEGER NOT NULL DEFAULT 0 CHECK (unseen IN (0, 1)),
    plan_ref       TEXT    NOT NULL DEFAULT '',
    deps           TEXT    NOT NULL DEFAULT '[]',
    run            TEXT    NOT NULL DEFAULT '' CHECK (run IN ('', 'start', 'stop')),
    dropped_deps   TEXT    NOT NULL DEFAULT '[]',
    rev            INTEGER NOT NULL DEFAULT 0, verified_deps TEXT NOT NULL DEFAULT '[]', level TEXT NOT NULL DEFAULT '', level_by TEXT NOT NULL DEFAULT '', approvals TEXT NOT NULL DEFAULT '[]', done_checked INTEGER NOT NULL DEFAULT 0, main_red TEXT NOT NULL DEFAULT '[]', awaits_build INTEGER NOT NULL DEFAULT 0, flaky TEXT NOT NULL DEFAULT '[]', filed_by INTEGER NOT NULL DEFAULT 0, filed_step TEXT NOT NULL DEFAULT '', passed_deps TEXT NOT NULL DEFAULT '[]', gate_replay TEXT NOT NULL DEFAULT '', from_phone INTEGER NOT NULL DEFAULT 0,
    CHECK ((state = 'waiting') = (waiting_reason != '')),
    CHECK ((state = 'merged') = (merged_into IS NOT NULL))
) STRICT;

CREATE TABLE "delivery" (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    at                 INTEGER NOT NULL,
    channel            TEXT    NOT NULL,
    recipient          TEXT    NOT NULL,
    sender             TEXT    NOT NULL,
    body               TEXT    NOT NULL,
    taken_by_run       INTEGER REFERENCES area_run (id),
    transport          TEXT    NOT NULL DEFAULT 'queued' CHECK (transport IN ('queued', 'delivered', 'read', 'failed')),
    conversation       TEXT    CHECK (conversation IN ('open', 'answered', 'closed')),
    attempts           INTEGER NOT NULL DEFAULT 0,
    delivered_at       INTEGER NOT NULL DEFAULT 0,
    read_at            INTEGER NOT NULL DEFAULT 0,
    answered_at        INTEGER NOT NULL DEFAULT 0,
    closed_at          INTEGER NOT NULL DEFAULT 0,
    failed_at          INTEGER NOT NULL DEFAULT 0,
    timeout_at         INTEGER NOT NULL DEFAULT 0,
    reason             TEXT    NOT NULL DEFAULT '',
    closed_by          TEXT    NOT NULL DEFAULT '',
    last_error         TEXT    NOT NULL DEFAULT '',
    cause_event        INTEGER NOT NULL DEFAULT 0,
    cause_subscription INTEGER NOT NULL DEFAULT 0,
    cause_command      INTEGER NOT NULL DEFAULT 0,
    kind               TEXT    NOT NULL DEFAULT 'message'
        CHECK (kind IN ('message', 'question', 'action', 'proposal', 'instruction', 'deep', 'reply')),
    reply_to           INTEGER NOT NULL DEFAULT 0,
    item               INTEGER NOT NULL DEFAULT 0,
    task               TEXT    NOT NULL DEFAULT '',
    about_run          INTEGER NOT NULL DEFAULT 0,
    ref                TEXT    NOT NULL DEFAULT '',
    payload            TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(payload)), cause_delivery INTEGER NOT NULL DEFAULT 0, not_before INTEGER NOT NULL DEFAULT 0, blocks TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(blocks)), expects TEXT NOT NULL DEFAULT 'none' CHECK (expects IN ('answer', 'ack', 'none')), cause_step INTEGER NOT NULL DEFAULT 0,
    CHECK ((conversation IS NOT NULL) = (kind IN ('question', 'action', 'proposal', 'instruction')))
) STRICT;

CREATE TABLE "subscription" (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    subscriber    TEXT    NOT NULL,
    kind          TEXT    NOT NULL DEFAULT '',
    item          INTEGER NOT NULL DEFAULT 0,
    task          TEXT    NOT NULL DEFAULT '',
    -- payload key -> string value, every pair must equal the event's
    match         TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(match)),
    -- seconds after the event
    delay         INTEGER NOT NULL DEFAULT 0,
    -- unix time of a time-only subscription
    at            INTEGER NOT NULL DEFAULT 0,
    text          TEXT    NOT NULL,
    standing      INTEGER NOT NULL DEFAULT 0 CHECK (standing IN (0, 1)),
    -- the last event handled
    seq           INTEGER NOT NULL DEFAULT 0,
    state         TEXT    NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'fired', 'cancelled', 'expired', 'failed')),
    -- unix time the matched event waiting out its delay is due, 0 for none
    due           INTEGER NOT NULL DEFAULT 0,
    created       INTEGER NOT NULL,
    fingerprint   TEXT    NOT NULL DEFAULT '',
    fixed         INTEGER NOT NULL DEFAULT 0,
    -- unix time it left `open`, 0 while open
    closed_at     INTEGER NOT NULL DEFAULT 0,
    -- why it closed; while open, the last delivery error
    reason        TEXT    NOT NULL DEFAULT '',
    fired_count   INTEGER NOT NULL DEFAULT 0,
    last_fired_at INTEGER NOT NULL DEFAULT 0,
    -- consecutive failed deliveries
    failures      INTEGER NOT NULL DEFAULT 0,
    -- unix time an open subscription closes unfired, 0 for never
    expires_at    INTEGER NOT NULL DEFAULT 0
, quiet INTEGER NOT NULL DEFAULT 0) STRICT;

CREATE TABLE pin_setting (
    key   TEXT PRIMARY KEY CHECK (key IN ('place', 'fold')),
    value TEXT NOT NULL
) STRICT;

CREATE TABLE "account_usage" (
    account     TEXT    NOT NULL,
    "window"    TEXT    NOT NULL,
    utilization REAL    NOT NULL,
    resets_at   INTEGER NOT NULL DEFAULT 0,
    status      TEXT    NOT NULL DEFAULT '',
    seen_at     INTEGER NOT NULL,
    PRIMARY KEY (account, "window")
) STRICT;

CREATE TABLE "account_limit" (
    account        TEXT    PRIMARY KEY,
    rejected_until INTEGER NOT NULL DEFAULT 0,
    seen_at        INTEGER NOT NULL
) STRICT;

CREATE TABLE pin (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    page    TEXT NOT NULL DEFAULT 'patrol',
    route   TEXT NOT NULL,
    kind    TEXT NOT NULL CHECK (kind IN ('member', 'feature', 'page', 'record')),
    widget  TEXT NOT NULL,
    cols    INTEGER NOT NULL CHECK (cols BETWEEN 1 AND 4),
    rows    INTEGER NOT NULL CHECK (rows BETWEEN 1 AND 2),
    ord     INTEGER NOT NULL,
    created INTEGER NOT NULL,
    UNIQUE (page, route, widget)
) STRICT;

CREATE TABLE machine_sample (
    at         INTEGER PRIMARY KEY,
    tiers      TEXT CHECK (tiers IS NULL OR json_valid(tiers)),
    cpu_usage  REAL,
    all_power  REAL,
    cpu_power  REAL,
    gpu_power  REAL,
    ane_power  REAL,
    ram_power  REAL,
    sys_power  REAL,
    cpu_temp   REAL,
    gpu_temp   REAL,
    ram_used   INTEGER,
    ram_total  INTEGER,
    swap_used  INTEGER,
    swap_total INTEGER
, mem_pressure INTEGER) STRICT;

CREATE TABLE machine_proc (
    at      INTEGER NOT NULL,
    pid     INTEGER NOT NULL,
    ppid    INTEGER NOT NULL,
    cpu     REAL    NOT NULL,
    rss     INTEGER NOT NULL,
    elapsed INTEGER NOT NULL,
    command TEXT    NOT NULL,
    owner   TEXT    NOT NULL DEFAULT '',
    item    INTEGER NOT NULL DEFAULT 0,
    step    TEXT    NOT NULL DEFAULT '',
    session TEXT    NOT NULL DEFAULT '', pri INTEGER NOT NULL DEFAULT 0, footprint INTEGER,
    PRIMARY KEY (at, pid)
) STRICT;

CREATE TABLE item_slot_wait (item INTEGER PRIMARY KEY REFERENCES item(id) ON DELETE CASCADE, step TEXT NOT NULL);

CREATE TABLE item_land_wait (item INTEGER PRIMARY KEY REFERENCES item(id) ON DELETE CASCADE, ended INTEGER NOT NULL DEFAULT 0);

CREATE TABLE item_land (
	item INTEGER PRIMARY KEY REFERENCES item(id) ON DELETE CASCADE,
	path INTEGER NOT NULL,
	ticket INTEGER NOT NULL
, solo INTEGER NOT NULL DEFAULT 0, delay_at INTEGER NOT NULL DEFAULT 0, delay_wait INTEGER NOT NULL DEFAULT 0);

CREATE TABLE item_land_batch (
	item INTEGER PRIMARY KEY REFERENCES item(id) ON DELETE CASCADE,
	pos INTEGER NOT NULL,
	pick TEXT NOT NULL,
	tree TEXT NOT NULL,
	fork TEXT NOT NULL
);

CREATE TABLE land_batch (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	tip TEXT NOT NULL,
	base TEXT NOT NULL,
	size INTEGER NOT NULL,
	forwarded INTEGER NOT NULL
, delay_at INTEGER NOT NULL DEFAULT 0, delay_wait INTEGER NOT NULL DEFAULT 0, split TEXT NOT NULL DEFAULT '');

CREATE INDEX call_at ON call (at);
CREATE INDEX call_session ON call (session, at);
CREATE INDEX mr_event_pending ON mr_event (task_key) WHERE action = 1 AND cleared_at = 0;
CREATE INDEX mr_event_fresh ON mr_event (task_key) WHERE seen_at = 0;
CREATE INDEX rollout_mr_task ON rollout_mr (task_key);
CREATE INDEX instruction_repo_task ON instruction_repo (task_key);
CREATE INDEX proposal_live ON proposal (state) WHERE state IN ('open', 'waiting');
CREATE INDEX proposal_task ON proposal (task, id);
CREATE INDEX proposal_item ON proposal (item, id);
CREATE INDEX disk_sample_class ON disk_sample (class, at);
CREATE INDEX task_item_task ON task_item (task_key);
CREATE INDEX session_task ON session (task_key);
CREATE INDEX session_state ON session (state);
CREATE INDEX area_run_area ON area_run (area, id);
CREATE INDEX task_item_dep_item ON task_item_dep (item);
CREATE INDEX item_artifact_item ON item_artifact (item);
CREATE INDEX event_kind ON event (kind, seq);
CREATE INDEX event_item ON event (item, seq);
CREATE INDEX event_task ON event (task, seq);
CREATE INDEX event_session ON event (session, seq);
CREATE INDEX event_say_message ON event (json_extract(payload, '$.message')) WHERE kind GLOB 'say*';
CREATE INDEX launch_open ON launch (done);
CREATE INDEX launch_started ON launch (started);
CREATE INDEX job_run_job ON job_run (job, id, status, exit, took);
CREATE INDEX job_run_started ON job_run (started);
CREATE INDEX job_run_ended ON job_run (ended);
CREATE INDEX item_kind_state ON item (kind, state);
CREATE INDEX item_mr ON item (mr);
CREATE UNIQUE INDEX item_part ON item (kind, task, repo, branch) WHERE kind = 'part';
CREATE UNIQUE INDEX item_plan_ref ON item (origin, plan_ref) WHERE plan_ref <> '';
CREATE INDEX launch_transcript ON launch (transcript);
CREATE INDEX delivery_transport ON delivery (channel, transport, id);
CREATE INDEX delivery_recipient ON delivery (channel, recipient, id);
CREATE INDEX delivery_cause_event ON delivery (cause_event) WHERE cause_event > 0;
CREATE INDEX delivery_reply_to ON delivery (reply_to) WHERE reply_to > 0;
CREATE INDEX delivery_about_run ON delivery (about_run) WHERE about_run > 0;
CREATE INDEX delivery_question_open ON delivery (task, conversation) WHERE kind = 'question';
CREATE INDEX delivery_question_item ON delivery (item, id) WHERE kind = 'question';
CREATE INDEX delivery_open ON delivery (recipient, id) WHERE conversation = 'open';
CREATE INDEX subscription_open ON subscription (state, subscriber);
CREATE INDEX subscription_kind ON subscription (kind, state);
CREATE INDEX subscription_item ON subscription (item, state);
CREATE INDEX subscription_task ON subscription (task, state);
CREATE UNIQUE INDEX subscription_fixed ON subscription (subscriber, kind) WHERE fixed = 1;
CREATE INDEX delivery_run_queue ON delivery (channel, recipient, transport, not_before);
CREATE INDEX delivery_cause_subscription ON delivery (cause_subscription) WHERE cause_subscription > 0;

-- +migrate StatementBegin
CREATE TRIGGER journal_mr AFTER INSERT ON mr_event BEGIN
    INSERT INTO event (at, kind, actor, text, task, payload)
    VALUES (NEW.at, 'mr.changed', 'patrol', NEW.text, NEW.task_key, json_object('action', NEW.action));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_rollout_new AFTER INSERT ON rollout BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'rollout.' || NEW.status, 'patrol',
            json_object('rollout', NEW.id, 'service', NEW.service, 'env', NEW.env, 'ref', NEW.ref));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_rollout_status AFTER UPDATE OF status ON rollout WHEN NEW.status != OLD.status BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'rollout.' || NEW.status, 'patrol',
            json_object('rollout', NEW.id, 'service', NEW.service, 'env', NEW.env, 'ref', NEW.ref));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_rollout_check AFTER UPDATE OF verdict ON rollout_check WHEN NEW.verdict != OLD.verdict BEGIN
    INSERT INTO event (at, kind, actor, text, payload)
    VALUES (unixepoch(), 'rollout.check', 'patrol', NEW.text,
            json_object('rollout', NEW.rollout_id, 'check', NEW.name, 'verdict', NEW.verdict));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_session_new AFTER INSERT ON session BEGIN
    INSERT INTO event (at, kind, actor, session, task, payload)
    VALUES (unixepoch(), 'session.' || NEW.state, 'patrol', NEW.name, NEW.task_key,
            json_object('kind', NEW.kind, 'repo', NEW.repo, 'branch', NEW.branch, 'title', NEW.title));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_session_state AFTER UPDATE OF state ON session WHEN NEW.state != OLD.state BEGIN
    INSERT INTO event (at, kind, actor, session, task, payload)
    VALUES (unixepoch(), 'session.' || NEW.state, 'patrol', NEW.name, NEW.task_key, json_object('from', OLD.state));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_intake_new AFTER INSERT ON intake BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'intake.' || CASE NEW."on" WHEN 1 THEN 'on' ELSE 'off' END, NEW.by, json_object('leader', NEW.leader));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_intake_set AFTER UPDATE OF "on" ON intake WHEN NEW."on" != OLD."on" BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'intake.' || CASE NEW."on" WHEN 1 THEN 'on' ELSE 'off' END, NEW.by, json_object('leader', NEW.leader));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_power_new AFTER INSERT ON power WHEN NEW."on" = 1 OR NEW.by != '' BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'power.' || CASE NEW."on" WHEN 1 THEN 'on' ELSE 'off' END, coalesce(nullif(NEW.by, ''), 'patrol'),
            json_object('feature', NEW.feature));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_power_set AFTER UPDATE OF "on" ON power WHEN NEW."on" != OLD."on" BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'power.' || CASE NEW."on" WHEN 1 THEN 'on' ELSE 'off' END, coalesce(nullif(NEW.by, ''), 'patrol'),
            json_object('feature', NEW.feature));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_power_request_new AFTER INSERT ON power WHEN NEW.requested != '' BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'power.' || NEW.requested, 'user', json_object('feature', NEW.feature));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_power_request AFTER UPDATE OF requested ON power WHEN NEW.requested != '' AND NEW.requested != OLD.requested BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'power.' || NEW.requested, 'user', json_object('feature', NEW.feature));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_review_rule_new AFTER INSERT ON review_rule BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'review_rule.added', 'user',
            json_object('id', NEW.id, 'level', NEW.level, 'authors', json(NEW.authors), 'repos', json(NEW.repos)));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_review_rule_change AFTER UPDATE ON review_rule BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'review_rule.changed', 'user',
            json_object('id', NEW.id, 'level', NEW.level, 'authors', json(NEW.authors), 'repos', json(NEW.repos)));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_review_rule_drop AFTER DELETE ON review_rule BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'review_rule.removed', 'user',
            json_object('id', OLD.id, 'level', OLD.level, 'authors', json(OLD.authors), 'repos', json(OLD.repos)));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_task_item_new AFTER INSERT ON task_item BEGIN
    INSERT INTO event (at, kind, actor, task, payload)
    VALUES (unixepoch(), 'next_item.' || NEW.state, coalesce(nullif(NEW.closed_by, ''), 'patrol'), NEW.task_key,
            json_object('id', NEW.id, 'kind', NEW.kind, 'text', NEW.text));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_task_item_state AFTER UPDATE OF state ON task_item WHEN NEW.state != OLD.state BEGIN
    INSERT INTO event (at, kind, actor, task, payload)
    VALUES (unixepoch(), 'next_item.' || NEW.state, coalesce(nullif(NEW.closed_by, ''), 'patrol'), NEW.task_key,
            json_object('id', NEW.id, 'kind', NEW.kind, 'text', NEW.text));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_devkube_lease_new AFTER INSERT ON devkube_lease BEGIN
    INSERT INTO event (at, kind, actor, task, payload)
    VALUES (unixepoch(), 'devkube.leased', 'patrol', NEW.task,
            json_object('context', NEW.context, 'namespace', NEW.namespace, 'part', NEW.part));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_devkube_lease_take BEFORE INSERT ON devkube_lease BEGIN
    INSERT INTO event (at, kind, actor, task, payload)
    SELECT unixepoch(), 'devkube.released', 'patrol', task, json_object('context', context, 'namespace', namespace, 'part', part)
    FROM devkube_lease WHERE context = NEW.context AND namespace = NEW.namespace;
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_devkube_lease_drop AFTER DELETE ON devkube_lease BEGIN
    INSERT INTO event (at, kind, actor, task, payload)
    VALUES (unixepoch(), 'devkube.released', 'patrol', OLD.task,
            json_object('context', OLD.context, 'namespace', OLD.namespace, 'part', OLD.part));
END;
-- +migrate StatementEnd

CREATE TABLE actor_name (name TEXT PRIMARY KEY) STRICT;

CREATE TABLE feature_off (
    feature TEXT    PRIMARY KEY,
    by      TEXT    NOT NULL DEFAULT '',
    at      INTEGER NOT NULL DEFAULT 0
) STRICT;

-- +migrate StatementBegin
CREATE TRIGGER job_run_deleted AFTER DELETE ON job_run BEGIN
    INSERT INTO mark (name, value, at) VALUES ('job_run_deleted', '1', unixepoch())
    ON CONFLICT (name) DO UPDATE SET value = CAST(value AS INTEGER) + 1, at = excluded.at;
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER item_rev AFTER UPDATE ON item WHEN NEW.rev = OLD.rev BEGIN
    UPDATE item SET rev = OLD.rev + 1 WHERE id = NEW.id;
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_say_transport AFTER UPDATE OF transport, attempts ON delivery
WHEN NEW.kind <> 'question' AND NEW.channel <> 'item' AND (NEW.transport <> OLD.transport OR NEW.attempts <> OLD.attempts) BEGIN
    INSERT INTO event (at, kind, actor, session, task, payload)
    VALUES (unixepoch(), 'say.' || NEW.transport, 'patrol',
            CASE WHEN NEW.channel = 'session' THEN NEW.recipient ELSE '' END,
            coalesce(nullif((SELECT task_key FROM session WHERE name = NEW.recipient), ''),
                     (SELECT key FROM task WHERE key = NEW.recipient),
                     nullif((SELECT task_key FROM session WHERE name = NEW.sender), ''),
                     CASE WHEN NEW.recipient GLOB '[A-Z]*-*:*' THEN substr(NEW.recipient, 1, instr(NEW.recipient, ':') - 1) ELSE '' END),
            json_object('message', NEW.id, 'channel', NEW.channel, 'transport', NEW.transport, 'attempts', NEW.attempts));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_say_conversation AFTER UPDATE OF conversation ON delivery
WHEN NEW.kind <> 'question' AND NEW.channel <> 'item' AND NEW.conversation IS NOT OLD.conversation BEGIN
    INSERT INTO event (at, kind, actor, session, task, payload)
    VALUES (unixepoch(), 'say.' || NEW.conversation, 'patrol',
            CASE WHEN NEW.channel = 'session' THEN NEW.recipient ELSE '' END,
            coalesce(nullif((SELECT task_key FROM session WHERE name = NEW.recipient), ''),
                     (SELECT key FROM task WHERE key = NEW.recipient),
                     nullif((SELECT task_key FROM session WHERE name = NEW.sender), ''),
                     CASE WHEN NEW.recipient GLOB '[A-Z]*-*:*' THEN substr(NEW.recipient, 1, instr(NEW.recipient, ':') - 1) ELSE '' END),
            json_object('message', NEW.id, 'channel', NEW.channel, 'conversation', NEW.conversation, 'attempts', NEW.attempts));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_feature_off_new AFTER INSERT ON feature_off BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'feature.off', coalesce(nullif(NEW.by, ''), 'user'), json_object('feature', NEW.feature));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_feature_off_gone AFTER DELETE ON feature_off BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'feature.on', coalesce(nullif(OLD.by, ''), 'user'), json_object('feature', OLD.feature));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_session_busy AFTER UPDATE OF busy_at ON session WHEN NEW.busy_at > OLD.busy_at BEGIN
    INSERT INTO event (at, kind, actor, session, task)
    VALUES (unixepoch(), 'session.busy',
            (SELECT CASE
                 WHEN c IN (SELECT name FROM actor_name) THEN c
                 ELSE 'patrol'
             END
             FROM (SELECT n, CASE
                       WHEN n GLOB 'task:*' THEN 'planner'
                       WHEN n GLOB '[A-Z]*-[0-9]*' AND n NOT GLOB '*-*-*' AND n NOT GLOB '*[^A-Z0-9-]*'
                            AND substr(n, instr(n, '-') + 1) NOT GLOB '*[^0-9]*' THEN 'planner'
                       WHEN n GLOB 'chat-agent-*' THEN substr(n, 12)
                       WHEN n GLOB 'chat-review-*' THEN 'reviewer'
                       WHEN n GLOB 'chat-*' THEN 'chat'
                       WHEN n GLOB 'rollout:*' THEN 'rollout'
                       WHEN n GLOB 'review:*' THEN 'review'
                       WHEN n GLOB 'duty:*' THEN 'patrol'
                       WHEN n GLOB 'item:*' AND k = 3 THEN substr(r2, 1, instr(r2 || ':', ':') - 1)
                       WHEN n GLOB 'area:*' AND k IN (1, 2) OR n GLOB 'ask:*' AND k = 2 THEN substr(r1, 1, instr(r1 || ':', ':') - 1)
                       ELSE n
                   END AS c
                   FROM (SELECT n, r1, substr(r1, instr(r1, ':') + 1) AS r2, length(n) - length(replace(n, ':', '')) AS k
                         FROM (SELECT n, substr(n, instr(n, ':') + 1) AS r1 FROM (SELECT NEW.name AS n))))),
            NEW.name, NEW.task_key);
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_session_idle AFTER UPDATE OF idle_at ON session WHEN NEW.idle_at > OLD.idle_at BEGIN
    INSERT INTO event (at, kind, actor, session, task)
    VALUES (unixepoch(), 'session.idle',
            (SELECT CASE
                 WHEN c IN (SELECT name FROM actor_name) THEN c
                 ELSE 'patrol'
             END
             FROM (SELECT n, CASE
                       WHEN n GLOB 'task:*' THEN 'planner'
                       WHEN n GLOB '[A-Z]*-[0-9]*' AND n NOT GLOB '*-*-*' AND n NOT GLOB '*[^A-Z0-9-]*'
                            AND substr(n, instr(n, '-') + 1) NOT GLOB '*[^0-9]*' THEN 'planner'
                       WHEN n GLOB 'chat-agent-*' THEN substr(n, 12)
                       WHEN n GLOB 'chat-review-*' THEN 'reviewer'
                       WHEN n GLOB 'chat-*' THEN 'chat'
                       WHEN n GLOB 'rollout:*' THEN 'rollout'
                       WHEN n GLOB 'review:*' THEN 'review'
                       WHEN n GLOB 'duty:*' THEN 'patrol'
                       WHEN n GLOB 'item:*' AND k = 3 THEN substr(r2, 1, instr(r2 || ':', ':') - 1)
                       WHEN n GLOB 'area:*' AND k IN (1, 2) OR n GLOB 'ask:*' AND k = 2 THEN substr(r1, 1, instr(r1 || ':', ':') - 1)
                       ELSE n
                   END AS c
                   FROM (SELECT n, r1, substr(r1, instr(r1, ':') + 1) AS r2, length(n) - length(replace(n, ':', '')) AS k
                         FROM (SELECT n, substr(n, instr(n, ':') + 1) AS r1 FROM (SELECT NEW.name AS n))))),
            NEW.name, NEW.task_key);
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_instruction_new AFTER INSERT ON instruction BEGIN
    INSERT INTO event (at, kind, actor, text, session, payload)
    VALUES (NEW.created_at, 'instruction.added',
            (SELECT CASE
                 WHEN n = '' THEN 'user'
                 WHEN c IN (SELECT name FROM actor_name) THEN c
                 ELSE 'patrol'
             END
             FROM (SELECT n, CASE
                       WHEN n GLOB 'task:*' THEN 'planner'
                       WHEN n GLOB '[A-Z]*-[0-9]*' AND n NOT GLOB '*-*-*' AND n NOT GLOB '*[^A-Z0-9-]*'
                            AND substr(n, instr(n, '-') + 1) NOT GLOB '*[^0-9]*' THEN 'planner'
                       WHEN n GLOB 'chat-agent-*' THEN substr(n, 12)
                       WHEN n GLOB 'chat-review-*' THEN 'reviewer'
                       WHEN n GLOB 'chat-*' THEN 'chat'
                       WHEN n GLOB 'rollout:*' THEN 'rollout'
                       WHEN n GLOB 'review:*' THEN 'review'
                       WHEN n GLOB 'duty:*' THEN 'patrol'
                       WHEN n GLOB 'item:*' AND k = 3 THEN substr(r2, 1, instr(r2 || ':', ':') - 1)
                       WHEN n GLOB 'area:*' AND k IN (1, 2) OR n GLOB 'ask:*' AND k = 2 THEN substr(r1, 1, instr(r1 || ':', ':') - 1)
                       ELSE n
                   END AS c
                   FROM (SELECT n, r1, substr(r1, instr(r1, ':') + 1) AS r2, length(n) - length(replace(n, ':', '')) AS k
                         FROM (SELECT n, substr(n, instr(n, ':') + 1) AS r1 FROM (SELECT NEW.source AS n))))),
            NEW.text,
            CASE
                WHEN NEW.source GLOB 'item:*' OR NEW.source GLOB 'ask:*' OR NEW.source GLOB 'chat-*' OR NEW.source GLOB 'rollout:*'
                     OR NEW.source GLOB 'area:*:*'
                     OR NEW.source GLOB '[A-Z]*-*[0-9]' AND NEW.source NOT GLOB '*[^A-Z0-9-]*' THEN NEW.source
                ELSE ''
            END,
            json_object('instruction', NEW.id, 'target', NEW.target, 'state', NEW.state));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_area_cleared_new AFTER INSERT ON area_cleared BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'area.cleared',
            (SELECT CASE
                 WHEN n = '' THEN 'user'
                 WHEN c IN (SELECT name FROM actor_name) THEN c
                 ELSE 'patrol'
             END
             FROM (SELECT n, CASE
                       WHEN n GLOB 'task:*' THEN 'planner'
                       WHEN n GLOB '[A-Z]*-[0-9]*' AND n NOT GLOB '*-*-*' AND n NOT GLOB '*[^A-Z0-9-]*'
                            AND substr(n, instr(n, '-') + 1) NOT GLOB '*[^0-9]*' THEN 'planner'
                       WHEN n GLOB 'chat-agent-*' THEN substr(n, 12)
                       WHEN n GLOB 'chat-review-*' THEN 'reviewer'
                       WHEN n GLOB 'chat-*' THEN 'chat'
                       WHEN n GLOB 'rollout:*' THEN 'rollout'
                       WHEN n GLOB 'review:*' THEN 'review'
                       WHEN n GLOB 'duty:*' THEN 'patrol'
                       WHEN n GLOB 'item:*' AND k = 3 THEN substr(r2, 1, instr(r2 || ':', ':') - 1)
                       WHEN n GLOB 'area:*' AND k IN (1, 2) OR n GLOB 'ask:*' AND k = 2 THEN substr(r1, 1, instr(r1 || ':', ':') - 1)
                       ELSE n
                   END AS c
                   FROM (SELECT n, r1, substr(r1, instr(r1, ':') + 1) AS r2, length(n) - length(replace(n, ':', '')) AS k
                         FROM (SELECT n, substr(n, instr(n, ':') + 1) AS r1 FROM (SELECT NEW.by AS n))))),
            json_object('area', NEW.area, 'run', NEW.run));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_area_cleared_again AFTER UPDATE ON area_cleared BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'area.cleared',
            (SELECT CASE
                 WHEN n = '' THEN 'user'
                 WHEN c IN (SELECT name FROM actor_name) THEN c
                 ELSE 'patrol'
             END
             FROM (SELECT n, CASE
                       WHEN n GLOB 'task:*' THEN 'planner'
                       WHEN n GLOB '[A-Z]*-[0-9]*' AND n NOT GLOB '*-*-*' AND n NOT GLOB '*[^A-Z0-9-]*'
                            AND substr(n, instr(n, '-') + 1) NOT GLOB '*[^0-9]*' THEN 'planner'
                       WHEN n GLOB 'chat-agent-*' THEN substr(n, 12)
                       WHEN n GLOB 'chat-review-*' THEN 'reviewer'
                       WHEN n GLOB 'chat-*' THEN 'chat'
                       WHEN n GLOB 'rollout:*' THEN 'rollout'
                       WHEN n GLOB 'review:*' THEN 'review'
                       WHEN n GLOB 'duty:*' THEN 'patrol'
                       WHEN n GLOB 'item:*' AND k = 3 THEN substr(r2, 1, instr(r2 || ':', ':') - 1)
                       WHEN n GLOB 'area:*' AND k IN (1, 2) OR n GLOB 'ask:*' AND k = 2 THEN substr(r1, 1, instr(r1 || ':', ':') - 1)
                       ELSE n
                   END AS c
                   FROM (SELECT n, r1, substr(r1, instr(r1, ':') + 1) AS r2, length(n) - length(replace(n, ':', '')) AS k
                         FROM (SELECT n, substr(n, instr(n, ':') + 1) AS r1 FROM (SELECT NEW.by AS n))))),
            json_object('area', NEW.area, 'run', NEW.run));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_say AFTER INSERT ON delivery WHEN NEW.kind <> 'question' AND NEW.channel <> 'item' BEGIN
    INSERT INTO event (at, kind, actor, text, session, task, payload)
    VALUES (unixepoch(), 'say',
            (SELECT CASE
                 WHEN n = '' THEN 'user'
                 WHEN c IN (SELECT name FROM actor_name) THEN c
                 ELSE 'patrol'
             END
             FROM (SELECT n, CASE
                       WHEN n GLOB 'task:*' THEN 'planner'
                       WHEN n GLOB '[A-Z]*-[0-9]*' AND n NOT GLOB '*-*-*' AND n NOT GLOB '*[^A-Z0-9-]*'
                            AND substr(n, instr(n, '-') + 1) NOT GLOB '*[^0-9]*' THEN 'planner'
                       WHEN n GLOB 'chat-agent-*' THEN substr(n, 12)
                       WHEN n GLOB 'chat-review-*' THEN 'reviewer'
                       WHEN n GLOB 'chat-*' THEN 'chat'
                       WHEN n GLOB 'rollout:*' THEN 'rollout'
                       WHEN n GLOB 'review:*' THEN 'review'
                       WHEN n GLOB 'duty:*' THEN 'patrol'
                       WHEN n GLOB 'item:*' AND k = 3 THEN substr(r2, 1, instr(r2 || ':', ':') - 1)
                       WHEN n GLOB 'area:*' AND k IN (1, 2) OR n GLOB 'ask:*' AND k = 2 THEN substr(r1, 1, instr(r1 || ':', ':') - 1)
                       ELSE n
                   END AS c
                   FROM (SELECT n, r1, substr(r1, instr(r1, ':') + 1) AS r2, length(n) - length(replace(n, ':', '')) AS k
                         FROM (SELECT n, substr(n, instr(n, ':') + 1) AS r1 FROM (SELECT NEW.sender AS n))))),
            NEW.body,
            CASE WHEN NEW.channel = 'session' THEN NEW.recipient ELSE '' END,
            coalesce(nullif((SELECT task_key FROM session WHERE name = NEW.recipient), ''),
                     (SELECT key FROM task WHERE key = NEW.recipient),
                     nullif((SELECT task_key FROM session WHERE name = NEW.sender), ''),
                     CASE WHEN NEW.recipient GLOB '[A-Z]*-*:*' THEN substr(NEW.recipient, 1, instr(NEW.recipient, ':') - 1) ELSE '' END),
            json_object('message', NEW.id, 'sender', NEW.sender, 'channel', NEW.channel,
                        'transport', NEW.transport, 'conversation', NEW.conversation, 'attempts', NEW.attempts));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_call AFTER INSERT ON call WHEN NEW.verdict = 'deny' BEGIN
    INSERT INTO event (at, kind, actor, text, session, task, payload)
    VALUES (unixepoch(), 'call.denied',
            (SELECT CASE
                 WHEN n = '' THEN 'user'
                 WHEN c IN (SELECT name FROM actor_name) THEN c
                 ELSE 'patrol'
             END
             FROM (SELECT n, CASE
                       WHEN n GLOB 'task:*' THEN 'planner'
                       WHEN n GLOB '[A-Z]*-[0-9]*' AND n NOT GLOB '*-*-*' AND n NOT GLOB '*[^A-Z0-9-]*'
                            AND substr(n, instr(n, '-') + 1) NOT GLOB '*[^0-9]*' THEN 'planner'
                       WHEN n GLOB 'chat-agent-*' THEN substr(n, 12)
                       WHEN n GLOB 'chat-review-*' THEN 'reviewer'
                       WHEN n GLOB 'chat-*' THEN 'chat'
                       WHEN n GLOB 'rollout:*' THEN 'rollout'
                       WHEN n GLOB 'review:*' THEN 'review'
                       WHEN n GLOB 'duty:*' THEN 'patrol'
                       WHEN n GLOB 'item:*' AND k = 3 THEN substr(r2, 1, instr(r2 || ':', ':') - 1)
                       WHEN n GLOB 'area:*' AND k IN (1, 2) OR n GLOB 'ask:*' AND k = 2 THEN substr(r1, 1, instr(r1 || ':', ':') - 1)
                       ELSE n
                   END AS c
                   FROM (SELECT n, r1, substr(r1, instr(r1, ':') + 1) AS r2, length(n) - length(replace(n, ':', '')) AS k
                         FROM (SELECT n, substr(n, instr(n, ':') + 1) AS r1 FROM (SELECT NEW.session AS n))))),
            NEW.command, NEW.session, coalesce((SELECT task_key FROM session WHERE name = NEW.session), ''),
            json_object('call', NEW.id, 'reason', NEW.reason));
END;
-- +migrate StatementEnd

INSERT INTO sqlite_sequence (name, seq) VALUES ('rollout', 100);

INSERT INTO subscription (subscriber, kind, match, text, standing, fixed, seq, created)
VALUES ('mechanic', 'patrol.error', '{"rule":[""]}',
        'An error patrol logged. Read its details from .run/patrol.log, then file a bug if it needs a fix.',
        1, 1, 0, unixepoch());

CREATE TABLE check_run (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    name    TEXT    NOT NULL,
    at      INTEGER NOT NULL,
    state   TEXT    NOT NULL CHECK (state IN ('up', 'down', 'unknown')),
    ok      INTEGER NOT NULL DEFAULT 0 CHECK (ok IN (0, 1)),
    output  TEXT    NOT NULL DEFAULT '',
    changed INTEGER NOT NULL DEFAULT 0 CHECK (changed IN (0, 1))
) STRICT;

CREATE INDEX check_run_name ON check_run (name, changed, id);

CREATE TABLE land_intent (
    item  INTEGER PRIMARY KEY REFERENCES item(id) ON DELETE CASCADE,
    phase TEXT    NOT NULL CHECK (phase IN ('main', 'local')),
    sha   TEXT    NOT NULL DEFAULT '',
    local TEXT    NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE feature_state (
    feature TEXT    PRIMARY KEY,
    state   TEXT    NOT NULL,
    at      INTEGER NOT NULL,
    every   INTEGER NOT NULL
) STRICT;

CREATE TABLE check_state (
    name  TEXT PRIMARY KEY,
    state TEXT NOT NULL
) STRICT;

CREATE TABLE notice (
    kind TEXT    NOT NULL,
    item INTEGER NOT NULL,
    text TEXT    NOT NULL,
    at   INTEGER NOT NULL,
    PRIMARY KEY (kind, item)
) STRICT;

CREATE TABLE unsent (
    seq      INTEGER PRIMARY KEY AUTOINCREMENT,
    kind     TEXT    NOT NULL CHECK (kind IN ('tell', 'problem', 'notice')),
    to_agent TEXT    NOT NULL DEFAULT '',
    item     INTEGER NOT NULL DEFAULT 0,
    task     TEXT    NOT NULL DEFAULT '',
    step     INTEGER NOT NULL DEFAULT 0,
    text     TEXT    NOT NULL,
    hint     TEXT    NOT NULL DEFAULT '',
    expects  TEXT    NOT NULL DEFAULT '',
    at       INTEGER NOT NULL,
    UNIQUE (kind, to_agent, item, task, step, text, hint)
) STRICT;

CREATE TABLE step_retry (
    step INTEGER PRIMARY KEY REFERENCES item_step (id) ON DELETE CASCADE,
    api  INTEGER NOT NULL DEFAULT 0 CHECK (api IN (0, 1)),
    cut  INTEGER NOT NULL DEFAULT 0 CHECK (cut IN (0, 1))
, blind INTEGER NOT NULL DEFAULT 0 CHECK (blind IN (0, 1))) STRICT;

CREATE TABLE step_cut (
    step    INTEGER PRIMARY KEY REFERENCES item_step (id) ON DELETE CASCADE,
    item    INTEGER NOT NULL REFERENCES item (id) ON DELETE CASCADE,
    name    TEXT    NOT NULL,
    minutes INTEGER NOT NULL
) STRICT;

CREATE TABLE item_failure (
    item        INTEGER PRIMARY KEY REFERENCES item (id) ON DELETE CASCADE,
    kind        TEXT    NOT NULL,
    main_head   TEXT    NOT NULL,
    tree        TEXT    NOT NULL,
    retry_step  TEXT    NOT NULL,
    retry_after INTEGER NOT NULL,
    retry_seq   INTEGER NOT NULL
) STRICT;

CREATE TABLE item_failed_run (
    item INTEGER PRIMARY KEY,
    run  TEXT    NOT NULL
) STRICT;

CREATE TABLE main_filed (
    item INTEGER PRIMARY KEY REFERENCES item (id) ON DELETE CASCADE
) STRICT;

CREATE TABLE run_first_output (
    run    INTEGER PRIMARY KEY REFERENCES area_run (id) ON DELETE CASCADE,
    output TEXT    NOT NULL CHECK (json_valid(output))
) STRICT;

CREATE TABLE step_sleep (
    step    INTEGER PRIMARY KEY REFERENCES item_step (id) ON DELETE CASCADE,
    seconds INTEGER NOT NULL
) STRICT;

CREATE TABLE item_decision (
    item       INTEGER PRIMARY KEY REFERENCES item (id) ON DELETE CASCADE,
    next_step  TEXT    NOT NULL DEFAULT '',
    reason     TEXT    NOT NULL DEFAULT '',
    decided_at INTEGER NOT NULL
) STRICT;

-- +migrate StatementBegin
CREATE TRIGGER item_decision_left AFTER UPDATE OF state, waiting_reason ON item
WHEN (NEW.state != OLD.state OR NEW.waiting_reason != OLD.waiting_reason) AND NEW.state NOT IN ('working', 'asking')
BEGIN
    DELETE FROM item_decision WHERE item = NEW.id;
END;
-- +migrate StatementEnd

CREATE INDEX delivery_action_open ON delivery (item, id) WHERE kind = 'action' AND conversation = 'open';

CREATE TABLE item_flight (
    item    INTEGER PRIMARY KEY REFERENCES item(id) ON DELETE CASCADE,
    kind    TEXT    NOT NULL,
    pid     INTEGER NOT NULL,
    started INTEGER NOT NULL
) STRICT;

CREATE TABLE jira_epic_child (
    key        TEXT    PRIMARY KEY,
    epic       TEXT    NOT NULL,
    summary    TEXT    NOT NULL,
    status     TEXT    NOT NULL,
    assignee   TEXT    NOT NULL DEFAULT '',
    mine       INTEGER NOT NULL CHECK (mine IN (0, 1)),
    blocked_by TEXT    NOT NULL DEFAULT '[]',
    rank       INTEGER NOT NULL
) STRICT;

CREATE INDEX jira_epic_child_epic ON jira_epic_child (epic, rank);

CREATE TABLE remote_devices (
    id         INTEGER PRIMARY KEY,
    token_hash TEXT    NOT NULL UNIQUE,
    login      TEXT    NOT NULL,
    node       TEXT    NOT NULL,
    name       TEXT    NOT NULL DEFAULT '',
    created    INTEGER NOT NULL,
    last_seen  INTEGER NOT NULL,
    revoked    INTEGER NOT NULL DEFAULT 0
, kind TEXT NOT NULL DEFAULT 'phone', credential BLOB, public_key BLOB, transport TEXT NOT NULL DEFAULT '') STRICT;

CREATE TABLE mr_text (
    step              INTEGER PRIMARY KEY,
    item              INTEGER NOT NULL,
    task              TEXT    NOT NULL,
    repo              TEXT    NOT NULL,
    agent_subject     TEXT    NOT NULL,
    agent_description TEXT    NOT NULL,
    subject           TEXT    NOT NULL,
    description       TEXT    NOT NULL,
    sent              INTEGER NOT NULL DEFAULT 0 CHECK (sent IN (0, 1))
, sent_at INTEGER NOT NULL DEFAULT 0, read_at INTEGER NOT NULL DEFAULT 0) STRICT;

CREATE TABLE feature_hidden (
    feature TEXT    PRIMARY KEY,
    at      INTEGER NOT NULL DEFAULT 0
) STRICT;

-- +migrate StatementBegin
CREATE TRIGGER journal_feature_hidden_new AFTER INSERT ON feature_hidden BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'feature.hide', 'user', json_object('feature', NEW.feature));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_feature_hidden_gone AFTER DELETE ON feature_hidden BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'feature.show', 'user', json_object('feature', OLD.feature));
END;
-- +migrate StatementEnd

CREATE TABLE item_pull (
    item         INTEGER PRIMARY KEY REFERENCES item (id) ON DELETE CASCADE,
    number       INTEGER NOT NULL CHECK (number > 0),
    url          TEXT    NOT NULL,
    login        TEXT    NOT NULL,
    title        TEXT    NOT NULL,
    base         TEXT    NOT NULL,
    head         TEXT    NOT NULL,
    gh_check     TEXT    NOT NULL DEFAULT '',
    author_name  TEXT    NOT NULL CHECK (author_name <> ''),
    author_email TEXT    NOT NULL CHECK (author_email <> ''),
    refused      TEXT    NOT NULL DEFAULT '',
    accepted     TEXT    NOT NULL DEFAULT ''
) STRICT;

-- +migrate Down
