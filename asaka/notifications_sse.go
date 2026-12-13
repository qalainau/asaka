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

type notificationSubscription struct {
	panel     string
	recipient string
	broadcast bool
}

type notificationHub struct {
	mu          sync.RWMutex
	subscribers map[chan Notification]notificationSubscription
}

func newNotificationHub() *notificationHub {
	return &notificationHub{
		subscribers: make(map[chan Notification]notificationSubscription),
	}
}

var defaultNotificationHub = newNotificationHub()

func (h *notificationHub) subscribe(recipient string, broadcasts ...bool) (<-chan Notification, func()) {
	return h.subscribePanel("", recipient, broadcasts...)
}

func (h *notificationHub) subscribePanel(panel, recipient string, broadcasts ...bool) (<-chan Notification, func()) {
	ch := make(chan Notification, notificationSubscriberBuffer)

	h.mu.Lock()
	h.subscribers[ch] = notificationSubscription{panel: panel, recipient: recipient, broadcast: len(broadcasts) == 0 || broadcasts[0]}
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
	h.publishPanel("", recipient, n)
}

func (h *notificationHub) publishPanel(panel, recipient string, n Notification) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	for ch, sub := range h.subscribers {
		if panel != "" && sub.panel != "" && sub.panel != panel {
			continue
		}
		if (recipient == "" && sub.broadcast) || (recipient != "" && sub.recipient == recipient) {
			select {
			case ch <- n:
			default:
			}
		}
	}
}

// handleNotificationsStream streams the user's notifications. With
// ?watch=<resource>/<id> it also streams a "record-saved" event whenever that
// record is saved, so that an edit page needs no second connection (a browser
// keeps only a few connections open to one host over HTTP/1.1).
func (p *Panel) handleNotificationsStream(r *web.Request) *web.Response {
	recipient := p.notificationRecipient(r)
	watch := p.watchFromRequest(r)

	return web.Stream(func(w io.Writer) error {
		ch, unsubscribe := defaultNotificationHub.subscribePanel(p.idKey(), recipient, p.allowsBroadcastNotifications())
		defer unsubscribe()
		// A nil channel is never ready, so a stream that watches nothing skips this case.
		var saved <-chan recordEvent
		if watch != nil {
			var unwatch func()
			saved, unwatch = defaultRecordHub.subscribe(watch.resource, watch.key, watch.tenant, watch.scoped)
			defer unwatch()
		}
		collabCh, uncollab := p.collabStreamFromRequest(r)
		if uncollab != nil {
			defer uncollab()
		}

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
			case ev, ok := <-saved:
				if !ok {
					return nil
				}
				payload, err := json.Marshal(ev)
				if err != nil {
					continue
				}
				if _, err := fmt.Fprintf(w, "event: record-saved\ndata: %s\n\n", payload); err != nil {
					return err
				}
			case msg, ok := <-collabCh:
				if !ok {
					return nil
				}
				if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", msg.Event, msg.Data); err != nil {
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
