package asaka_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/db"
	"go.laravel.com/notification"
	"go.laravel.com/notificationtest"
)

// bellUser is the application's notifiable: its id is the panel's
// NotificationRecipient (the X-User header in these tests).
type bellUser struct{ ID string }

func (u *bellUser) AsakaRecipient() string { return u.ID }

// invoicePaid is an application notification that sends to the bell only.
type invoicePaid struct{ Bell asaka.Bell }

func (n invoicePaid) Messages(context.Context, *bellUser) (notification.Messages, error) {
	return notification.Messages{Channels: []any{n.Bell}}, nil
}

// bellSetup serves the panel on the database queue with asaka_notifications
// made by the package's migration, as an application that ran migrate has it.
func bellSetup(t *testing.T) *qcEnv {
	t.Helper()
	e := qcSetupWorker(t)
	if err := asaka.PackageMigrations()[0].Run(e.ctx); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *qcEnv) bellRows(t *testing.T, where string) int {
	t.Helper()
	var n int
	if err := db.From(e.ctx).QueryRowContext(e.ctx, `SELECT COUNT(*) FROM asaka_notifications WHERE `+where).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// 1
func TestBellChannelSendsToTheRecipientsBellOnly(t *testing.T) {
	e := bellSetup(t)
	bell := asaka.Bell{Title: "Invoice paid", Body: "#12", Tone: "success", Icon: "receipt", URL: "/admin/invoices/12", Label: "View"}
	if err := notification.Send(e.ctx, invoicePaid{bell}, &bellUser{"7"}); err != nil {
		t.Fatal(err)
	}
	if n := e.bellRows(t, `recipient_id = '7' AND title = 'Invoice paid'`); n != 1 {
		t.Fatalf("%d rows for user 7, want 1", n)
	}

	e.as("7", "").GetJSON("/admin/notifications").
		AssertJSONCount("notifications", 1).
		AssertJSONPath("notifications.0.title", "Invoice paid").
		AssertJSONPath("notifications.0.body", "#12").
		AssertJSONPath("notifications.0.tone", "success").
		AssertJSONPath("notifications.0.icon", "receipt").
		AssertJSONPath("notifications.0.actions.0.label", "View").
		AssertJSONPath("notifications.0.actions.0.url", "/admin/invoices/12")
	e.as("8", "").GetJSON("/admin/notifications").AssertJSONCount("notifications", 0)
}

// The label defaults to "Open", and no URL means no action.
func TestBellChannelDefaultsTheLabelAndTone(t *testing.T) {
	e := bellSetup(t)
	if err := notification.Send(e.ctx, invoicePaid{asaka.Bell{Title: "A", URL: "https://example.com/x"}}, &bellUser{"7"}); err != nil {
		t.Fatal(err)
	}
	if err := notification.Send(e.ctx, invoicePaid{asaka.Bell{Title: "B"}}, &bellUser{"7"}); err != nil {
		t.Fatal(err)
	}
	e.as("7", "").GetJSON("/admin/notifications").
		AssertJSONPath("notifications.1.tone", "info").
		AssertJSONPath("notifications.1.actions.0.label", "Open").
		AssertJSONPath("notifications.1.actions.0.url", "https://example.com/x").
		AssertJSONPath("notifications.0.tone", "info").
		AssertJSONMissingPath("notifications.0.actions")
}

// 2: an empty recipient means everyone in Asaka, so the channel must skip it.
func TestBellChannelSkipsANotifiableWithoutARecipient(t *testing.T) {
	e := bellSetup(t)
	if err := notification.Send(e.ctx, invoicePaid{asaka.Bell{Title: "Secret"}}, &bellUser{""}, &bellUser{"7"}); err != nil {
		t.Fatal(err)
	}
	if n := e.bellRows(t, `title = 'Secret'`); n != 1 {
		t.Fatalf("%d rows, want 1 (only user 7)", n)
	}
	if n := e.bellRows(t, `recipient_id = ''`); n != 0 {
		t.Fatalf("%d broadcast rows, want 0", n)
	}
	e.as("8", "").GetJSON("/admin/notifications").AssertJSONCount("notifications", 0)
}

// 3
func TestBellValidateRefusesWhatTheBellCannotShowSafely(t *testing.T) {
	long := strings.Repeat("あ", 201)
	bad := map[string]asaka.Bell{
		"empty title":       {},
		"long title":        {Title: long},
		"unknown tone":      {Title: "x", Tone: "purple"},
		"javascript url":    {Title: "x", URL: "javascript:alert(1)"},
		"mixed case js":     {Title: "x", URL: "JavaScript:alert(1)"},
		"leading space js":  {Title: "x", URL: " javascript:alert(1)"},
		"protocol relative": {Title: "x", URL: "//evil.example"},
		"backslash":         {Title: "x", URL: "/\\evil.example"},
		"tab inside":        {Title: "x", URL: "/\t/evil.example"},
		"newline inside":    {Title: "x", URL: "/\n/evil.example"},
		"data url":          {Title: "x", URL: "data:text/html,x"},
		"ftp url":           {Title: "x", URL: "ftp://example.com/x"},
		"no host":           {Title: "x", URL: "https://"},
		"bare path":         {Title: "x", URL: "admin/x"},
		"long icon":         {Title: "x", Icon: strings.Repeat("i", 65)},
		"blank title":       {Title: " \u3000\t"},
		"long body":         {Title: "x", Body: strings.Repeat("a", 65536)},
		"long label":        {Title: "x", Label: strings.Repeat("l", 101)},
		"NUL in title":      {Title: "a\x00b"},
		"NUL in body":       {Title: "x", Body: "a\x00b"},
		"bad utf8 body":     {Title: "x", Body: "a\xffb"},
		"bad utf8 label":    {Title: "x", Label: "\xff"},
		"long url":          {Title: "x", URL: "/" + strings.Repeat("a", 2048)},
		"userinfo":          {Title: "x", URL: "https://user@example.com/"},
		"userinfo password": {Title: "x", URL: "https://user:pw@example.com/"},
		"dot segment":       {Title: "x", URL: "/a/./b"},
		"dotdot segment":    {Title: "x", URL: "/a/../b"},
		"trailing dotdot":   {Title: "x", URL: "/a/.."},
		"encoded dotdot":    {Title: "x", URL: "/a/%2e%2E/b"},
		"absolute dotdot":   {Title: "x", URL: "https://example.com/a/../b"},
	}
	for name, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("%s: Validate accepted %+v", name, b)
		}
	}
	good := []asaka.Bell{
		{Title: strings.Repeat("あ", 200)},
		{Title: "x", Tone: "danger", URL: "/admin/x?a=1#b"},
		{Title: "x", Tone: "warning", URL: "http://example.com"},
		{Title: "x", Tone: "info", URL: "HTTPS://example.com/a"},
		{Title: "x", Tone: "success", URL: "/"},
		{Title: "x", Body: strings.Repeat("a", 65535), Label: strings.Repeat("l", 100), URL: "/" + strings.Repeat("a", 2047)},
		{Title: "x", URL: "/a..b/..c/d.e"},
	}
	for _, b := range good {
		if err := b.Validate(); err != nil {
			t.Errorf("Validate refused %+v: %v", b, err)
		}
	}

	// A refused message fails in the code that sends it, and nothing is stored.
	e := bellSetup(t)
	err := notification.Send(e.ctx, invoicePaid{asaka.Bell{Title: "x", URL: "javascript:alert(1)"}}, &bellUser{"7"})
	if err == nil || !strings.Contains(err.Error(), "asaka") {
		t.Fatalf("Send returned %v, want the validation error of the asaka message", err)
	}
	if n := e.bellRows(t, `1 = 1`); n != 0 {
		t.Fatalf("%d rows after a refused message, want 0", n)
	}
}

