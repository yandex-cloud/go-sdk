package grpcdebug

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	triggers "github.com/yandex-cloud/go-genproto/yandex/cloud/serverless/triggers/v2"
)

func TestUnaryClientInterceptor_MasksTriggerBotTokens(t *testing.T) {
	t.Parallel()

	source := &triggers.Source{Source: &triggers.Source_VkMessenger{
		VkMessenger: &triggers.VkMessenger{BotToken: "synthetic-community-token", Events: []string{"message_new"}},
	}}
	for name, request := range map[string]proto.Message{
		"Create": &triggers.CreateTriggerRequest{Source: source},
		"Update": &triggers.UpdateTriggerRequest{Source: source},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			logger, logs := newObserverLogger(zapcore.DebugLevel)
			original := proto.Clone(request)
			err := UnaryClientInterceptor(logger)(context.Background(), "/svc/"+name,
				request, &triggers.Trigger{}, nil,
				func(_ context.Context, _ string, req, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
					message, ok := req.(proto.Message)
					require.True(t, ok)
					assert.True(t, proto.Equal(original, message), "logging must preserve the outgoing token")
					return nil
				})
			require.NoError(t, err)
			entries := logs.AllUntimed()
			require.Len(t, entries, 2)
			logged := envelopeFor(t, entries[0].Context, "request")
			assert.NotContains(t, logged, "synthetic-community-token")
			assert.Contains(t, logged, `"bot_token":"`+hiddenPlaceholder+`"`)
			assert.Contains(t, logged, `"message_new"`)
			assert.True(t, proto.Equal(original, request), "logging must not mutate the request")
		})
	}
}
