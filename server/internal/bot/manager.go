package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

type State string

const (
	StateStop  State = "STOP"
	StateInit  State = "INIT"
	StateLogin State = "LOGIN"
	StateRun   State = "RUN"
	StateClean State = "CLEAN"
	StateWrong State = "WRONG"
)

const configKey = "bot_config"

type Timing struct {
	DialTimeout   time.Duration
	LoginTimeout  time.Duration
	RetryBase     time.Duration
	RetryMax      time.Duration
	StableAfter   time.Duration
	ProbeInterval time.Duration
	Unit          time.Duration
}

func (t *Timing) defaults() {
	for _, d := range []struct {
		v   *time.Duration
		def time.Duration
	}{
		{&t.DialTimeout, 5 * time.Second}, {&t.LoginTimeout, 30 * time.Second},
		{&t.RetryBase, 5 * time.Second}, {&t.RetryMax, 5 * time.Minute}, {&t.StableAfter, time.Minute},
		{&t.ProbeInterval, 5 * time.Second}, {&t.Unit, time.Second},
	} {
		if *d.v <= 0 {
			*d.v = d.def
		}
	}
}

type Options struct {
	Store        *sqlite.Store
	Token        func(uid int64) (string, error)
	OnAutoOnline func(started int, err error)
	Timing       Timing
}

type Manager struct {
	opts     Options
	registry Registry

	ctx             context.Context
	cancel          context.CancelFunc
	wg              sync.WaitGroup
	logins, logouts chan struct{}

	ops sync.Mutex

	mu       sync.Mutex
	cfg      Config
	changed  chan struct{}
	bots     map[int64]*runner
	recovery *recovery
	channel  ChannelStatus
	probing  bool
}

type runner struct {
	entry  Entry
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	state       State
	err         error
	attempts    int
	retryAt     time.Time
	onlineSince time.Time
	client      *client
	cancelStop  context.CancelFunc
}

func (r *runner) finished() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

type recovery struct {
	since  time.Time
	cancel context.CancelFunc
}

