package ycsdk

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	endpointpb "github.com/yandex-cloud/go-genproto/yandex/cloud/endpoint"
	"github.com/yandex-cloud/go-sdk/v2/credentials"
	"github.com/yandex-cloud/go-sdk/v2/pkg/endpoints"
	sdkerrors "github.com/yandex-cloud/go-sdk/v2/pkg/errors"
	"github.com/yandex-cloud/go-sdk/v2/pkg/options"
)

type discoveryServer struct {
	endpointpb.UnimplementedApiEndpointServiceServer
	listErr error
}

func (s *discoveryServer) List(ctx context.Context, _ *endpointpb.ListApiEndpointsRequest) (*endpointpb.ListApiEndpointsResponse, error) {
	if _, ok := ctx.Deadline(); !ok {
		return nil, status.Error(codes.FailedPrecondition, "discovery requires a deadline")
	}
	if s.listErr != nil {
		return nil, s.listErr
	}
	return &endpointpb.ListApiEndpointsResponse{Endpoints: []*endpointpb.ApiEndpoint{
		{Id: "iam", Address: "iam.example.org:443"},
		{Id: "marketplace", Address: "marketplace.example.org:443"},
	}}, nil
}

func TestBuildDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name    string
		listErr error
	}{
		{name: "success"},
		{name: "RPC failure", listErr: status.Error(codes.Unavailable, "unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := grpc.NewServer()
			endpointpb.RegisterApiEndpointServiceServer(server, &discoveryServer{listErr: tc.listErr})
			ts := httptest.NewUnstartedServer(server)
			ts.EnableHTTP2 = true
			closed := make(chan struct{}, 1)
			ts.Config.ConnState = func(_ net.Conn, state http.ConnState) {
				if state == http.StateClosed {
					select {
					case closed <- struct{}{}:
					default:
					}
				}
			}
			ts.StartTLS()
			defer ts.Close()

			roots := x509.NewCertPool()
			roots.AddCert(ts.Certificate())
			sdk, err := Build(t.Context(),
				options.WithCredentials(credentials.NoAuthentication()),
				options.WithDiscoveryEndpoint(ts.Listener.Addr().String()),
				options.WithTLSConfig(&tls.Config{RootCAs: roots}),
			)
			if tc.listErr != nil {
				require.Error(t, err)
				require.Equal(t, status.Code(tc.listErr), status.Code(err))
			} else {
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, sdk.Shutdown(context.WithoutCancel(t.Context()))) })
				ep, err := sdk.GetEndpoint("yandex.cloud.marketplace.licensemanager.v1.LockService.Ensure")
				require.NoError(t, err)
				require.Equal(t, "marketplace.example.org:443", ep.Addr)
			}

			select {
			case <-closed:
			case <-time.After(5 * time.Second):
				t.Fatal("discovery connection is still open after Build")
			}
		})
	}
}

func TestEmptyDiscoveryEndpoint(t *testing.T) {
	opts := options.DefaultOptions()
	options.WithDiscoveryEndpoint("")(opts)
	require.Equal(t, options.DefaultOptions().DiscoveryEndpoint, opts.DiscoveryEndpoint)
}

type exchangeableForTest struct {
	credentials.ExchangeableCredentials
}

func TestTokenWithoutIAMEndpoint(t *testing.T) {
	resolver := endpoints.NewPrefixEndpointsResolver(endpoints.PrefixToEndpoint{
		"yandex.cloud.serverless.apigateway.websocket.v1": endpoints.NewEndpointParams("ws.test:443"),
	})
	sdk, err := Build(t.Context(), options.WithEndpointsResolver(resolver), options.WithCredentials(credentials.IAMToken("ready")))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sdk.Shutdown(context.WithoutCancel(t.Context()))) })

	token, err := sdk.CreateIAMToken(t.Context())
	require.NoError(t, err)
	require.Equal(t, "ready", token.GetIamToken())
	_, err = sdk.authenticator.CreateIAMTokenForServiceAccount(t.Context(), "test-sa")
	require.ErrorContains(t, err, "IAM endpoint")

	_, err = Build(t.Context(), options.WithEndpointsResolver(resolver), options.WithCredentials(exchangeableForTest{}))
	require.ErrorAs(t, err, new(*sdkerrors.EndpointNotFoundError))
}

func TestDiscoverEndpointsShared(t *testing.T) {
	server := grpc.NewServer()
	endpointpb.RegisterApiEndpointServiceServer(server, &discoveryServer{})
	ts := httptest.NewUnstartedServer(server)
	ts.EnableHTTP2 = true
	ts.StartTLS()
	roots := x509.NewCertPool()
	roots.AddCert(ts.Certificate())
	resolver, err := DiscoverEndpoints(t.Context(), ts.Listener.Addr().String(), &tls.Config{RootCAs: roots})
	ts.Close()
	require.NoError(t, err)

	var first *endpoints.Endpoint
	for _, value := range []string{"alpha", "beta"} {
		sdk, err := Build(t.Context(), options.WithEndpointsResolver(resolver), options.WithCredentials(credentials.IAMToken(value)))
		require.NoError(t, err)
		token, err := sdk.CreateIAMToken(t.Context())
		require.NoError(t, err)
		require.Equal(t, value, token.GetIamToken())
		ep, err := sdk.GetEndpoint("yandex.cloud.marketplace.licensemanager.v1.LockService.Ensure")
		require.NoError(t, err)
		if first == nil {
			first = ep
		} else {
			require.Same(t, first, ep)
		}
		require.NoError(t, sdk.Shutdown(t.Context()))
	}
}
