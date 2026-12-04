package rpc

import (
	"context"
	"math/rand/v2"
	"sync"
	"time"

	"connectrpc.com/connect"
)

// tries is the most times a call is sent.
const tries = 3

// retries sends a failed call again, but only when that can't do harm: the
// call is safe to repeat, the failure is one a second try can fix, there's
// time left for it, and the budget allows it.
type retries struct {
	budget *budget
	random func() float64                                   // the jitter
	sleep  func(ctx context.Context, d time.Duration) error // the wait
}

func (r retries) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		for try := 1; ; try++ {
			res, err := next(ctx, req)
			if err == nil {
				r.budget.earn()
				return res, nil
			}
			if try == tries || !again(err) || !safe(req) {
				return res, err
			}
			wait := backoff(try, r.random)
			if end, ok := ctx.Deadline(); ok && time.Until(end) < wait+MinLeft {
				return res, err
			}
			if !r.budget.spend() || r.sleep(ctx, wait) != nil {
				return res, err
			}
		}
	}
}

func (r retries) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (r retries) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

// again says a failure is worth another try: the call never reached a server
// that could do it, or the server said it was too busy. A deadline that's
// passed, a refusal or a bug won't be different the second time.
func again(err error) bool {
	return connect.CodeOf(err) == connect.CodeUnavailable
}

// safe says a call can be sent twice: its contract says it has no side
// effects or is idempotent, or it carries an idempotency key.
func safe(req connect.AnyRequest) bool {
	if req.Spec().IdempotencyLevel != connect.IdempotencyUnknown {
		return true
	}
	keyed, ok := req.Any().(interface{ GetIdempotencyKey() string })
	return ok && keyed.GetIdempotencyKey() != ""
}

// backoff is how long to wait after try n: anything from nothing up to a
// ceiling that doubles with every try. The randomness spreads the callers
// out, so they don't all come back at the same moment.
func backoff(try int, random func() float64) time.Duration {
	ceiling := min(time.Second, 50*time.Millisecond<<try)
	return time.Duration(random() * float64(ceiling))
}

// A budget keeps retries to about a tenth of the calls that work. Each one
// that works adds a tenth of a token, each retry spends one, and it holds ten
// at most. When everything is failing, it runs dry and the retries stop.
type budget struct {
	mu     sync.Mutex
	tokens float64
}

func newBudget() *budget {
	return &budget{tokens: 10}
}

func (b *budget) earn() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tokens = min(10, b.tokens+0.1)
}

func (b *budget) spend() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// sleep waits for d, or until ctx is done.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// budgets is one budget per service: every client of it, in this process, shares it.
var budgets sync.Map

func retrying(baseURL string) retries {
	b, _ := budgets.LoadOrStore(baseURL, newBudget())
	return retries{budget: b.(*budget), random: rand.Float64, sleep: sleep}
}
