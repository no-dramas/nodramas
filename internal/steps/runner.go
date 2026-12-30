// Package steps is the installer without its screens: what has to be done, in
// what order, and whether this Mac already has it.
//
// A step is finished when a look at the machine says so, not because a file says
// it ran. That is what makes quitting, crashing and restarting safe.
package steps

import (
	"context"
	"errors"
	"sync"
	"time"
)

type Kind int

const (
	Auto     Kind = iota // the installer does it
	Manual               // the person does it, away from the installer
	Terminal             // a command that asks questions, so it gets the real terminal
)

type Status int

const (
	Waiting Status = iota
	Running
	Yours // it is the person's turn
	Failed
	Later // put off; offered once more at the end
	Done
)

type Step struct {
	ID    string
	Title string
	Kind  Kind
	Text  string // what to do, or what is about to happen
	Open  string // a link or app that [o] opens

	// Needs must be done first. After only has to be out of the way: finished,
	// failed, put off, or started by the person and now being watched.
	Needs, After []string

	// Check looks at the machine. Without one, the step is remembered as done for
	// as long as Fingerprint returns the same thing.
	Check       func(context.Context) bool
	Fingerprint func() string
	// TrustRun takes a run that succeeded as done even if Check disagrees.
	TrustRun bool

	Run     func(context.Context, func(Progress)) error
	Command string // for Terminal

	// OnDone runs once, when the step is first known to be done.
	OnDone func()
}

type Progress struct {
	Now         string
	Done, Total int
}

// View is a copy of a step for the screens to draw.
type View struct {
	ID, Title, Text, Open, Command string
	Kind                           Kind
	Status                         Status
	Watched                        bool // it has a check, so it can finish by itself
	Started                        bool // the person says they have started it
	Since                          time.Time
	Try                            int
	Err                            string
	Progress                       Progress
}

type item struct {
	Step
	View
	nextCheck time.Time
	checking  bool
	checked   bool
}

const Tries = 3

type Runner struct {
	mu       sync.Mutex
	items    []*item
	store    *Store
	busy     bool
	round    int
	ready    bool
	finished bool
	held     bool

	Pause      func(try int) time.Duration // before the next try
	WatchEvery time.Duration
}

func NewRunner(store *Store, list []Step) *Runner {
	r := &Runner{
		store:      store,
		Pause:      func(try int) time.Duration { return time.Duration(try*try) * 5 * time.Second },
		WatchEvery: 5 * time.Second,
	}
	r.Add(list...)
	return r
}

// Add appends steps: the config repo's own list is only known once it is here.
func (r *Runner) Add(list ...Step) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range list {
		if r.find(s.ID) != nil {
			continue
		}
		r.items = append(r.items, &item{Step: s, View: View{
			ID: s.ID, Title: s.Title, Text: s.Text, Open: s.Open, Command: s.Command,
			Kind: s.Kind, Watched: s.Check != nil && s.Kind != Auto,
		}})
	}
}

func (r *Runner) find(id string) *item {
	for _, it := range r.items {
		if it.Step.ID == id {
			return it
		}
	}
	return nil
}

func (r *Runner) Steps() []View {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]View, len(r.items))
	for i, it := range r.items {
		out[i] = it.View
	}
	return out
}

// Ready is true once every step has been looked at.
func (r *Runner) Ready() bool    { r.mu.Lock(); defer r.mu.Unlock(); return r.ready }
func (r *Runner) Finished() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.finished }

func (it *item) set(s Status) {
	if it.Status != s {
		it.Status, it.Since = s, time.Now()
	}
}

// isDone may take a while, so it is called without the lock.
func (r *Runner) isDone(ctx context.Context, it *item) bool {
	if it.Check != nil {
		return it.Check(ctx) || r.store.Has(it.Step.ID, "by hand")
	}
	return r.store.Has(it.Step.ID, it.fingerprint())
}

func (it *item) fingerprint() string {
	if it.Fingerprint == nil {
		return "done"
	}
	return it.Fingerprint()
}

func (r *Runner) markDone(it *item) {
	r.mu.Lock()
	already := it.Status == Done
	it.set(Done)
	it.Err = ""
	r.mu.Unlock()
	if !already && it.OnDone != nil {
		it.OnDone()
	}
}

// Look checks every step in order. A step whose needs aren't met can't be done,
// and its check may not even run yet.
func (r *Runner) Look(ctx context.Context) {
	for i := 0; ; i++ {
		r.mu.Lock()
		if i >= len(r.items) { // OnDone may have added some
			r.ready = true
			r.mu.Unlock()
			return
		}
		it := r.items[i]
		ok := it.Status != Done && r.needsMet(it)
		r.mu.Unlock()
		if ok && r.isDone(ctx, it) {
			r.markDone(it)
		}
	}
}

func (r *Runner) needsMet(it *item) bool {
	for _, id := range it.Needs {
		if n := r.find(id); n == nil || n.Status != Done {
			return false
		}
	}
	return true
}

func (r *Runner) runnable(it *item) bool {
	if it.Status != Waiting || !r.needsMet(it) {
		return false
	}
	for _, id := range it.After {
		if n := r.find(id); n != nil && !r.outOfTheWay(n) {
			return false
		}
	}
	return true
}

func (r *Runner) outOfTheWay(it *item) bool {
	switch it.Status {
	case Done, Later, Failed:
		return true
	case Yours:
		return it.Started
	case Waiting:
		// It can't start until something it needs is done, and that is itself put
		// off or being watched. Waiting for it could be for ever.
		for _, id := range it.Needs {
			if n := r.find(id); n != nil && n.Status != Done && r.outOfTheWay(n) {
				return true
			}
		}
	}
	return false
}

