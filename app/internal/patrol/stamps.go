package patrol

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"patrol/internal/bus"
	"patrol/internal/features"
	"patrol/internal/proposal"
)

// The board keys a stamp moves.
const (
	keyAreas              = "areas"
	keyMechanicRun        = "mechanic_run"
	keyOtherJobs          = "other_jobs"
	keyCauses             = "causes"
	keyErrors             = "errors"
	keyTalk               = "talk"
	keyMail               = "mail"
	keyEnded              = "ended"
	keySecurity           = "security"
	keyInstructions       = "instructions"
	keyInstructionUse     = "instruction_use"
	keyInstructionTargets = "instruction_targets"
	keyProposals          = "proposals"
	keyMoves              = "moves"
)

// boardSections are the modules' sections with the stamp of each key that reads a table no journal kind covers.
func (p *Patrol) boardSections() []features.BoardSection {
	areas := memoStamp(p.areasStamp, stampTTL)
	stamps := map[string]func(context.Context) (string, error){
		keyAreas: areas, keyMechanicRun: areas, keyOtherJobs: areas, keyCauses: areas, keyErrors: areas,
		keyTalk: p.talkStamp, keyMail: p.mailStamp, keyEnded: p.endedStamp, keySecurity: p.securityStamp,
		keyInstructions: p.instructionStamp, keyInstructionUse: p.instructionStamp, keyInstructionTargets: p.instructionStamp,
		keyProposals: p.proposalStamp, keyMoves: p.movesStamp,
	}

	var secs []features.BoardSection

	mods := p.modules().Modules()
	for i := range mods {
		for k := range mods[i].Sections {
			s := mods[i].Sections[k]
			s.Stamp = stamps[s.Key]

			secs = append(secs, s)
		}
	}

	return secs
}

// stampTTL is how long a memoized stamp answers without a query; it stays below the stamp poll period.
const stampTTL = 500 * time.Millisecond

// memoStamp returns f's last result while it is younger than ttl; an error is never kept.
func memoStamp(f func(context.Context) (string, error), ttl time.Duration) func(context.Context) (string, error) {
	var (
		mu   sync.Mutex
		at   time.Time
		last string
		ok   bool
	)

	return func(ctx context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()

		if ok && time.Since(at) < ttl {
			return last, nil
		}

		s, err := f(ctx)
		if err != nil {
			ok = false

			return "", err
		}

		last, at, ok = s, time.Now(), true

		return s, nil
	}
}

// stampOf reads a stamp: the one text each query selects, joined.
func (p *Patrol) stampOf(ctx context.Context, queries ...string) (string, error) {
	db := p.readDB()
	if db == nil {
		return "", nil
	}

	parts := make([]string, 0, len(queries))

	for _, q := range queries {
		var part string
		if err := db.QueryRowContext(ctx, q).Scan(&part); err != nil {
			return "", fmt.Errorf("board stamp: %w", err)
		}

		parts = append(parts, part)
	}

	return strings.Join(parts, "|"), nil
}

// talkWindow is the SQL cut of the rows the talk, mail and ended keys reach: the same span their rows are read over.
func (p *Patrol) talkWindow(column string) string {
	return fmt.Sprintf("%s > unixepoch() - %d", column, int(p.boardLimits().TalkSpan.Seconds()))
}

// agentJobRunStamp moves on a start, end or delete (the trigger's mark) of a run of the jobs ids name; each MAX reads an index.
func agentJobRunStamp(ids []string) string {
	const deleted = `COALESCE((SELECT value FROM mark WHERE name = 'job_run_deleted'), 0)`

	if len(ids) == 0 {
		return `SELECT ` + deleted
	}

	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = "'" + strings.ReplaceAll(id, "'", "''") + "'"
	}

	in := ` FROM job_run WHERE job IN (` + strings.Join(quoted, ", ") + `)`

	return `SELECT COALESCE((SELECT MAX(id)` + in + `), 0) || ':' || COALESCE((SELECT MAX(ended)` + in + `), 0) || ':' || ` + deleted
}

