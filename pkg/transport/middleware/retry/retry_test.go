package retry

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestPerCallRetries(t *testing.T) {
	var keys, attempts []string
	var backoffs []int
	interceptor := Interceptor(WithAttemptHeader(true), WithBackoff(func(n int) time.Duration {
		backoffs = append(backoffs, n)
		return 0
	}))
	invoke := func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, opts ...grpc.CallOption) error {
		md, _ := metadata.FromOutgoingContext(ctx)
		require.Len(t, md.Get("idempotency-key"), 1)
		keys = append(keys, md.Get("idempotency-key")[0])
		attempts = append(attempts, md.Get("x-retry-attempt")...)
		return status.Error(codes.Aborted, "conflict")
	}
	err := interceptor(t.Context(), "", nil, nil, nil, invoke, WithMax(2), WithCodes(codes.Aborted))
	require.Equal(t, codes.Aborted, status.Code(err))
	require.Len(t, keys, 3)
	require.NotEmpty(t, keys[0])
	require.Equal(t, []string{keys[0], keys[0], keys[0]}, keys)
	require.Equal(t, []int{0, 1}, backoffs)
	require.Equal(t, []string{"1", "2"}, attempts)
	original := metadata.AppendToOutgoingContext(t.Context(), "idempotency-key", "given")
	err = interceptor(original, "", nil, nil, nil, invoke, WithMax(3))
	require.Error(t, err)
	require.Len(t, keys, 4)
	require.Equal(t, "given", keys[3])
}

func TestTimeoutAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		attempts := 0
		invoke := func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
			attempts++
			if attempts == 2 {
				return nil
			}
			<-ctx.Done()
			return status.FromContextError(ctx.Err()).Err()
		}
		f := Interceptor(WithMax(1), WithPerCallTimeout(time.Second))
		require.NoError(t, f(t.Context(), "", nil, nil, nil, invoke))
		require.Equal(t, 2, attempts)
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		err := f(ctx, "", nil, nil, nil, invoke, WithBackoff(func(int) time.Duration { return time.Hour }))
		require.Equal(t, codes.DeadlineExceeded, status.Code(err))
		require.Equal(t, 3, attempts)
	})
}