func NewManager(opts Options) (*Manager, error) {
	opts.Timing.defaults()
	m := &Manager{
		opts: opts, registry: Registry{opts.Store}, cfg: DefaultConfig(),
		logins: make(chan struct{}), logouts: make(chan struct{}),
		changed: make(chan struct{}), bots: map[int64]*runner{},
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	stored := DefaultConfig()
	found, err := opts.Store.GetSetting(m.ctx, configKey, &stored)
	if err == nil && found {
		err = stored.normalize()
	}
	switch {
	case err != nil:
		log.Printf("bot: the stored configuration is unusable, the engine stays off: %v", err)
	case found:
		m.cfg = stored
	}
	for _, turns := range []chan struct{}{m.logins, m.logouts} {
		m.wg.Add(1)
		go m.pace(turns)
	}
	if m.cfg.Enabled && m.cfg.AutoOnlineOnRestart {
		ctx, cancel := context.WithCancel(m.ctx)
		m.recovery = &recovery{time.Now().UTC(), cancel}
		m.wg.Add(1)
		go m.autoOnline(ctx)
	}
	return m, nil
}

func (m *Manager) Close() {
	m.ops.Lock()
	defer m.ops.Unlock()
	m.mu.Lock()
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
}

func (m *Manager) pace(turns chan struct{}) {
	defer m.wg.Done()
	for {
		select {
		case turns <- struct{}{}:
		case <-m.ctx.Done():
			return
		}
		if !sleep(m.ctx, time.Second/time.Duration(m.Config().RampPerSec)) {
			return
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func wait(ctx context.Context, turns chan struct{}) bool {
	select {
	case <-turns:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

func (m *Manager) Config() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

func (m *Manager) configAndChange() (Config, <-chan struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg, m.changed
}

func (m *Manager) UpdateConfig(ctx context.Context, patch ConfigPatch) (Config, error) {
	m.ops.Lock()
	defer m.ops.Unlock()
	old := m.Config()
	cfg := patch.apply(old)
	if err := cfg.normalize(); err != nil {
		return old, err
	}
	if err := m.opts.Store.SetSetting(ctx, configKey, cfg); err != nil {
		return old, err
	}
	m.mu.Lock()
	m.cfg = cfg
	close(m.changed)
	m.changed = make(chan struct{})
	if old.addr() != cfg.addr() {
		m.channel = ChannelStatus{}
	}
	m.mu.Unlock()
	if !cfg.Enabled {
		m.stopAll()
	}
	return cfg, nil
}

func errDisabled() error {
	return apperr.New(http.StatusConflict, "BOT_ENGINE_DISABLED", "the bot engine is turned off, enable it first")
}

func (m *Manager) Start(ctx context.Context, count int, group string) ([]int64, error) {
	if count < 0 {
		return nil, apperr.BadRequest("count must not be negative")
	}
	m.ops.Lock()
	defer m.ops.Unlock()
	return m.start(ctx, count, strings.TrimSpace(group))
}

func (m *Manager) start(ctx context.Context, count int, group string) ([]int64, error) {
	if !m.Config().Enabled {
		return nil, errDisabled()
	}
	entries, err := m.registry.List(ctx)
	if err != nil {
		return nil, err
	}
	entries = slices.DeleteFunc(entries, func(e Entry) bool { return !e.Enabled || group != "" && e.Group != group })
	if len(entries) == 0 {
		return nil, apperr.New(http.StatusConflict, "BOT_NONE_AVAILABLE", "the roster has no enabled bot to start")
	}
	started := []int64{}
	for _, e := range entries {
		if count > 0 && len(started) == count {
			break
		}
		if m.launch(e) {
			started = append(started, e.UID)
		}
	}
	return started, nil
}

func (m *Manager) launch(e Entry) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return false
	}
	previous := m.bots[e.UID]
	if previous != nil && !previous.finished() && previous.ctx.Err() == nil {
		if previous.cancelStop == nil {
			return false
		}
		previous.cancelStop()
		previous.cancelStop = nil
		return true
	}
	r := &runner{entry: e, done: make(chan struct{}), state: StateInit}
	r.ctx, r.cancel = context.WithCancel(m.ctx)
	m.bots[e.UID] = r
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		if previous != nil {
			<-previous.done
		}
		m.run(r)
	}()
	return true
}

func (m *Manager) Stop(ctx context.Context, all bool, count int, group string) ([]int64, error) {
	group = strings.TrimSpace(group)
	if count < 0 {
		return nil, apperr.BadRequest("count must not be negative")
	}
	if !all && count == 0 && group == "" {
		return nil, apperr.BadRequest("all, count or group is required")
	}
	if all && (count > 0 || group != "") {
		return nil, apperr.BadRequest("all cannot be combined with count or group")
	}
	m.ops.Lock()
	defer m.ops.Unlock()
	if all {
		return m.stopAll(), nil
	}
	entries, err := m.registry.List(ctx)
	if err != nil {
		return nil, err
	}
	stopped := []int64{}
	for _, e := range slices.Backward(entries) {
		if count > 0 && len(stopped) == count {
			break
		}
		if (group == "" || e.Group == group) && m.stop(e.UID) {
			stopped = append(stopped, e.UID)
		}
	}
	return stopped, nil
}

func (m *Manager) stopAll() []int64 {
	m.mu.Lock()
	if m.recovery != nil {
		m.recovery.cancel()
		m.recovery = nil
	}
	uids := []int64{}
	for uid := range m.bots {
		uids = append(uids, uid)
	}
	m.mu.Unlock()
	slices.Sort(uids)
	return slices.DeleteFunc(uids, func(uid int64) bool { return !m.stop(uid) })
}

func (m *Manager) stop(uid int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.bots[uid]
	switch {
	case r == nil:
		return false
	case r.finished():
		delete(m.bots, uid)
		return false
	case r.cancelStop != nil || r.ctx.Err() != nil:
		return false
	case r.state != StateRun:
		r.cancel()
		return true
	}
	ctx, cancel := context.WithCancel(r.ctx)
	r.cancelStop = cancel
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		if !wait(ctx, m.logouts) {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if ctx.Err() == nil {
			r.cancel()
		}
	}()
	return true
}

func (m *Manager) halt(uid int64) bool {
	m.mu.Lock()
	r := m.bots[uid]
	if r == nil {
		m.mu.Unlock()
		return false
	}
	active := !r.finished() && r.ctx.Err() == nil && r.cancelStop == nil
	m.mu.Unlock()
	r.cancel()
	<-r.done
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.bots, uid)
	return active
}

func (m *Manager) set(r *runner, state State) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r.state = state
	switch state {
	case StateInit, StateLogin:
		r.retryAt = time.Time{}
	case StateRun:
		r.onlineSince, r.err = time.Now().UTC(), nil
	case StateClean:
		r.client, r.onlineSince = nil, time.Time{}
	}
}

func (m *Manager) run(r *runner) {
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if r.ctx.Err() != nil && m.bots[r.entry.UID] == r {
			delete(m.bots, r.entry.UID)
		}
		r.cancel()
		close(r.done)
	}()
	for {
		m.set(r, StateInit)
		if !wait(r.ctx, m.logins) {
			return
		}
		m.set(r, StateLogin)
		online, err := m.session(r)
		m.set(r, StateClean)
		if r.ctx.Err() != nil {
			return
		}
		var closed disconnectError
		permanent := errors.As(err, &closed) && closed.permanent()

		m.mu.Lock()
		if online >= m.opts.Timing.StableAfter {
			r.attempts = 0
		}
		r.attempts++
		delay := m.backoff(r.attempts)
		r.state, r.err = StateWrong, err
		if !permanent {
			r.retryAt = time.Now().Add(delay).UTC()
		}
		first := r.attempts == 1
		m.mu.Unlock()
		if first || permanent {
			log.Printf("bot: account %d: %v", r.entry.UID, err)
		}
		if permanent || !sleep(r.ctx, delay) {
			return
		}
	}
}

