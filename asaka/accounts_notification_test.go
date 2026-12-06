package asaka_test

import (
	"fmt"
	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/queuetest"
	"go.laravel.com/web"
	"testing"
)

func TestAccountNotificationIsolation(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			c, _, u := acSetup(t, legacy, nil)
			for recipient, title := range map[string]string{"": "Broadcast", fmt.Sprint(u.ID): "Own", "999": "Other"} {
				if err := asaka.Notify(title).SendToDatabase(c.Context(), recipient); err != nil {
					t.Fatal(err)
				}
			}
			c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
			c.GetJSON("/accounts/notifications").AssertOK().AssertJSONCount("notifications", 1).AssertJSONPath("notifications.0.title", "Own").AssertJSONPath("unread_count", 1)
			c.PostJSON("/accounts/notifications/read-all", nil).AssertOK()
			var unread int
			if err := db.From(c.Context()).QueryRowContext(c.Context(), `SELECT COUNT(*) FROM asaka_notifications WHERE recipient_id IN ('', '999') AND read_at IS NULL`).Scan(&unread); err != nil {
				t.Fatal(err)
			}
			if unread != 2 {
				t.Fatalf("changed another recipient's notifications: unread=%d", unread)
			}
		})
	}
}

func TestAccountBroadcastNotificationsOptIn(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			c, _, u := acSetup(t, legacy, func(p *asaka.Panel) { p.WithBroadcastNotifications() })
			for recipient, title := range map[string]string{"": "Broadcast", fmt.Sprint(u.ID): "Own", "999": "Other"} {
				if err := asaka.Notify(title).SendToDatabase(c.Context(), recipient); err != nil {
					t.Fatal(err)
				}
			}
			c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
			c.GetJSON("/accounts/notifications").AssertOK().AssertJSONCount("notifications", 2).AssertJSONPath("unread_count", 2)
		})
	}
}

func TestAccountNotificationRecipientOverride(t *testing.T) {
	c, _, u := acSetup(t, false, func(p *asaka.Panel) {
		p.WithNotificationRecipient(func(*web.Request) string { return "custom-user" })
	})
	for recipient, title := range map[string]string{"": "Broadcast", fmt.Sprint(u.ID): "ID", "custom-user": "Custom"} {
		if err := asaka.Notify(title).SendToDatabase(c.Context(), recipient); err != nil {
			t.Fatal(err)
		}
	}
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
	c.GetJSON("/accounts/notifications").AssertJSONCount("notifications", 1).AssertJSONPath("notifications.0.title", "Custom")
}

func TestAccountCSVNotificationsKeepRecipientAcrossQueue(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			c, _, u := acSetup(t, legacy, func(p *asaka.Panel) {
				p.WithQueuedCSV().Register(&asaka.Resource{
					Slug: "items", Table: "notice_items", Label: "Items",
					Fields:  []asaka.Field{asaka.TextInput("name", "Name")},
					Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
				})
			}, func(o *laravel.Options) {
				o.Configure = func(cfg *config.Config, _ *config.Env) {
					cfg.Filesystems.Disks["local"] = config.LocalDisk{Root: t.TempDir()}
				}
			})
			if _, err := db.From(c.Context()).ExecContext(c.Context(), `CREATE TABLE notice_items (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, created_at DATETIME, updated_at DATETIME)`); err != nil {
				t.Fatal(err)
			}
			queued := queuetest.New(c)
			c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
			c.PostJSON("/accounts/items/import-async", map[string]any{"csv": "Name\nTest\n"}).AssertAccepted()
			imports := queued.Pushed[asaka.ImportCSV]()
			if len(imports) != 1 {
				t.Fatalf("imports=%d", len(imports))
			}
			job := imports[0].Job
			if job.Recipient != fmt.Sprint(u.ID) {
				t.Fatalf("import recipient=%q", job.Recipient)
			}
			c.Attempt(job).AssertSucceeded()
			c.PostJSON("/accounts/items/export-async", nil).AssertAccepted()
			exports := queued.Pushed[asaka.ExportCSV]()
			if len(exports) != 1 {
				t.Fatalf("exports=%d", len(exports))
			}
			export := exports[0].Job
			if export.Recipient != fmt.Sprint(u.ID) {
				t.Fatalf("export recipient=%q", export.Recipient)
			}
			c.Attempt(export).AssertSucceeded()
			// A job that fails before loading its resource still notifies its original user.
			job.Path = "invalid"
			if err := job.Handle(c.Context()); err == nil {
				t.Fatal("invalid job succeeded")
			}
			c.GetJSON("/accounts/notifications").AssertOK().AssertJSONCount("notifications", 3).AssertJSONPath("unread_count", 3)
			var wrong int
			if err := db.From(c.Context()).QueryRowContext(c.Context(), `SELECT COUNT(*) FROM asaka_notifications WHERE recipient_id <> ?`, fmt.Sprint(u.ID)).Scan(&wrong); err != nil {
				t.Fatal(err)
			}
			if wrong != 0 {
				t.Fatalf("%d messages have another recipient", wrong)
			}
		})
	}
}

func TestAccountNotificationDeleteCannotDeleteBroadcast(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		for _, broadcast := range []bool{false, true} {
			for _, recipient := range []string{"", "1"} {
				t.Run(fmt.Sprintf("legacy=%v/broadcast=%v/recipient=%q", legacy, broadcast, recipient), func(t *testing.T) {
					c, _, u := acSetup(t, legacy, func(p *asaka.Panel) {
						p.WithNotificationRecipient(func(*web.Request) string { return recipient })
						if broadcast {
							p.WithBroadcastNotifications()
						}
					})
					c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
					for _, target := range []string{"", "1", "999"} {
						if err := asaka.Notify("Test").SendToDatabase(c.Context(), target); err != nil {
							t.Fatal(err)
						}
					}
					for id := 1; id <= 3; id++ {
						c.Delete(fmt.Sprintf("/accounts/notifications/%d", id)).AssertOK()
					}
					var remaining int
					if err := db.From(c.Context()).QueryRowContext(c.Context(), `SELECT COUNT(*) FROM asaka_notifications`).Scan(&remaining); err != nil {
						t.Fatal(err)
					}
					want := 3
					if recipient != "" {
						want = 2
					}
					if remaining != want {
						t.Fatalf("remaining=%d, want %d (broadcast and other user's rows retained)", remaining, want)
					}
				})
			}
		}
	}
}