// areasStamp moves with the area runs, their messages, the runs of the agents' jobs and the loops, the finding classes and
// the expectations.
func (p *Patrol) areasStamp(ctx context.Context) (string, error) {
	var ids []string

	for i := range p.cfg.Areas {
		ids = append(ids, p.cfg.Areas[i].JobIDs()...)

		if id := p.cfg.Areas[i].DeepJobID(); id != "" {
			ids = append(ids, id)
		}
	}

	ids = append(ids, p.modules().LoopIDs()...)

	stamp, err := p.stampOf(ctx,
		`SELECT COALESCE(MAX(id), 0) || ':' || COUNT(*) || ':' || COALESCE(MAX(ended), 0) || ':' || COALESCE(SUM(ended = 0), 0) FROM area_run`,
		agentJobRunStamp(ids),
		`SELECT COUNT(*) || ':' || COALESCE(MAX(updated), 0) || ':' || COALESCE(SUM(issues), 0) FROM finding_class`,
		`SELECT COUNT(*) || ':' || COALESCE(MAX(id), 0) FROM finding_hit`,
		`SELECT COUNT(*) || ':' || COALESCE(MAX(e.settled), 0) || ':' || COALESCE(SUM(e.verdict != ''), 0) || ':' ||
			COALESCE(SUM(i.id IS NULL), 0) || ':' || COALESCE(group_concat(e.item || '|' || coalesce(i.title, '') || '|' || e.figure || '|' ||
			e.was || '|' || e.target || '|' || e.days || '|' || e.due) FILTER (WHERE e.verdict = ''), '')
			FROM issue_expect e LEFT JOIN item i ON i.id = e.item`,
		bus.StampQuery(`channel = 'run'`))

	return stamp + p.areaBoard().CitesStamp(), err
}

// talkStamp moves with the patrol calls and the session messages in the talk window, and when one leaves it.
func (p *Patrol) talkStamp(ctx context.Context) (string, error) {
	return p.stampOf(ctx,
		`SELECT COUNT(*) || ':' || COALESCE(MAX(id), 0) || ':' || COALESCE(SUM(length(result)), 0) FROM call WHERE `+p.talkWindow("at"),
		bus.StampQuery(`channel = 'session' AND `+p.talkWindow("at")))
}

// mailStamp moves with what patrol told sessions in the mail window.
func (p *Patrol) mailStamp(ctx context.Context) (string, error) {
	return p.stampOf(ctx, bus.StampQuery(`channel = 'session' AND sender = '`+patrolName+`' AND `+p.talkWindow("at")))
}

// endedStamp moves with the sessions that ended in the window.
func (p *Patrol) endedStamp(ctx context.Context) (string, error) {
	return p.stampOf(ctx, `SELECT COUNT(*) || ':' || COALESCE(MAX(ended_at), 0) FROM session WHERE `+p.talkWindow("ended_at"))
}

// instructionStamp moves with the instructions, their repos' marks, which `Take` writes with no journal event, the offers
// and the chats that hold them.
func (p *Patrol) instructionStamp(ctx context.Context) (string, error) {
	return p.stampOf(ctx, `SELECT COUNT(*) || ':' || COALESCE(MAX(updated_at), 0) FROM instruction`,
		`SELECT COUNT(*) || ':' || COALESCE(MAX(done_at), 0) || ':' || COALESCE(SUM(length(task_key) + length(mr_url) + length(note)), 0)
			|| ':' || COALESCE(SUM(offer), 0) FROM instruction_repo`,
		`SELECT COUNT(*) || ':' || COALESCE(MAX(updated_at), 0) || ':' || COALESCE(SUM(o.state = 'open'), 0) || ':' ||
			COALESCE(SUM(s.name IS NOT NULL), 0) FROM request_offer o LEFT JOIN session s ON s.name = o.session AND s.state = 'running'`)
}

// proposalStamp moves with the proposals and their states, and with the steps of the issues whose live one changes a
// config.yml outside git.
func (p *Patrol) proposalStamp(ctx context.Context) (string, error) {
	return p.stampOf(ctx, `SELECT COALESCE(MAX(id), 0) || ':' || COUNT(*) || ':' || COALESCE(SUM(state = 'open'), 0) || ':' ||
		COALESCE(SUM(state = 'waiting'), 0) || ':' || COALESCE(SUM(state = 'applied'), 0) || ':' ||
		COALESCE(SUM(card), 0) || ':' || COALESCE(SUM(agreed_at != 0), 0) FROM proposal`,
		`SELECT COALESCE(MAX(id), 0) || ':' || COALESCE(MAX(ended), 0) FROM item_step WHERE item IN (SELECT item FROM proposal
			WHERE state IN ('open', 'waiting') AND target = '`+string(proposal.Plain)+`' AND path = '`+proposal.ConfigFile+`' AND item != 0)`)
}

// movesStamp moves with the set of deliveries waiting for the user.
func (p *Patrol) movesStamp(ctx context.Context) (string, error) {
	return p.stampOf(ctx, bus.MovesStamp)
}

// securityStamp moves with the stored security results.
func (p *Patrol) securityStamp(ctx context.Context) (string, error) {
	return p.stampOf(ctx, `SELECT COUNT(*) || ':' || COALESCE(MAX(at), 0) || ':' || COALESCE(SUM(ok), 0) FROM security_result`)
}