func (m *Manager) backoff(attempts int) time.Duration {
	d := m.opts.Timing.RetryMax
	if shift := attempts - 1; shift < 16 {
		d = min(d, m.opts.Timing.RetryBase<<shift)
	}
	return time.Duration(float64(d) * (0.75 + rand.Float64()/2))
}

func (m *Manager) session(r *runner) (online time.Duration, err error) {
	cfg := m.Config()
	token, err := m.opts.Token(r.entry.UID)
	if err != nil {
		return 0, fmt.Errorf("the login token could not be signed: %w", err)
	}
	conn, err := connect(r.ctx, cfg.addr(), m.opts.Timing.DialTimeout)
	if err != nil {
		return 0, fmt.Errorf("the channel is not reachable: %w", err)
	}
	defer conn.Close()
	defer context.AfterFunc(r.ctx, func() { _ = conn.Close() })()

	_ = conn.SetDeadline(time.Now().Add(m.opts.Timing.LoginTimeout))
	zone := cfg.Zones[rand.IntN(len(cfg.Zones))]
	c, err := login(conn, loginInfo{token, r.entry.CharacSlot, zone.spawn()})
	if err != nil {
		return 0, err
	}
	_ = conn.SetReadDeadline(time.Time{})
	m.mu.Lock()
	r.client = c
	m.mu.Unlock()
	m.set(r, StateRun)

	since := time.Now()
	served := make(chan error, 1)
	go func() { served <- c.serve() }()
	err = m.live(r.ctx, c, zone, served)
	_ = conn.Close()
	var closed disconnectError
	if err != nil && !errors.As(err, &closed) {
		err = fmt.Errorf("the connection was lost: %w", err)
	}
	return time.Since(since), err
}

func (m *Manager) live(ctx context.Context, c *client, zone Zone, served <-chan error) error {
	every := func(low, high int) time.Duration {
		return time.Duration((float64(low) + rand.Float64()*float64(high-low)) * float64(m.opts.Timing.Unit))
	}
	for {
		cfg, changed := m.configAndChange()
		if pos := *c.pos.Load(); !zone.contains(pos) || !slices.Contains(cfg.Zones, zone) {
			if i := slices.IndexFunc(cfg.Zones, func(z Zone) bool { return z.contains(pos) }); i >= 0 {
				zone = cfg.Zones[i]
			} else {
				zone = cfg.Zones[rand.IntN(len(cfg.Zones))]
				if err := c.enterArea(zone.spawn()); err != nil {
					return firstError(served, err)
				}
			}
		}
		walk := time.NewTimer(every(cfg.WalkIntervalMinSec, cfg.WalkIntervalMaxSec))
		chat := time.NewTimer(every(cfg.ChatIntervalMinSec, cfg.ChatIntervalMaxSec))
		for current := true; current; {
			var err error
			select {
			case <-ctx.Done():
				err = ctx.Err()
			case err = <-served:
				walk.Stop()
				chat.Stop()
				return err
			case <-changed:
				current = false
			case <-walk.C:
				walk.Reset(every(cfg.WalkIntervalMinSec, cfg.WalkIntervalMaxSec))
				if cfg.WalkEnabled {
					err = c.walk(zone.step(*c.pos.Load()))
				}
			case <-chat.C:
				chat.Reset(every(cfg.ChatIntervalMinSec, cfg.ChatIntervalMaxSec))
				if cfg.ChatEnabled && len(cfg.Phrases) > 0 {
					err = c.say(cfg.Phrases[rand.IntN(len(cfg.Phrases))])
				}
			}
			if err != nil {
				walk.Stop()
				chat.Stop()
				return firstError(served, err)
			}
		}
		walk.Stop()
		chat.Stop()
	}
}

