// Package retry provides opt-in, per-call retries for unary gRPC methods.
// Prefer pkg/options/retry for service-wide gRPC policies. Do not combine
// both policies on the same method, since their attempt limits multiply.
package retry

import (
	"context"
	"slices"
	"strconv"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/yandex-cloud/go-sdk/v2/pkg/transport/middleware/idempotency"
)

// BackoffFunc returns the delay before a retry, starting with retry index zero.
type BackoffFunc func(int) time.Duration

type policy struct {
	max     int
	codes   []codes.Code
	backoff BackoffFunc
	timeout time.Duration
	header  bool
}

type callOption struct {
	grpc.EmptyCallOption
	apply func(*policy)
}

func (p policy) with(opts []grpc.CallOption) policy {
	for _, opt := range opts {
		if o, ok := opt.(callOption); ok {
			o.apply(&p)
		}
	}
	return p
}

// WithMax sets the number of retries after the first attempt. A negative
// value retries until success, a non-retryable error or context cancellation.
func WithMax(n int) grpc.CallOption {
	return callOption{apply: func(p *policy) { p.max = n }}
}

// WithCodes replaces the default Unavailable and ResourceExhausted statuses.
func WithCodes(cs ...codes.Code) grpc.CallOption {
	cs = slices.Clone(cs)
	return callOption{apply: func(p *policy) { p.codes = cs }}
}

// WithBackoff sets a context-cancelable delay between attempts.
func WithBackoff(f BackoffFunc) grpc.CallOption {
	return callOption{apply: func(p *policy) { p.backoff = f }}
}

// WithPerCallTimeout limits each attempt independently of the overall deadline.
func WithPerCallTimeout(timeout time.Duration) grpc.CallOption {
	return callOption{apply: func(p *policy) { p.timeout = timeout }}
}

// WithAttemptHeader adds x-retry-attempt on retries, starting at one.
func WithAttemptHeader(enabled bool) grpc.CallOption {
	return callOption{apply: func(p *policy) { p.header = enabled }}
}

// WithDefaultInterceptor enables call options without retrying by default.
func WithDefaultInterceptor() grpc.DialOption {
	return grpc.WithChainUnaryInterceptor(Interceptor())
}

// Interceptor applies per-call overrides to the defaults. All attempts reuse one
// idempotency key. Only retry calls that can safely be repeated.
func Interceptor(defaults ...grpc.CallOption) grpc.UnaryClientInterceptor {
	base := policy{codes: []codes.Code{codes.Unavailable, codes.ResourceExhausted}}.with(defaults)
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		p := base.with(opts)
		ctx = idempotency.EnsureToken(ctx)
		for attempt := 0; ; attempt++ {
			if err := ctx.Err(); err != nil {
				return status.FromContextError(err).Err()
			}
			callCtx := ctx
			if p.header && attempt > 0 {
				callCtx = metadata.AppendToOutgoingContext(ctx, "x-retry-attempt", strconv.Itoa(attempt))
			}
			var cancel context.CancelFunc
			if p.timeout > 0 {
				callCtx, cancel = context.WithTimeout(callCtx, p.timeout)
			}
			err := invoke(callCtx, method, req, reply, cc, opts...)
			timedOut := callCtx.Err() == context.DeadlineExceeded
			if cancel != nil {
				cancel()
			}
			if err == nil {
				return nil
			}
			if ctx.Err() != nil {
				return status.FromContextError(ctx.Err()).Err()
			}
			if attempt == p.max || (!timedOut && !slices.Contains(p.codes, status.Code(err))) {
				return err
			}
			if p.backoff != nil {
				delay := p.backoff(attempt)
				if delay <= 0 {
					continue
				}
				select {
				case <-ctx.Done():
					return status.FromContextError(ctx.Err()).Err()
				case <-time.After(delay):
				}
			}
		}
	}
}
