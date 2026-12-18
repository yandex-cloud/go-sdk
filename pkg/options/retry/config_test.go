package retry

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
)

func TestRetryOptionsAndReset(t *testing.T) {
	name := NewNameConfig("example.Service", "Get")
	for _, cfg := range []*RetryConfig{DefaultRetryConfig(), {}} {
		WithRetries(name, 7)(cfg)
		WithRetryableStatusCodes(name, codes.Aborted)(cfg)
		WithThrottlingMode(ThrottlingModePersistent)(cfg)
		require.Equal(t, 7, cfg.mc[name].RetryPolicy.MaxAttempts)
		require.Equal(t, []string{"ABORTED"}, cfg.mc[name].RetryPolicy.RetryableStatusCodes)
		require.NotNil(t, cfg.mc[DefaultNameConfig()])
		WithDefaultRetryConfig()(cfg)
		require.Equal(t, defaultRetryConfig(), cfg)
	}
}
