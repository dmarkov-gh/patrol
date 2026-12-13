package web

import (
	"cmp"
	"fmt"
	"time"
)

// Limits are the page's waits, windows and dump caps; a zero field takes its default.
type Limits struct {
	PaintTimeout    time.Duration `yaml:"paint_timeout" doc:"how long one paint step of a refresh may take"`
	ActionKept      time.Duration `yaml:"action_kept" doc:"how long a finished action's result stays on its row"`
	FailedKept      time.Duration `yaml:"failed_kept" doc:"how long a failed action's result stays on its row"`
	ProblemKept     time.Duration `yaml:"problem_kept" doc:"how long a failure outside the jobs stays after it last recurred"`
	Heartbeat       time.Duration `yaml:"heartbeat" doc:"how often the board goes out unchanged; three missed ones read as a dead patrol"`
	PublishThrottle time.Duration `yaml:"publish_throttle" doc:"the least gap between two board publishes"`
	KeyLife         time.Duration `yaml:"key_life" doc:"how long a one-time page key opens the page"`
	PreviewKeyLife  time.Duration `yaml:"preview_key_life" doc:"how long a preview's key opens the page"`
	HeaderTimeout   time.Duration `yaml:"header_timeout" doc:"how long a request may take to send its headers"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout" doc:"how long the page waits for its requests at shutdown"`
	NowKept         time.Duration `yaml:"now_kept" doc:"how long a row's latest journal event stays under it in the sidebar"`
	TalkSpan        time.Duration `yaml:"talk_span" doc:"how far back a session's talk, patrol's mail and the ended sessions reach"`
	StreamPing      time.Duration `yaml:"stream_ping" doc:"how often an idle event stream is pinged"`
	StampEvery      time.Duration `yaml:"stamp_every" doc:"how often the sections' stamps are read"`
	UserActKeep     time.Duration `yaml:"user_act_keep" doc:"how long a succeeded act of the user stays listed"`
	Window          int           `yaml:"window" doc:"the newest rows one answer of a list holds; the page shows as many"`
	DumpRecords     int           `yaml:"dump_records" doc:"the delivery records a page dump holds"`
	DumpJobRuns     int           `yaml:"dump_job_runs" doc:"the job-run records a page dump holds"`
	DumpCaptures    int           `yaml:"dump_captures" doc:"the newest profile captures a page dump opens"`
}

// keyWindow is the window's key in the page section and its section on the board.
const keyWindow = "window"

// The defaults of the limits.
const (
	defaultPaintTimeout    = 10 * time.Second
	defaultActionKept      = 2 * time.Minute
	defaultProblemKept     = 15 * time.Minute
	defaultPublishThrottle = 250 * time.Millisecond
	defaultHeartbeat       = 30 * time.Second
	defaultPreviewKeyLife  = 24 * time.Hour
	defaultHeaderTimeout   = 10 * time.Second
	defaultShutdownTimeout = 5 * time.Second
	defaultNowKept         = 3 * time.Minute
	defaultStreamPing      = 15 * time.Second
	defaultStampEvery      = 2 * time.Second
	defaultUserActKeep     = 10 * time.Minute
	defaultWindow          = 10
	defaultDumpRecords     = 50
	defaultDumpJobRuns     = 300
	defaultDumpCaptures    = 20
)

// DefaultLimits are the limits of a site that sets none.
func DefaultLimits() Limits {
	return Limits{PaintTimeout: defaultPaintTimeout, ActionKept: defaultActionKept, FailedKept: defaultProblemKept,
		ProblemKept: defaultProblemKept, Heartbeat: defaultHeartbeat, PublishThrottle: defaultPublishThrottle,
		KeyLife: time.Minute, PreviewKeyLife: defaultPreviewKeyLife, HeaderTimeout: defaultHeaderTimeout,
		ShutdownTimeout: defaultShutdownTimeout, NowKept: defaultNowKept, TalkSpan: defaultNowKept,
		StreamPing: defaultStreamPing, StampEvery: defaultStampEvery, UserActKeep: defaultUserActKeep, Window: defaultWindow,
		DumpRecords: defaultDumpRecords, DumpJobRuns: defaultDumpJobRuns, DumpCaptures: defaultDumpCaptures}
}

// Filled is l with each zero field set to its default.
func (l *Limits) Filled() Limits {
	out, d := *l, DefaultLimits()
	dspans, dcounts := d.spans(), d.counts()

	for k, p := range out.spans() {
		*p = cmp.Or(*p, *dspans[k])
	}

	for k, p := range out.counts() {
		*p = cmp.Or(*p, *dcounts[k])
	}

	return out
}

// Validate refuses a negative limit.
func (l *Limits) Validate() error {
	for k, p := range l.spans() {
		if *p < 0 {
			return fmt.Errorf("%w: page.%s must not be negative", ErrConfig, k)
		}
	}

	for k, p := range l.counts() {
		if *p < 0 {
			return fmt.Errorf("%w: page.%s must not be negative", ErrConfig, k)
		}
	}

	return nil
}

// spans are the duration fields by key, for l or its defaults alike.
func (l *Limits) spans() map[string]*time.Duration {
	return map[string]*time.Duration{"paint_timeout": &l.PaintTimeout, "action_kept": &l.ActionKept, "failed_kept": &l.FailedKept,
		"problem_kept": &l.ProblemKept, "heartbeat": &l.Heartbeat, "publish_throttle": &l.PublishThrottle, "key_life": &l.KeyLife,
		"preview_key_life": &l.PreviewKeyLife, "header_timeout": &l.HeaderTimeout, "shutdown_timeout": &l.ShutdownTimeout,
		"now_kept": &l.NowKept, "talk_span": &l.TalkSpan, "stream_ping": &l.StreamPing, "stamp_every": &l.StampEvery,
		"user_act_keep": &l.UserActKeep}
}

// counts are the integer fields by key.
func (l *Limits) counts() map[string]*int {
	return map[string]*int{keyWindow: &l.Window, "dump_records": &l.DumpRecords, "dump_job_runs": &l.DumpJobRuns,
		"dump_captures": &l.DumpCaptures}
}
