package asaka

import (
	"testing"
	"time"
)

func TestNotificationHubSubscribeAndPublish(t *testing.T) {
	hub := newNotificationHub()
	ch, unsubscribe := hub.subscribe("user-1")
	defer unsubscribe()

	want := Notification{
		ID:    42,
		Title: "Order Paid",
		Body:  "Order #42 has been paid.",
		Tone:  "success",
	}

	hub.publish("user-1", want)

	select {
	case got := <-ch:
		if got.ID != want.ID || got.Title != want.Title || got.Body != want.Body || got.Tone != want.Tone {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for notification")
	}
}

func TestNotificationHubRecipientFiltering(t *testing.T) {
	hub := newNotificationHub()
	ch1, unsub1 := hub.subscribe("user-1")
	defer unsub1()
	ch2, unsub2 := hub.subscribe("user-2")
	defer unsub2()

	hub.publish("user-1", Notification{Title: "Only User 1"})

	select {
	case got := <-ch1:
		if got.Title != "Only User 1" {
			t.Fatalf("user-1 got %q, want %q", got.Title, "Only User 1")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for user-1 notification")
	}

	select {
	case unexpected := <-ch2:
		t.Fatalf("user-2 unexpectedly received %+v", unexpected)
	default:
	}
}

func TestNotificationHubBroadcast(t *testing.T) {
	hub := newNotificationHub()
	chUser1, unsub1 := hub.subscribe("user-1")
	defer unsub1()
	chUser2, unsub2 := hub.subscribe("user-2")
	defer unsub2()
	chAll, unsubAll := hub.subscribe("")
	defer unsubAll()

	// Broadcast (recipient == "") reaches all subscribers.
	hub.publish("", Notification{Title: "System Maintenance"})

	for name, ch := range map[string]<-chan Notification{
		"user-1": chUser1,
		"user-2": chUser2,
		"all":    chAll,
	} {
		select {
		case got := <-ch:
			if got.Title != "System Maintenance" {
				t.Fatalf("%s got %q, want %q", name, got.Title, "System Maintenance")
			}
		case <-time.After(time.Second):
			t.Fatalf("%s timed out waiting for broadcast", name)
		}
	}

	// A wildcard subscriber ("": a panel with no NotificationRecipient) gets
	// broadcasts only, like the list API; it never sees a targeted notification.
	hub.publish("user-1", Notification{Title: "Targeted"})

	select {
	case got := <-chAll:
		t.Fatalf("wildcard subscriber received the targeted notification %+v", got)
	default:
	}

	// Drain user-1 and ensure user-2 did not receive it.
	<-chUser1
	select {
	case unexpected := <-chUser2:
		t.Fatalf("user-2 unexpectedly received %+v", unexpected)
	default:
	}
}

func TestNotificationHubUnsubscribe(t *testing.T) {
	hub := newNotificationHub()
	ch, unsubscribe := hub.subscribe("user-1")

	unsubscribe()
	// Calling unsubscribe a second time must be a safe no-op.
	unsubscribe()

	if _, ok := <-ch; ok {
		t.Fatal("expected channel to be closed after unsubscribe")
	}

	// Publishing after unsubscribe must not panic or block.
	hub.publish("user-1", Notification{Title: "After Unsubscribe"})
}

func TestNotificationHubNonBlockingSlowConsumer(t *testing.T) {
	hub := newNotificationHub()
	slowCh, unsubSlow := hub.subscribe("user-1")
	defer unsubSlow()
	fastCh, unsubFast := hub.subscribe("user-1")
	defer unsubFast()

	total := notificationSubscriberBuffer + 10
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < total; i++ {
			hub.publish("user-1", Notification{ID: int64(i + 1), Title: "Burst"})
		}
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publish blocked on slow consumer")
	}

	if got := len(slowCh); got != notificationSubscriberBuffer {
		t.Fatalf("slow consumer buffered %d items, want %d", got, notificationSubscriberBuffer)
	}
	if got := len(fastCh); got != notificationSubscriberBuffer {
		t.Fatalf("fast consumer buffered %d items, want %d", got, notificationSubscriberBuffer)
	}
}

func TestNotificationHubAccountBroadcastOptIn(t *testing.T) {
	hub := newNotificationHub()
	private, cancelPrivate := hub.subscribe("7", false)
	defer cancelPrivate()
	optedIn, cancelOptedIn := hub.subscribe("7", true)
	defer cancelOptedIn()
	hub.publish("", Notification{Title: "Broadcast"})
	select {
	case n := <-private:
		t.Fatalf("private account received broadcast: %+v", n)
	default:
	}
	select {
	case <-optedIn:
	default:
		t.Fatal("opt-in missed broadcast")
	}
	hub.publish("8", Notification{Title: "Other"})
	select {
	case n := <-private:
		t.Fatalf("private account received other user's notification: %+v", n)
	default:
	}
	hub.publish("7", Notification{Title: "Own"})
	select {
	case n := <-private:
		if n.Title != "Own" {
			t.Fatal(n)
		}
	default:
		t.Fatal("private account missed own notification")
	}
}
