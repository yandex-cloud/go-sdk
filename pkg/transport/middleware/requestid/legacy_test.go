package requestid

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestRequestIDErrorFormats(t *testing.T) {
	original := status.Error(codes.PermissionDenied, "denied")
	ctx := metadata.NewOutgoingContext(t.Context(), metadata.Pairs(
		clientTraceIDHeader, "trace", clientRequestIDHeader, "previous", "extra", "value",
	))
	for _, tc := range []struct {
		name      string
		intercept grpc.UnaryClientInterceptor
		header    metadata.MD
		legacy    bool
	}{
		{"SDK", Interceptor(), nil, false},
		{"SDK client", ClientRequestIDInterceptor(), nil, false},
		{"legacy headers", LegacyClientRequestIDInterceptor(), responseHeader("server", "span"), true},
		{"legacy trailers only", LegacyClientRequestIDInterceptor(), nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sentID string
			invoke := func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, opts ...grpc.CallOption) error {
				md, _ := metadata.FromOutgoingContext(ctx)
				require.Equal(t, []string{"trace"}, md.Get(clientTraceIDHeader))
				require.Equal(t, []string{"value"}, md.Get("extra"))
				require.Len(t, md.Get(clientRequestIDHeader), 1)
				sentID = md.Get(clientRequestIDHeader)[0]
				if tc.legacy {
					require.Empty(t, md.Get(requestIDHeader))
					require.NoError(t, uuid.Validate(sentID))
				}
				for _, opt := range opts {
					switch o := opt.(type) {
					case grpc.HeaderCallOption:
						*o.HeaderAddr = tc.header
					case grpc.TrailerCallOption:
						*o.TrailerAddr = responseHeader("trailer", "trailer-span")
					}
				}
				return original
			}

			err := tc.intercept(ctx, "/service/Call", nil, nil, nil, invoke)
			require.Equal(t, status.Convert(original), status.Convert(err))
			ids, ok := RequestIDsFromError(err)
			require.True(t, ok)
			if tc.legacy {
				prefix := ""
				if tc.header != nil {
					prefix = "server-request-id = server server-trace-id = span "
				}
				require.EqualError(t, err, prefix+"client-request-id = "+sentID+" client-trace-id = trace "+original.Error())
				require.Equal(t, sentID, ids.ClientRequestID)
				require.Equal(t, getKeyFromMD(tc.header, requestIDHeader), ids.RequestID)
				require.Equal(t, getKeyFromMD(tc.header, serverTraceIDHeader), ids.ServerTraceID)
				require.Nil(t, errors.Unwrap(err))
				return
			}

			require.IsType(t, &ErrorWithRequestIDs{}, err)
			require.Same(t, original, errors.Unwrap(err))
			require.Equal(t, "trailer", ids.RequestID)
			prefix := "x-request-id = trailer x-server-trace-id = trailer-span "
			if ids.ClientRequestID != "" {
				require.Equal(t, sentID, ids.ClientRequestID)
				require.NoError(t, uuid.Validate(sentID))
				prefix += "x-client-request-id = " + sentID + " "
			}
			require.EqualError(t, err, prefix+"x-client-trace-id = trace "+original.Error())
		})
	}
}

func TestLegacyNestedInterceptorsKeepSentID(t *testing.T) {
	intercept := LegacyClientRequestIDInterceptor()
	var inner error
	var sentID string
	outer := func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, opts ...grpc.CallOption) error {
		inner = intercept(ctx, method, req, reply, cc, func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
			md, _ := metadata.FromOutgoingContext(ctx)
			require.Len(t, md.Get(clientRequestIDHeader), 1)
			sentID = md.Get(clientRequestIDHeader)[0]
			return errors.New("failed")
		}, opts...)
		return inner
	}
	err := intercept(t.Context(), "/service/Call", nil, nil, nil, outer)
	require.Same(t, inner, err)
	ids, ok := RequestIDsFromError(err)
	require.True(t, ok)
	require.NoError(t, uuid.Validate(ids.ClientTraceID))
	require.NoError(t, uuid.Validate(ids.ClientRequestID))
	require.Equal(t, sentID, ids.ClientRequestID)
	require.EqualError(t, err, "client-request-id = "+ids.ClientRequestID+" client-trace-id = "+ids.ClientTraceID+" failed")
}

func TestLegacySuccessfulCallsReuseTraceOnly(t *testing.T) {
	ctx := metadata.NewOutgoingContext(t.Context(), metadata.Pairs(
		clientTraceIDHeader, "trace", clientRequestIDHeader, "previous",
	))
	intercept := LegacyClientRequestIDInterceptor()
	var previous string
	invoke := func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
		md, _ := metadata.FromOutgoingContext(ctx)
		require.Equal(t, []string{"trace"}, md.Get(clientTraceIDHeader))
		require.Len(t, md.Get(clientRequestIDHeader), 1)
		current := md.Get(clientRequestIDHeader)[0]
		require.NoError(t, uuid.Validate(current))
		require.NotEqual(t, previous, current)
		previous = current
		return nil
	}
	for range 2 {
		require.NoError(t, intercept(ctx, "/service/Call", nil, nil, nil, invoke))
	}
	md, _ := metadata.FromOutgoingContext(ctx)
	require.Equal(t, []string{"previous"}, md.Get(clientRequestIDHeader))
}
