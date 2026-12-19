package transfer

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/vfs"
)

// State of an item or a job.
type State int

const (
	Queued State = iota
	Running
	Paused
	Done
	Failed
	Cancelled
	Skipped
)

var stateNames = [...]string{"queued", "running", "paused", "done", "failed", "cancelled", "skipped"}

func (s State) String() string { return stateNames[s] }

const (
	progressInterval = 100 * time.Millisecond
	// streamMemory is what the SFTP buffers of one file may take.
	streamMemory = 4 << 20
	// scanLimit bounds the search for a startable item past blocked ones.
	scanLimit = 64
)

// Options of a job.
type Options struct {
	Recursive           bool
	Move                bool
	Conflict            config.ConflictPolicy
	Symlinks            config.SymlinkMode
	PreserveMTime       bool
	PreservePermissions bool
}

// Pair is one source and the full path it gets on the destination.
type Pair struct{ From, To string }

// Job is one user action.
type Job struct {
	Src, Dst vfs.FS
	Items    []Pair
	Options  Options
	Paused   bool // added paused; Resume starts it
}

// Conflict describes an existing destination file.
type Conflict struct {
	JobID    int
	From, To string
	Source   vfs.Entry
	Existing vfs.Entry
}

// Resolution answers a Conflict.
type Resolution struct {
	Policy     config.ConflictPolicy
	ApplyToAll bool
}

// Event reports a state change or the progress of an item. An event without
// ItemID describes the job.
type Event struct {
	JobID, ItemID int
	Path          string
	State         State
	Bytes, Total  int64
	Speed         float64 // bytes per second
	Err           error
	Strategy      Strategy
}

// Failure is an item that could not be transferred.
type Failure struct {
	Pair
	Err error
}

// Summary counts the items of a finished job. Directories count when the job made
// or removed them.
type Summary struct {
	Done, Skipped, Failed, Cancelled int
	Failures                         []Failure
}

// Config of a Queue. Zero values get the defaults.
type Config struct {
	Parallelism  int
	PerHost      int
	MemoryCapMiB int
	RetryDelays  []time.Duration
	// Resolve is asked when a job's policy is "ask"; without it such a
	// conflict fails with ErrExists.
	Resolve func(context.Context, Conflict) (Resolution, error)
	Log     *slog.Logger
}

// Queue runs jobs in the background. It lives in memory only.
type Queue struct {
	cfg    Config
	ctx    context.Context
	cancel context.CancelFunc
	memory chan struct{}
	wg     sync.WaitGroup
	closed sync.Once

	mu      sync.Mutex
	jobs    []*job
	lastID  int
	running int
	hosts   map[string]int
	claimed map[string]bool

	events eventPump
}

type job struct {
	Job
	id       int
	strategy Strategy
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}

	// Guarded by Queue.mu.
	queue    []*item
	active   map[*item]bool
	scanning bool
	finished bool
	resume   chan struct{} // non-nil while paused
	summary  Summary
	dirs     []*item

	askMu   sync.Mutex
	decided config.ConflictPolicy
}

type item struct {
	id       int
	from, to string
	entry    vfs.Entry
	created  bool // directories: made by this job
	bytes    atomic.Int64
	claim    string // a destination name reserved while renaming

	// Guarded by Queue.mu.
	state State

	// Owned by the progress reporter.
	lastBytes int64
	speed     float64
}