func firstError(served <-chan error, err error) error {
	select {
	case e := <-served:
		return e
	case <-time.After(100 * time.Millisecond):
		return err
	}
}

func (m *Manager) autoOnline(ctx context.Context) {
	defer m.wg.Done()
	for {
		err := m.checkChannel(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			break
		}
		if !sleep(ctx, m.opts.Timing.ProbeInterval) {
			return
		}
	}
	for !m.ops.TryLock() {
		if !sleep(ctx, 10*time.Millisecond) {
			return
		}
	}
	defer m.ops.Unlock()
	if ctx.Err() != nil {
		return
	}
	started, err := m.start(ctx, m.Config().AutoOnlineCount, "")
	m.mu.Lock()
	m.recovery.cancel()
	m.recovery = nil
	m.mu.Unlock()
	if m.opts.OnAutoOnline != nil {
		m.opts.OnAutoOnline(len(started), err)
	}
}

func (m *Manager) checkChannel(ctx context.Context) error {
	cfg := m.Config()
	addr := cfg.addr()
	err := probe(ctx, addr, m.opts.Timing.DialTimeout)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.addr() != addr {
		return errors.New("the channel address changed")
	}
	m.channel = ChannelStatus{Reachable: err == nil, CheckedAt: &now}
	if err != nil {
		m.channel.Error = err.Error()
	}
	return err
}

type SayResult struct {
	Sent   []int64      `json:"sent"`
	Failed []SayFailure `json:"failed"`
}

type SayFailure struct {
	UID   int64  `json:"uid"`
	Error string `json:"error"`
}

func (m *Manager) Say(text string, uids []int64) (*SayResult, error) {
	text, err := cleanChat(text)
	if err != nil {
		return nil, err
	}
	out := &SayResult{[]int64{}, []SayFailure{}}
	targets := map[int64]*client{}
	m.mu.Lock()
	for uid, r := range m.bots {
		if r.client != nil && (len(uids) == 0 || slices.Contains(uids, uid)) {
			targets[uid] = r.client
		}
	}
	m.mu.Unlock()
	if len(targets) == 0 {
		return nil, apperr.New(http.StatusConflict, "BOT_NOT_ONLINE", "none of the bots is online")
	}
	for _, uid := range slices.Compact(slices.Sorted(slices.Values(uids))) {
		if targets[uid] == nil {
			out.Failed = append(out.Failed, SayFailure{uid, "the bot is not online"})
		}
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	for uid, c := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := c.say(text)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				out.Failed = append(out.Failed, SayFailure{uid, err.Error()})
			} else {
				out.Sent = append(out.Sent, uid)
			}
		}()
	}
	wg.Wait()
	slices.Sort(out.Sent)
	slices.SortFunc(out.Failed, func(a, b SayFailure) int { return int(a.UID - b.UID) })
	return out, nil
}

type EntryPatch struct {
	UID         int64   `json:"uid"`
	CharacNo    *int64  `json:"charac_no,omitempty"`
	AccountName *string `json:"account_name,omitempty"`
	CharacName  *string `json:"charac_name,omitempty"`
	Group       *string `json:"group,omitempty"`
	CharacSlot  *uint8  `json:"charac_slot,omitempty"`
	Enabled     *bool   `json:"enabled,omitempty"`
	Outfit      *Outfit `json:"outfit,omitempty"`
}

func (m *Manager) Merged(ctx context.Context, p EntryPatch) (e Entry, exists bool, err error) {
	old, err := m.registry.Get(ctx, p.UID)
	if err != nil {
		return e, false, err
	}
	e = Entry{UID: p.UID, Enabled: true}
	if old != nil {
		e = *old
	}
	if p.CharacNo != nil && *p.CharacNo != e.CharacNo {
		e.CharacNo, e.CharacName = *p.CharacNo, ""
	}
	set(&e.AccountName, p.AccountName)
	set(&e.CharacName, p.CharacName)
	set(&e.Group, p.Group)
	set(&e.CharacSlot, p.CharacSlot)
	set(&e.Enabled, p.Enabled)
	set(&e.Outfit, p.Outfit)
	return e, old != nil, e.normalize()
}