// 4: the worker's ctx is enough to write the row.
func TestBellChannelWorksFromTheDatabaseQueue(t *testing.T) {
	e := bellSetup(t)
	if err := notification.Queue(e.ctx, invoicePaid{asaka.Bell{Title: "Queued bell", URL: "/admin/x"}}, &bellUser{"7"}, &bellUser{""}); err != nil {
		t.Fatal(err)
	}
	if n := e.bellRows(t, `title = 'Queued bell'`); n != 0 {
		t.Fatalf("%d rows before the worker ran, want 0", n)
	}
	e.client.Command("queue:work --stop-when-empty").AssertSuccessful()
	if n := e.bellRows(t, `recipient_id = '7' AND title = 'Queued bell'`); n != 1 {
		t.Fatalf("%d rows for user 7 after the worker, want 1", n)
	}
	if n := e.bellRows(t, `recipient_id = ''`); n != 0 {
		t.Fatalf("%d broadcast rows, want 0", n)
	}
	if n := e.failedJobs(t); n != 0 {
		t.Fatalf("%d failed jobs, want 0", n)
	}
}

// 5
func TestBellMessagesCanBeAssertedWithNotificationtest(t *testing.T) {
	e := bellSetup(t)
	sent := notificationtest.New(e.client)
	user := &bellUser{"7"}
	if err := notification.Send(e.ctx, invoicePaid{asaka.Bell{Title: "Hi", Tone: "info"}}, user); err != nil {
		t.Fatal(err)
	}
	sent.AssertSentTo(user, func(s notificationtest.Sent[invoicePaid]) bool {
		bell, ok := s.Message[asaka.Bell]()
		return ok && bell.Title == "Hi"
	})
	if n := e.bellRows(t, `1 = 1`); n != 0 {
		t.Fatalf("%d rows from a faked send, want 0", n)
	}
	// The fake validates too.
	if err := notification.Send(e.ctx, invoicePaid{asaka.Bell{}}, user); err == nil {
		t.Fatal("the fake accepted an empty title")
	}
}