// NewQueue starts a queue; canceling ctx cancels every job.
func NewQueue(ctx context.Context, cfg Config) *Queue {
	def := config.DefaultSettings().Transfer
	if cfg.Parallelism <= 0 {
		cfg.Parallelism = def.Parallelism
	}
	if cfg.PerHost <= 0 {
		cfg.PerHost = def.PerHostLimit
	}
	if cfg.MemoryCapMiB <= 0 {
		cfg.MemoryCapMiB = def.RelayMemoryCapMiB
	}
	if cfg.RetryDelays == nil {
		cfg.RetryDelays = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	q := &Queue{
		cfg:     cfg,
		memory:  make(chan struct{}, max(1, cfg.MemoryCapMiB<<20/streamMemory)),
		hosts:   map[string]int{},
		claimed: map[string]bool{},
	}
	q.ctx, q.cancel = context.WithCancel(ctx)
	q.events.init()
	q.wg.Add(1)
	go q.reportProgress()
	return q
}

// Events returns the channel of state changes and progress. Call it before Add
// and keep reading until the queue is closed.
func (q *Queue) Events() <-chan Event { return q.events.subscribe() }

// Add schedules a job and returns its ID.
func (q *Queue) Add(j Job) int {
	q.mu.Lock()
	q.lastID++
	n := &job{
		Job: j, id: q.lastID, strategy: Plan(j.Src, j.Dst, j.Options.Move),
		done: make(chan struct{}), active: map[*item]bool{}, scanning: true,
	}
	n.ctx, n.cancel = context.WithCancel(q.ctx)
	if j.Paused {
		n.resume = make(chan struct{})
	}
	q.jobs = append(q.jobs, n)
	q.mu.Unlock()

	q.wg.Add(1)
	go func() {
		defer q.wg.Done()
		q.scan(n)
		q.mu.Lock()
		defer q.mu.Unlock()
		n.scanning = false
		q.schedule()
	}()
	context.AfterFunc(n.ctx, func() { q.dropQueued(n) })
	return n.id
}

func (q *Queue) find(id int) *job {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.IndexFunc(q.jobs, func(j *job) bool { return j.id == id })
	if i < 0 {
		return nil
	}
	return q.jobs[i]
}

var errNoJob = errors.New("no such job")

// Wait blocks until the job has finished.
func (q *Queue) Wait(ctx context.Context, id int) (Summary, error) {
	j := q.find(id)
	if j == nil {
		return Summary{}, errNoJob
	}
	select {
	case <-j.done:
	case <-ctx.Done():
		return Summary{}, ctx.Err()
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return j.summary, nil
}

// Cancel stops a job.
func (q *Queue) Cancel(id int) {
	if j := q.find(id); j != nil {
		j.cancel()
	}
}

// Pause stops the data flow of a job and frees its worker and host slots.
func (q *Queue) Pause(id int) {
	j := q.find(id)
	if j == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if j.resume == nil && !j.finished {
		j.resume = make(chan struct{})
		q.events.send(Event{JobID: j.id, State: Paused, Strategy: j.strategy})
	}
}

// Resume continues a paused job.
func (q *Queue) Resume(id int) {
	j := q.find(id)
	if j == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if j.resume != nil {
		close(j.resume)
		j.resume = nil
		q.events.send(Event{JobID: j.id, State: Running, Strategy: j.strategy})
		q.schedule()
	}
}

// Retry adds a job for the failed items of a finished one.
func (q *Queue) Retry(id int) (int, bool) {
	j := q.find(id)
	if j == nil {
		return 0, false
	}
	q.mu.Lock()
	again := j.Job
	again.Items, again.Paused = nil, false
	if j.finished {
		for _, f := range j.summary.Failures {
			again.Items = append(again.Items, f.Pair)
		}
	}
	q.mu.Unlock()
	if len(again.Items) == 0 {
		return 0, false
	}
	again.Options.Recursive = true
	return q.Add(again), true
}

// Close cancels everything, waits for cleanup and closes the event channel.
func (q *Queue) Close() {
	q.closed.Do(func() {
		q.cancel()
		q.mu.Lock()
		jobs := slices.Clone(q.jobs)
		q.mu.Unlock()
		for _, j := range jobs {
			<-j.done
		}
		q.wg.Wait()
		q.events.close()
	})
}

func hostKeys(j *job) []string {
	var keys []string
	if j.Src.Kind() == vfs.SFTP {
		keys = append(keys, j.Src.ID())
	}
	if j.Dst.Kind() == vfs.SFTP && j.Dst.ID() != j.Src.ID() {
		keys = append(keys, j.Dst.ID())
	}
	return keys
}

func (q *Queue) occupy(j *job, delta int) {
	q.running += delta
	for _, h := range hostKeys(j) {
		q.hosts[h] += delta
	}
}

// schedule starts what can start and finishes what is complete. q.mu is held.
func (q *Queue) schedule() {
	for _, j := range q.jobs {
		if j.finished {
			continue
		}
		for i := 0; j.resume == nil && i < len(j.queue) && i < scanLimit && q.running < q.cfg.Parallelism; {
			it := j.queue[i]
			busy := slices.ContainsFunc(hostKeys(j), func(h string) bool { return q.hosts[h] >= q.cfg.PerHost })
			if busy {
				break
			}
			// Items with one destination run one after the other.
			keys := claimKeys(j.Dst, it.to)
			if q.anyClaimed(keys) {
				i++
				continue
			}
			j.queue = slices.Delete(j.queue, i, i+1)
			for _, k := range keys {
				q.claimed[k] = true
			}
			q.occupy(j, 1)
			j.active[it] = true
			it.state = Running
			q.events.send(q.event(j, it, nil))
			q.wg.Add(1)
			go q.run(j, it, keys)
		}
		if !j.scanning && len(j.queue) == 0 && len(j.active) == 0 {
			j.finished = true
			q.wg.Add(1)
			go q.finish(j)
		}
	}
}

func (q *Queue) anyClaimed(keys []string) bool {
	return slices.ContainsFunc(keys, func(k string) bool { return q.claimed[k] })
}

func (q *Queue) event(j *job, it *item, err error) Event {
	total := it.entry.Size
	if it.entry.IsDir {
		total = 0 // the size of a directory entry is not data to transfer
	}
	return Event{
		JobID: j.id, ItemID: it.id, Path: it.from, State: it.state,
		Bytes: it.bytes.Load(), Total: total, Err: err, Strategy: j.strategy,
	}
}

// settle records the final state of an item. q.mu is held.
func (q *Queue) settle(j *job, it *item, state State, err error) {
	it.state = state
	switch state {
	case Done:
		j.summary.Done++
	case Skipped:
		j.summary.Skipped++
	case Cancelled:
		j.summary.Cancelled++
	default:
		it.state = Failed
		j.summary.Failed++
		j.summary.Failures = append(j.summary.Failures, Failure{Pair{it.from, it.to}, err})
		q.cfg.Log.Error("transfer failed", "job", j.id, "item", it.from, "strategy", j.strategy, "error", err)
	}
	q.events.send(q.event(j, it, err))
}

func (q *Queue) run(j *job, it *item, claims []string) {
	defer q.wg.Done()
	state, err := q.transfer(j, it)

	q.mu.Lock()
	defer q.mu.Unlock()
	for _, k := range claims {
		delete(q.claimed, k)
	}
	delete(q.claimed, it.claim)
	q.occupy(j, -1)
	delete(j.active, it)
	q.settle(j, it, state, err)
	q.schedule()
}

func (q *Queue) dropQueued(j *job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, it := range j.queue {
		q.settle(j, it, Cancelled, context.Canceled)
	}
	j.queue = nil
	if j.resume != nil {
		close(j.resume)
		j.resume = nil
	}
	q.schedule()
}

// gate blocks while the job is paused, giving up the slots meanwhile.
func (q *Queue) gate(ctx context.Context, j *job, it *item) error {
	for {
		q.mu.Lock()
		resume := j.resume
		if resume == nil {
			q.mu.Unlock()
			return ctx.Err()
		}
		it.state = Paused
		q.occupy(j, -1)
		q.events.send(q.event(j, it, nil))
		q.schedule()
		q.mu.Unlock()

		select {
		case <-resume:
		case <-ctx.Done():
		}

		q.mu.Lock()
		q.occupy(j, 1)
		it.state = Running
		q.events.send(q.event(j, it, nil))
		q.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}

func (q *Queue) reportProgress() {
	defer q.wg.Done()
	ticker := time.NewTicker(progressInterval)
	defer ticker.Stop()
	for {
		select {
		case <-q.ctx.Done():
			return
		case <-ticker.C:
		}
		q.mu.Lock()
		for _, j := range q.jobs {
			for it := range j.active {
				if it.state != Running {
					continue
				}
				n := it.bytes.Load()
				current := float64(n-it.lastBytes) / progressInterval.Seconds()
				it.lastBytes = n
				it.speed = 0.8*it.speed + 0.2*max(0, current)
				e := q.event(j, it, nil)
				e.Speed = it.speed
				q.events.progress(e)
			}
		}
		q.mu.Unlock()
	}
}

// eventPump never blocks the workers: state changes are buffered and only the
// latest progress of an item is kept.
type eventPump struct {
	mu      sync.Mutex
	out     chan Event
	pending []Event
	wake    chan struct{}
	stop    chan struct{}
	stopped chan struct{}
}

func (p *eventPump) init() {
	p.wake = make(chan struct{}, 1)
	p.stop = make(chan struct{})
}

func (p *eventPump) subscribe() <-chan Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.out == nil {
		p.out = make(chan Event)
		p.stopped = make(chan struct{})
		go p.pump()
	}
	return p.out
}

func (p *eventPump) send(e Event) { p.add(e, false) }

func (p *eventPump) progress(e Event) { p.add(e, true) }

func (p *eventPump) add(e Event, replace bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.out == nil {
		return
	}
	if replace {
		i := slices.IndexFunc(p.pending, func(o Event) bool {
			return o.JobID == e.JobID && o.ItemID == e.ItemID && o.State == e.State
		})
		if i >= 0 {
			p.pending[i] = e
			return
		}
	}
	p.pending = append(p.pending, e)
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *eventPump) pump() {
	defer close(p.stopped)
	defer close(p.out)
	for {
		p.mu.Lock()
		batch := p.pending
		p.pending = nil
		p.mu.Unlock()
		for _, e := range batch {
			select {
			case p.out <- e:
			case <-p.stop:
				return
			}
		}
		if len(batch) == 0 {
			select {
			case <-p.wake:
			case <-p.stop:
				return
			}
		}
	}
}

func (p *eventPump) close() {
	p.mu.Lock()
	stopped := p.stopped
	p.mu.Unlock()
	close(p.stop)
	if stopped != nil {
		<-stopped
	}
}
