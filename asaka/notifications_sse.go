package asaka

import (
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"

	"go.laravel.com/web"
)

const (
	notificationSubscriberBuffer = 16
	notificationPingInterval     = 25 * time.Second
)

type notificationHub struct {
	mu          sync.RWMutex
	subscribers map[chan Notification]string
}

func newNotificationHub() *notificationHub {
	return &notificationHub{
		subscribers: make(map[chan Notification]string),
	}
}

var defaultNotificationHub = newNotificationHub()

func (h *notificationHub) subscribe(recipient string) (<-chan Notification, func()) {
	ch := make(chan Notification, notificationSubscriberBuffer)

	h.mu.Lock()
	h.subscribers[ch] = recipient
	h.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subscribers, ch)
			close(ch)
			h.mu.Unlock()
		})
	}

	return ch, unsubscribe
}

func (h *notificationHub) publish(recipient string, n Notification) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	for ch, subRecipient := range h.subscribers {
		if recipient == "" || subRecipient == "" || subRecipient == recipient {
			select {
			case ch <- n:
			default:
			}
		}
	}
}

func (p *Panel) handleNotificationsStream(r *web.Request) *web.Response {
	recipient := p.notificationRecipient(r)

	return web.Stream(func(w io.Writer) error {
		ch, unsubscribe := defaultNotificationHub.subscribe(recipient)
		defer unsubscribe()

		if _, err := io.WriteString(w, ": connected\n\n"); err != nil {
			return err
		}

		ticker := time.NewTicker(notificationPingInterval)
		defer ticker.Stop()

		ctx := r.Context()
		for {
			select {
			case <-ctx.Done():
				return nil
			case n, ok := <-ch:
				if !ok {
					return nil
				}
				payload, err := json.Marshal(n)
				if err != nil {
					continue
				}
				if _, err := fmt.Fprintf(w, "event: notification\ndata: %s\n\n", payload); err != nil {
					return err
				}
			case <-ticker.C:
				if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
					return err
				}
			}
		}
	}).
		WithHeader("Content-Type", "text/event-stream").
		WithHeader("Cache-Control", "no-cache").
		WithHeader("Connection", "keep-alive").
		WithHeader("X-Accel-Buffering", "no")
}
