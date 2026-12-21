package api_test

import (
	"testing"

	"github.com/aristorinjuang/lesstruct/modules/assistant/api"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHubPublishSubscribe(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, hub *api.Hub)
	}{
		{
			name: "success - subscriber receives only its conversation events",
			run: func(t *testing.T, hub *api.Hub) {
				mine, unsubscribeMine := hub.Subscribe(5)
				defer unsubscribeMine()
				theirs, unsubscribeTheirs := hub.Subscribe(6)
				defer unsubscribeTheirs()

				hub.Publish(assistantdomain.Event{Seq: 1, ConversationID: 5, Type: assistantdomain.EventMessageUpdated})

				select {
				case event := <-mine:
					assert.Equal(t, int64(1), event.Seq)
					assert.Equal(t, int64(5), event.ConversationID)
				default:
					t.Fatal("subscriber did not receive its event")
				}
				select {
				case event := <-theirs:
					t.Fatalf("subscriber received another conversation's event: %+v", event)
				default:
				}
			},
		},
		{
			name: "success - unsubscribed listener receives nothing further",
			run: func(t *testing.T, hub *api.Hub) {
				ch, unsubscribe := hub.Subscribe(5)
				unsubscribe()

				hub.Publish(assistantdomain.Event{Seq: 1, ConversationID: 5, Type: assistantdomain.EventMessageUpdated})

				select {
				case event := <-ch:
					t.Fatalf("unsubscribed listener received an event: %+v", event)
				default:
				}
			},
		},
		{
			name: "success - publish never blocks on a full subscriber buffer",
			run: func(t *testing.T, hub *api.Hub) {
				ch, unsubscribe := hub.Subscribe(5)
				defer unsubscribe()

				for seq := int64(1); seq <= 500; seq++ {
					hub.Publish(assistantdomain.Event{Seq: seq, ConversationID: 5, Type: assistantdomain.EventMessageDelta})
				}

				select {
				case event := <-ch:
					assert.Equal(t, int64(1), event.Seq)
				default:
					t.Fatal("buffered events were lost")
				}
				require.NotPanics(t, func() {
					hub.Publish(assistantdomain.Event{Seq: 501, ConversationID: 99, Type: assistantdomain.EventHello})
				})
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t, api.NewHub())
		})
	}
}
