package operation

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	operationpb "github.com/yandex-cloud/go-genproto/yandex/cloud/operation"
)

type getOperationFunc func(context.Context, *operationpb.GetOperationRequest, ...grpc.CallOption) (*operationpb.Operation, error)

func (f getOperationFunc) Get(ctx context.Context, req *operationpb.GetOperationRequest, opts ...grpc.CallOption) (*operationpb.Operation, error) {
	return f(ctx, req, opts...)
}

func TestRawOperation(t *testing.T) {
	raw := &operationpb.Operation{Id: "test", Metadata: Any(t, wrapperspb.Int32(1))}
	final := &operationpb.Operation{Id: "test", Done: true, Metadata: Any(t, wrapperspb.Int32(2)),
		Result: &operationpb.Operation_Response{Response: Any(t, wrapperspb.String("ok"))}}
	calls := 0
	get := getOperationFunc(func(ctx context.Context, req *operationpb.GetOperationRequest, opts ...grpc.CallOption) (*operationpb.Operation, error) {
		require.Equal(t, raw.Id, req.OperationId)
		require.Contains(t, opts, grpc.WaitForReady(true))
		calls++
		if calls == 1 {
			return raw, nil
		}
		return final, nil
	})
	op, err := NewRawOperation(get, raw)
	require.NoError(t, err)
	Equal(t, wrapperspb.Int32(1), op.Metadata())
	require.NoError(t, op.PollOnce(t.Context(), grpc.WaitForReady(true)))
	result, err := op.Wait(t.Context(), grpc.WaitForReady(true))
	require.NoError(t, err)
	Equal(t, wrapperspb.String("ok"), result)
	Equal(t, wrapperspb.Int32(2), op.Metadata())
	_, err = op.Wait(t.Context())
	require.NoError(t, err)
	require.Equal(t, 2, calls)
	_, err = NewOperation(raw, &Concretization{MetadataType: (*wrapperspb.StringValue)(nil)})
	require.ErrorContains(t, err, "metadata")
}

func TestRawOperationErrors(t *testing.T) {
	get := getOperationFunc(func(context.Context, *operationpb.GetOperationRequest, ...grpc.CallOption) (*operationpb.Operation, error) {
		t.Fatal("unexpected poll")
		return nil, nil
	})
	_, err := NewRawOperation(get, nil)
	require.Error(t, err)
	_, err = NewRawOperation(nil, &operationpb.Operation{})
	require.Error(t, err)
	failed := &operationpb.Operation{Id: "failed", Done: true, Result: &operationpb.Operation_Error{Error: status.New(codes.PermissionDenied, "denied").Proto()}}
	for _, makeOp := range []func() (*Operation, error){
		func() (*Operation, error) { return NewRawOperation(get, failed) },
		func() (*Operation, error) {
			return NewOperation(failed, &Concretization{ResponseType: (*wrapperspb.StringValue)(nil)})
		},
	} {
		op, err := makeOp()
		require.NoError(t, err)
		_, err = op.Wait(t.Context())
		require.Equal(t, codes.PermissionDenied, status.Code(err))
	}
}

func TestCanceledRawOperationDoesNotPoll(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	op, err := NewRawOperation(getOperationFunc(func(context.Context, *operationpb.GetOperationRequest, ...grpc.CallOption) (*operationpb.Operation, error) {
		t.Fatal("canceled operation polled")
		return nil, nil
	}), &operationpb.Operation{Id: "no-poll"})
	require.NoError(t, err)
	_, err = op.Wait(ctx)
	require.ErrorIs(t, err, context.Canceled)
}

func TestRawOperationUnknownPayloadAndTerminalStatus(t *testing.T) {
	unknown := &anypb.Any{TypeUrl: "type.googleapis.com/test.unregistered.Result"}
	final := &operationpb.Operation{Id: "id", Done: true, Metadata: unknown, Result: &operationpb.Operation_Response{Response: unknown}}
	calls := 0
	get := getOperationFunc(func(context.Context, *operationpb.GetOperationRequest, ...grpc.CallOption) (*operationpb.Operation, error) {
		calls++
		return final, nil
	})
	op, err := NewRawOperation(get, final)
	require.NoError(t, err)
	response, err := op.Wait(t.Context())
	require.NoError(t, err)
	require.Same(t, unknown, response)
	require.Same(t, unknown, op.Metadata())
	_, err = NewOperation(final, &Concretization{})
	require.Error(t, err)
	final = &operationpb.Operation{Id: "id", Done: true, Result: &operationpb.Operation_Error{Error: status.New(codes.Aborted, "failed").Proto()}}
	op, err = NewRawOperation(get, &operationpb.Operation{Id: "id"})
	require.NoError(t, err)
	for range 2 {
		_, err = op.Wait(t.Context())
		require.Equal(t, codes.Aborted, status.Code(err))
		require.True(t, op.Done())
		require.Equal(t, codes.Aborted, status.Code(op.Error()))
	}
	require.Equal(t, 1, calls)
}
