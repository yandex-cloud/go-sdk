package grpc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/yandex-cloud/go-sdk/v2/pkg/endpoints"
	sdkerrors "github.com/yandex-cloud/go-sdk/v2/pkg/errors"
)

func TestRegisterConcurrentDials(t *testing.T) {
	pool := NewConnPool(nil)
	t.Cleanup(func() { require.NoError(t, pool.Shutdown(context.Background())) })
	ep := &endpoints.Endpoint{Addr: "localhost:0"}
	newConn := func() *grpc.ClientConn {
		conn, err := grpc.NewClient(ep.Addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
		require.NoError(t, err)
		return conn
	}

	// Simulate two successful dials that both missed the initial cache lookup.
	first, second := newConn(), newConn()
	conn, err := pool.registerConn(ep, first)
	require.NoError(t, err)
	require.Same(t, first, conn)
	conn, err = pool.registerConn(ep, second)
	require.NoError(t, err)
	require.Same(t, first, conn)
	require.Equal(t, connectivity.Shutdown, second.GetState())
	require.NotEqual(t, connectivity.Shutdown, first.GetState())

	require.NoError(t, pool.Shutdown(t.Context()))
	require.Equal(t, connectivity.Shutdown, first.GetState())
	late := newConn()
	conn, err = pool.registerConn(ep, late)
	require.ErrorIs(t, err, sdkerrors.ErrConnContextClosed)
	require.Nil(t, conn)
	require.Equal(t, connectivity.Shutdown, late.GetState())
}