// H: a bell message reaches the live toast of its user only. A subscriber with
// no recipient (a panel without NotificationRecipient) is not "everyone".
func TestBellLiveToastReachesOnlyItsRecipient(t *testing.T) {
	e := bellSetup(t)
	seven, unsub7 := asaka.SubscribeNotifications("7")
	defer unsub7()
	eight, unsub8 := asaka.SubscribeNotifications("8")
	defer unsub8()
	none, unsubNone := asaka.SubscribeNotifications("")
	defer unsubNone()

	if err := notification.Send(e.ctx, invoicePaid{asaka.Bell{Title: "For seven"}}, &bellUser{"7"}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-seven:
		if got.Title != "For seven" {
			t.Fatalf("user 7 got %+v", got)
		}
	default:
		t.Fatal("user 7 did not receive the toast")
	}
	for name, ch := range map[string]<-chan asaka.Notification{"user 8": eight, "no recipient": none} {
		select {
		case got := <-ch:
			t.Fatalf("%s received %+v", name, got)
		default:
		}
	}
}

// L1: the toast waits for the commit; a rollback leaves no row and no toast.
func TestBellIsPublishedAfterTheCommitOnly(t *testing.T) {
	e := bellSetup(t)
	seven, unsub := asaka.SubscribeNotifications("7")
	defer unsub()
	got := func() bool {
		select {
		case <-seven:
			return true
		default:
			return false
		}
	}

	errRollback := errors.New("rollback")
	err := db.Transaction(e.ctx, func(ctx context.Context) error {
		if err := notification.Send(ctx, invoicePaid{asaka.Bell{Title: "Rolled back"}}, &bellUser{"7"}); err != nil {
			return err
		}
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		t.Fatalf("Transaction returned %v", err)
	}
	if got() {
		t.Fatal("a rolled-back bell message was published")
	}
	if n := e.bellRows(t, `title = 'Rolled back'`); n != 0 {
		t.Fatalf("%d rows after the rollback, want 0", n)
	}

	err = db.Transaction(e.ctx, func(ctx context.Context) error {
		if err := notification.Send(ctx, invoicePaid{asaka.Bell{Title: "Committed"}}, &bellUser{"7"}); err != nil {
			return err
		}
		if got() {
			t.Error("published before the commit")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got() {
		t.Fatal("a committed bell message was not published")
	}
	if n := e.bellRows(t, `title = 'Committed'`); n != 1 {
		t.Fatalf("%d rows after the commit, want 1", n)
	}
}

// M: DDL commits the transaction on MySQL, so inside one the table is not made.
func TestBellInATransactionDoesNotCreateTheTable(t *testing.T) {
	e := qcSetupWorker(t) // no asaka_notifications yet
	err := db.Transaction(e.ctx, func(ctx context.Context) error {
		return notification.Send(ctx, invoicePaid{asaka.Bell{Title: "x"}}, &bellUser{"7"})
	})
	if err == nil || !strings.Contains(err.Error(), "migrate") {
		t.Fatalf("Send returned %v, want an error that tells to run migrate", err)
	}
	// Outside a transaction the table is still made on first use, as before.
	if err := notification.Send(e.ctx, invoicePaid{asaka.Bell{Title: "x"}}, &bellUser{"7"}); err != nil {
		t.Fatal(err)
	}
	if n := e.bellRows(t, `recipient_id = '7'`); n != 1 {
		t.Fatalf("%d rows, want 1", n)
	}
}

// L2: a recipient that the column cannot hold fails for good, not on every retry.
func TestBellRecipientTooLongIsAPermanentError(t *testing.T) {
	e := bellSetup(t)
	err := notification.Send(e.ctx, invoicePaid{asaka.Bell{Title: "x"}}, &bellUser{strings.Repeat("u", 192)})
	var permanent interface{ Permanent() bool }
	if !errors.As(err, &permanent) || !permanent.Permanent() {
		t.Fatalf("Send returned %v, want a permanent error", err)
	}
	if n := e.bellRows(t, `1 = 1`); n != 0 {
		t.Fatalf("%d rows, want 0", n)
	}
	if err := notification.Send(e.ctx, invoicePaid{asaka.Bell{Title: "x"}}, &bellUser{strings.Repeat("あ", 191)}); err != nil {
		t.Fatalf("191 characters refused: %v", err)
	}
}

// M for the older path: Notify(...).SendToDatabase in a transaction does not run DDL either.
func TestSendToDatabaseInATransactionDoesNotCreateTheTable(t *testing.T) {
	e := qcSetupWorker(t) // no asaka_notifications yet
	err := db.Transaction(e.ctx, func(ctx context.Context) error {
		return asaka.Notify("x").SendToDatabase(ctx, "7")
	})
	if err == nil || !strings.Contains(err.Error(), "migrate") {
		t.Fatalf("SendToDatabase returned %v, want an error that tells to run migrate", err)
	}
	if err := asaka.Notify("x").SendToDatabase(e.ctx, "7"); err != nil {
		t.Fatal(err)
	}
	if n := e.bellRows(t, `recipient_id = '7'`); n != 1 {
		t.Fatalf("%d rows, want 1", n)
	}
}
