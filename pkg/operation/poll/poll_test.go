package poll_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	rpcstatus "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/yandex-cloud/go-sdk/v2/pkg/operation/poll"
)

type operation struct {
	done    bool
	failure *rpcstatus.Status
}

func (*operation) GetId() string                  { return "operation-id" }
func (op *operation) GetDone() bool               { return op.done }
func (op *operation) GetError() *rpcstatus.Status { return op.failure }

func TestWaitWithoutCloudDescriptors(t *testing.T) {
	for _, path := range []string{"yandex/cloud/operation/operation.proto", "yandex/cloud/api/tools/options.proto"} {
		_, err := protoregistry.GlobalFiles.FindFileByPath(path)
		require.ErrorIs(t, err, protoregistry.NotFound, path)
	}

	calls := 0
	ready := &operation{done: true}
	get := func(_ context.Context, id string, opts ...grpc.CallOption) (*operation, error) {
		calls++
		require.Equal(t, ready.GetId(), id)
		require.Contains(t, opts, grpc.WaitForReady(true))
		if calls == 1 {
			for _, opt := range opts {
				if header, ok := opt.(grpc.HeaderCallOption); ok {
					header.HeaderAddr.Set("x-operation-poll-interval", "0")
				}
			}
			return nil, status.Error(codes.NotFound, "not replicated yet")
		}
		return ready, nil
	}
	got, err := poll.Wait(t.Context(), &operation{}, get, grpc.WaitForReady(true))
	require.NoError(t, err)
	require.Same(t, ready, got)
	require.Equal(t, 2, calls)
}

func TestWaitAlreadyDone(t *testing.T) {
	ready := &operation{done: true}
	got, err := poll.Wait(t.Context(), ready, nil)
	require.NoError(t, err)
	require.Same(t, ready, got)

	failed := &operation{done: true, failure: status.New(codes.Aborted, "failed").Proto()}
	got, err = poll.Wait(t.Context(), failed, nil)
	require.Same(t, failed, got)
	require.Equal(t, codes.Aborted, status.Code(err))
	require.ErrorContains(t, err, "operation (id=operation-id) failed")
}

func TestWaitCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	get := func(context.Context, string, ...grpc.CallOption) (*operation, error) {
		t.Fatal("polling a cancelled context")
		return nil, nil
	}
	got, err := poll.Wait(ctx, &operation{}, get)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, got)
}

func TestWaitMissingGetter(t *testing.T) {
	got, err := poll.Wait(t.Context(), &operation{}, nil)
	require.ErrorContains(t, err, "getter is required")
	require.Nil(t, got)
}