func (m *Manager) SaveEntry(ctx context.Context, p EntryPatch) (*BotStatus, error) {
	m.ops.Lock()
	defer m.ops.Unlock()
	e, exists, err := m.Merged(ctx, p)
	if err != nil {
		return nil, err
	}
	restart := false
	if exists {
		old, err := m.registry.Get(ctx, p.UID)
		if err != nil {
			return nil, err
		}
		if old != nil && (!e.Enabled || old.CharacNo != e.CharacNo || old.CharacSlot != e.CharacSlot) {
			restart = m.halt(e.UID) && e.Enabled
		}
	}
	if err := m.registry.Save(ctx, &e); err != nil {
		return nil, err
	}
	if restart && m.Config().Enabled {
		m.launch(e)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.describe(e)
	return &st, nil
}

func (m *Manager) RemoveEntry(ctx context.Context, uid int64) (*Entry, error) {
	m.ops.Lock()
	defer m.ops.Unlock()
	e, err := m.registry.Get(ctx, uid)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, apperr.NotFound("the account is not a managed bot")
	}
	m.halt(uid)
	return e, m.registry.Remove(ctx, uid)
}

type ChannelStatus struct {
	Host      string     `json:"host"`
	Port      int        `json:"port"`
	Reachable bool       `json:"reachable"`
	Error     string     `json:"error"`
	CheckedAt *time.Time `json:"checked_at"`
}

type BotStatus struct {
	Entry
	State       State      `json:"state"`
	Stopping    bool       `json:"stopping"`
	LastError   string     `json:"last_error"`
	Attempts    int        `json:"attempts"`
	RetryAt     *time.Time `json:"retry_at"`
	OnlineSince *time.Time `json:"online_since"`
	Position    *Position  `json:"position"`
}

type Status struct {
	Enabled         bool          `json:"enabled"`
	Online          int           `json:"online"`
	Total           int           `json:"total"`
	States          map[State]int `json:"states"`
	Groups          []string      `json:"groups"`
	RecoveringSince *time.Time    `json:"recovering_since"`
	Channel         ChannelStatus `json:"channel"`
	Config          Config        `json:"config"`
	Bots            []BotStatus   `json:"bots"`
}

const channelStale = 15 * time.Second

func (m *Manager) describe(e Entry) BotStatus {
	st := BotStatus{Entry: e, State: StateStop}
	r := m.bots[e.UID]
	if r == nil {
		return st
	}
	stamp := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	st.State, st.Attempts, st.Stopping = r.state, r.attempts, r.cancelStop != nil
	st.RetryAt, st.OnlineSince = stamp(r.retryAt), stamp(r.onlineSince)
	if r.err != nil {
		st.LastError = r.err.Error()
	}
	if r.client != nil {
		st.Position = r.client.pos.Load()
	}
	return st
}

func (m *Manager) Roster(ctx context.Context) ([]BotStatus, error) {
	entries, err := m.registry.List(ctx)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]BotStatus, len(entries))
	for i, e := range entries {
		out[i] = m.describe(e)
	}
	return out, nil
}

func (m *Manager) Status(ctx context.Context) (*Status, error) {
	bots, err := m.Roster(ctx)
	if err != nil {
		return nil, err
	}
	st := &Status{Bots: bots, Total: len(bots), States: map[State]int{}, Groups: []string{}}
	for _, s := range []State{StateStop, StateInit, StateLogin, StateRun, StateClean, StateWrong} {
		st.States[s] = 0
	}
	for _, b := range bots {
		st.States[b.State]++
		if b.Group != "" && !slices.Contains(st.Groups, b.Group) {
			st.Groups = append(st.Groups, b.Group)
		}
	}
	slices.Sort(st.Groups)
	st.Online = st.States[StateRun]

	m.mu.Lock()
	defer m.mu.Unlock()
	st.Enabled, st.Config, st.Channel = m.cfg.Enabled, m.cfg, m.channel
	st.Channel.Host, st.Channel.Port = m.cfg.ChannelHost, m.cfg.ChannelPort
	if m.recovery != nil {
		st.RecoveringSince = &m.recovery.since
	}
	fresh := m.channel.CheckedAt != nil && time.Since(*m.channel.CheckedAt) < channelStale
	if !fresh && !m.probing && m.recovery == nil && m.ctx.Err() == nil {
		m.probing = true
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			_ = m.checkChannel(m.ctx)
			m.mu.Lock()
			m.probing = false
			m.mu.Unlock()
		}()
	}
	return st, nil
}
