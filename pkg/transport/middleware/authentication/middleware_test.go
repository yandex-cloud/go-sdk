package authentication

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/yandex-cloud/go-sdk/v2/pkg/authentication"
)

type blockedAuthenticator struct {
	authentication.Authenticator
	calls   atomic.Int32
	release chan struct{}
}

func (a *blockedAuthenticator) CreateIAMToken(ctx context.Context) (authentication.IamToken, error) {
	a.calls.Add(1)
	select {
	case <-a.release:
		return authentication.NewIamToken("shared", time.Now().Add(time.Minute)), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestSharedRefreshCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		auth := &blockedAuthenticator{release: make(chan struct{})}
		m := NewIAMTokenMiddleware(auth)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		first := make(chan error, 1)
		go func() {
			_, err := m.GetIAMToken(ctx, true)
			first <- err
		}()
		synctest.Wait()
		second := make(chan string, 1)
		go func() {
			token, _ := m.GetIAMToken(t.Context(), true)
			second <- token
		}()
		synctest.Wait()
		require.Equal(t, int32(1), auth.calls.Load())
		cancel()
		require.Equal(t, codes.Canceled, status.Code(<-first))
		close(auth.release)
		require.Equal(t, "shared", <-second)
		token, err := m.GetIAMToken(t.Context(), true)
		require.NoError(t, err)
		require.Equal(t, "shared", token)
		require.Equal(t, int32(1), auth.calls.Load())
	})
}

func TestSharedRefreshBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		auth := &blockedAuthenticator{release: make(chan struct{})}
		m := NewIAMTokenMiddleware(auth)
		start := time.Now()
		_, err := m.GetIAMToken(t.Context(), true)
		require.Error(t, err)
		require.Equal(t, 30*time.Second, time.Since(start))
	})
}

func TestFlightKeysSeparateSubjects(t *testing.T) {
	first := serviceAccount{id: "a"}
	require.Equal(t, first.flightKey(), (serviceAccount{id: "a"}).flightKey())
	require.NotEqual(t, first.flightKey(), (serviceAccount{id: "b"}).flightKey())
	require.NotEqual(t, first.flightKey(), userAccount{}.flightKey())
}

type delegationAuth struct {
	calls []string
}

func (a *delegationAuth) CreateIAMToken(context.Context) (authentication.IamToken, error) {
	return authentication.NewIamToken("original", time.Now().Add(time.Hour)), nil
}

func (a *delegationAuth) CreateIAMTokenForServiceAccount(_ context.Context, id string) (authentication.IamToken, error) {
	a.calls = append(a.calls, id)
	return authentication.NewIamToken("for-"+id, time.Now().Add(time.Hour)), nil
}

func TestDelegation(t *testing.T) {
	a := new(delegationAuth)
	m := NewIAMTokenMiddleware(a)
	type ctxKey struct{}
	ctx := context.WithValue(t.Context(), ctxKey{}, "dynamic")
	fixed := WithAuthAsServiceAccount("static")
	dynamic := WithAuthAsServiceAccounts(func(ctx context.Context) (string, error) { return ctx.Value(ctxKey{}).(string), nil })
	const rpc = "/yandex.cloud.compute.v1.ImageService/Get"
	check := func(method, want string, opts ...grpc.CallOption) {
		t.Helper()
		got, err := m.contextWithAuthMetadata(ctx, method, opts)
		require.NoError(t, err)
		md, _ := metadata.FromOutgoingContext(got)
		require.Equal(t, []string{"Bearer " + want}, md.Get("authorization"))
	}
	check(rpc, "original")
	check(rpc, "for-static", fixed)
	check(rpc, "for-dynamic", fixed, dynamic)
	check(rpc, "for-static", fixed)
	check("/yandex.cloud.iam.v1.IamTokenService/CreateForServiceAccount", "original", fixed)
	check("/yandex.cloud.priv.iam.v1.IamTokenService/CreateForServiceAccount", "original", fixed)
	require.Equal(t, []string{"static", "dynamic"}, a.calls)
	want := errors.New("no delegation metadata")
	_, err := m.GetIAMToken(ctx, false, WithAuthAsServiceAccounts(func(context.Context) (string, error) { return "", want }))
	require.ErrorIs(t, err, want)
	for _, opt := range []grpc.CallOption{WithAuthAsServiceAccount(""), WithAuthAsServiceAccounts(nil)} {
		_, err = m.GetIAMToken(ctx, false, opt)
		require.Error(t, err)
	}
}
