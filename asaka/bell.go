package asaka

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/notification"
)

// BellChannelName is the name of the notification channel that asaka.Package
// registers. A queued job records it, so it never changes.
const BellChannelName = "asaka"

// BellNotifiable is what an application's notifiable (a *models.User, say)
// implements to receive Bell messages in Asaka's bell.
type BellNotifiable interface {
	// AsakaRecipient returns the value the panel's NotificationRecipient gives
	// for this user. An empty string skips the bell for this notifiable: in
	// Asaka an empty recipient means everyone, so it is never sent.
	AsakaRecipient() string
}

// Bell is a message for the notification bell of the user a notification goes
// to. Put it in notification.Messages.Channels; the notifiable implements
// BellNotifiable, and asaka.Package registers the channel:
//
//	Channels: []any{asaka.Bell{Title: "Invoice paid", Tone: "success", URL: "/admin/invoices/1"}}
//
// It is stored the same way as Notify(...).SendToDatabase, so it shows in the
// bell on the next visit, and as a live toast only when it is sent in the
// process that serves the panel (not from a queue worker).
type Bell struct {
	// Title is required, at most 200 characters.
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	// Tone is success, warning, danger or info. Empty means info.
	Tone string `json:"tone,omitempty"`
	// Icon is at most 64 characters.
	Icon string `json:"icon,omitempty"`
	// URL becomes one action of the notification. It is empty, a path that
	// starts with a single "/", or an http(s):// address.
	URL string `json:"url,omitempty"`
	// Label is the text of that action. Empty means "Open".
	Label string `json:"label,omitempty"`
}

// Validate refuses a message that the bell cannot show safely or the table
// cannot hold. The notification calls it as it builds the message, before
// anything is sent.
func (b Bell) Validate() error {
	for name, v := range map[string]string{"Title": b.Title, "Body": b.Body, "Tone": b.Tone, "Icon": b.Icon, "URL": b.URL, "Label": b.Label} {
		if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			return fmt.Errorf("asaka: Bell %s must be valid UTF-8 with no NUL character", name)
		}
	}
	if n := utf8.RuneCountInString(b.Title); strings.TrimSpace(b.Title) == "" || n > 200 {
		return errors.New("asaka: a Bell needs a Title of 1 to 200 characters that is not blank")
	}
	if len(b.Body) > 65535 {
		return errors.New("asaka: a Bell Body holds at most 65535 bytes")
	}
	switch b.Tone {
	case "", "success", "warning", "danger", "info":
	default:
		return fmt.Errorf("asaka: Bell Tone %q is not success, warning, danger or info", b.Tone)
	}
	if utf8.RuneCountInString(b.Icon) > 64 {
		return errors.New("asaka: a Bell Icon holds at most 64 characters")
	}
	if utf8.RuneCountInString(b.Label) > 100 {
		return errors.New("asaka: a Bell Label holds at most 100 characters")
	}
	if !bellURLAllowed(b.URL) {
		return fmt.Errorf("asaka: Bell URL %q must be empty, a path that starts with a single / (at most 2048 bytes, no . or .. segment), or an http(s):// address without a user name", b.URL)
	}
	return nil
}

// bellURLAllowed keeps javascript:, data: and the like out of the link that
// the bell renders as an <a href>. Whitespace and control characters are
// refused because browsers drop them from a URL ("/\t/evil" reads as "//evil");
// user names (https://trusted@evil) and . or .. segments hide where a link goes.
func bellURLAllowed(u string) bool {
	if u == "" {
		return true
	}
	if len(u) > 2048 || strings.ContainsFunc(u, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == '\\' }) {
		return false
	}
	relative := strings.HasPrefix(u, "/")
	if relative && strings.HasPrefix(u, "//") {
		return false
	}
	if !relative {
		lower := strings.ToLower(u)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
			return false
		}
	}
	parsed, err := url.Parse(u)
	if err != nil || parsed.User != nil || (!relative && parsed.Host == "") {
		return false
	}
	return !slices.ContainsFunc(strings.Split(parsed.Path, "/"), func(seg string) bool { return seg == "." || seg == ".." })
}

// notification is the Notify(...) builder that this message stands for.
func (b Bell) notification() *Notification {
	n := Notify(b.Title).WithBody(b.Body).WithIcon(b.Icon)
	if b.Tone != "" {
		n.Tone = b.Tone
	}
	if b.URL != "" {
		label := b.Label
		if label == "" {
			label = "Open"
		}
		n.WithAction(label, b.URL)
	}
	return n
}

// bellChannel is the channel that sends a Bell to the recipient that its
// notifiable names.
var bellChannel = notification.NewChannel(BellChannelName, BellNotifiable.AsakaRecipient, sendBell)

// bellRecipientMax is the width of the recipient_id column (MySQL VARCHAR(191)).
const bellRecipientMax = 191

// bellPermanentError is an error that retrying cannot fix, so the queue stops.
type bellPermanentError struct{ msg string }

func (e bellPermanentError) Error() string { return e.msg }
func (bellPermanentError) Permanent() bool { return true }

func sendBell(ctx context.Context, recipient string, b Bell) error {
	if recipient == "" {
		return nil // the framework skips it already; "" would be a broadcast here
	}
	if utf8.RuneCountInString(recipient) > bellRecipientMax {
		return bellPermanentError{fmt.Sprintf("asaka: AsakaRecipient is longer than %d characters, the width of asaka_notifications.recipient_id", bellRecipientMax)}
	}
	return b.notification().SendToDatabase(ctx, recipient)
}