// Hold keeps the work from starting until Resume, so someone coming back can see
// where things stand first.
func (r *Runner) Hold()   { r.mu.Lock(); defer r.mu.Unlock(); r.held = true }
func (r *Runner) Resume() { r.mu.Lock(); defer r.mu.Unlock(); r.held = false }

// Run does the work until ctx ends. It keeps going after everything is finished,
// because a person can still come back to a step they put off.
func (r *Runner) Run(ctx context.Context) {
	for ctx.Err() == nil {
		r.turn(ctx)
		select {
		case <-ctx.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (r *Runner) turn(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.held {
		return
	}

	active := r.busy
	for _, it := range r.items {
		if !r.runnable(it) {
			continue
		}
		if it.Kind() != Auto {
			it.set(Yours)
			it.nextCheck = time.Time{}
		} else if !r.busy {
			r.busy, active = true, true
			it.set(Running)
			go r.work(ctx, it)
		} else {
			active = true
		}
	}
	for _, it := range r.items {
		if it.Status == Yours || it.Status == Failed {
			active = true
		}
		// A step put off is still watched: it may get done anyway.
		if it.Kind() != Auto && (it.Status == Yours || it.Status == Later) &&
			!it.checking && time.Now().After(it.nextCheck) && (it.Check != nil || !it.checked) {
			it.checking = true
			go r.watch(ctx, it)
		}
	}
	if active {
		r.finished = false
		return
	}
	if r.round == 0 {
		r.round = 1
		again := false
		for _, it := range r.items {
			if it.Status == Later {
				it.set(Waiting)
				it.Started, again = false, true
			}
		}
		if again {
			return
		}
	}
	r.finished = true
}

func (it *item) Kind() Kind { return it.Step.Kind }

func (r *Runner) watch(ctx context.Context, it *item) {
	done := r.isDone(ctx, it)
	if done {
		r.markDone(it)
	}
	r.mu.Lock()
	it.checking, it.checked = false, true
	it.nextCheck = time.Now().Add(r.WatchEvery)
	r.mu.Unlock()
}

func (r *Runner) work(ctx context.Context, it *item) {
	defer func() {
		r.mu.Lock()
		r.busy = false
		r.mu.Unlock()
	}()
	if r.isDone(ctx, it) {
		r.markDone(it)
		return
	}
	var err error
	for try := 1; try <= Tries; try++ {
		r.mu.Lock()
		it.Try, it.Progress = try, Progress{}
		r.mu.Unlock()

		err = it.Run(ctx, func(p Progress) {
			r.mu.Lock()
			it.Progress = p
			r.mu.Unlock()
		})
		if ctx.Err() != nil {
			return
		}
		if err == nil && it.Check != nil && !it.TrustRun && !it.Check(ctx) {
			err = errors.New("it ran without an error, but this Mac still doesn't have it")
		}
		if err == nil {
			if it.Check == nil {
				r.store.Set(it.Step.ID, it.fingerprint())
			}
			r.markDone(it)
			return
		}
		var stop Permanent
		if errors.As(err, &stop) {
			break
		}
		if try < Tries {
			r.mu.Lock()
			it.Progress = Progress{Now: "That didn't work. Trying again in a moment"}
			r.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-time.After(r.Pause(try)):
			}
		}
	}
	r.mu.Lock()
	it.Err = err.Error()
	it.set(Failed)
	r.mu.Unlock()
}

// Permanent is an error that trying again won't fix.
type Permanent struct{ error }

// What a person can do to a step.

func (r *Runner) change(id string, from []Status, f func(*item)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	it := r.find(id)
	if it == nil {
		return
	}
	for _, s := range from {
		if it.Status == s {
			f(it)
			return
		}
	}
}

func (r *Runner) Retry(id string) {
	r.change(id, []Status{Failed, Later}, func(it *item) { it.Err = ""; it.set(Waiting) })
}

func (r *Runner) PutOff(id string) {
	r.change(id, []Status{Yours, Failed}, func(it *item) { it.set(Later) })
}

// Start says the person has begun a step that finishes by itself, so the screen
// can move on to the next one while this is watched.
func (r *Runner) Start(id string) {
	r.change(id, []Status{Yours}, func(it *item) { it.Started = true })
}

// Confirm takes the person's word for it.
func (r *Runner) Confirm(id string) {
	r.mu.Lock()
	it := r.find(id)
	ok := it != nil && (it.Status == Yours || it.Status == Later)
	r.mu.Unlock()
	if !ok {
		return
	}
	if it.Check != nil {
		r.store.Set(id, "by hand")
	} else {
		r.store.Set(id, it.fingerprint())
	}
	r.markDone(it)
}

// CommandEnded follows a Terminal step's command.
func (r *Runner) CommandEnded(ctx context.Context, id string, err error) {
	r.mu.Lock()
	it := r.find(id)
	r.mu.Unlock()
	if it == nil {
		return
	}
	if err == nil && it.Check == nil {
		r.Confirm(id)
		return
	}
	if err == nil && it.Check(ctx) {
		r.markDone(it)
		return
	}
	r.mu.Lock()
	it.Err = "That didn't finish. Press return to try again."
	r.mu.Unlock()
}

// Again runs a finished step once more.
func (r *Runner) Again(id string) {
	r.store.Forget(id)
	r.change(id, []Status{Done}, func(it *item) { it.set(Waiting); r.finished = false })
}

// Settle waits for the command that was running when the context ended.
func (r *Runner) Settle(max time.Duration) {
	for end := time.Now().Add(max); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		r.mu.Lock()
		busy := r.busy
		r.mu.Unlock()
		if !busy {
			return
		}
	}
}
