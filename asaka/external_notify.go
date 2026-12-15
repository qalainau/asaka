package asaka

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// ExternalMessage is a normalized notification payload delivered to external
// team chat adapters (Slack, Chatwork, LINE Messaging API).
type ExternalMessage struct {
	Title   string
	Body    string
	Tone    string            // info, success, warning, danger
	URL     string            // optional action/record link
	Channel string            // optional category: approval, business_doctor, notification
	Fields  map[string]string // optional structured key-value lines
}

// ExternalNotifier delivers an ExternalMessage to an external chat service.
type ExternalNotifier interface {
	Name() string
	Send(ctx context.Context, msg ExternalMessage) error
}

// WithExternalNotifiers registers one or more external chat notification
// adapters (Slack, Chatwork, LINE, or custom) on the Panel. Approval transitions
// and Business Doctor alerts automatically dispatch to registered adapters.
func (p *Panel) WithExternalNotifiers(notifiers ...ExternalNotifier) *Panel {
	for _, n := range notifiers {
		if n != nil {
			p.externalNotifiers = append(p.externalNotifiers, n)
		}
	}
	return p
}

// DispatchExternalNotification sends msg to all registered ExternalNotifiers.
// A failure in one adapter does not block delivery to the remaining adapters.
func (p *Panel) DispatchExternalNotification(ctx context.Context, msg ExternalMessage) error {
	if len(p.externalNotifiers) == 0 {
		return nil
	}
	var errs []error
	for _, n := range p.externalNotifiers {
		if err := n.Send(ctx, msg); err != nil {
			slog.WarnContext(ctx, "asaka: external notification failed", "adapter", n.Name(), "channel", msg.Channel, "error", err)
			errs = append(errs, fmt.Errorf("%s: %w", n.Name(), err))
		}
	}
	return errors.Join(errs...)
}

func defaultExternalHTTPClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second}
}

func sortedMessageFields(fields map[string]string) [][2]string {
	if len(fields) == 0 {
		return nil
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([][2]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, [2]string{k, fields[k]})
	}
	return out
}

// --- Slack Incoming Webhook ---

type SlackAdapter struct {
	WebhookURL string
	HTTPClient *http.Client
}

// SlackWebhook returns an ExternalNotifier posting to a Slack Incoming Webhook URL.
func SlackWebhook(webhookURL string) *SlackAdapter {
	return &SlackAdapter{WebhookURL: strings.TrimSpace(webhookURL)}
}

func (s *SlackAdapter) WithHTTPClient(c *http.Client) *SlackAdapter { s.HTTPClient = c; return s }
func (s *SlackAdapter) Name() string                                { return "slack" }

func (s *SlackAdapter) Send(ctx context.Context, msg ExternalMessage) error {
	if s.WebhookURL == "" {
		return errors.New("slack webhook URL is empty")
	}
	color := "#0284c7" // info / sky
	switch strings.ToLower(msg.Tone) {
	case "success":
		color = "#10b981"
	case "warning":
		color = "#f59e0b"
	case "danger":
		color = "#f43f5e"
	}
	var text strings.Builder
	if msg.Body != "" {
		text.WriteString(msg.Body)
	}
	for _, kv := range sortedMessageFields(msg.Fields) {
		if text.Len() > 0 {
			text.WriteString("\n")
		}
		fmt.Fprintf(&text, "*%s:* %s", kv[0], kv[1])
	}
	if msg.URL != "" {
		if text.Len() > 0 {
			text.WriteString("\n")
		}
		text.WriteString(msg.URL)
	}
	payload := map[string]any{
		"text": msg.Title,
		"attachments": []map[string]any{
			{
				"color": color,
				"title": msg.Title,
				"text":  text.String(),
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := s.HTTPClient
	if client == nil {
		client = defaultExternalHTTPClient()
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("slack returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

// --- Chatwork API v2 ---

type ChatworkAdapter struct {
	APIToken   string
	RoomID     string
	BaseURL    string // defaults to https://api.chatwork.com/v2
	HTTPClient *http.Client
}

// ChatworkNotifier returns an ExternalNotifier posting to a Chatwork room via API v2.
func ChatworkNotifier(apiToken, roomID string) *ChatworkAdapter {
	return &ChatworkAdapter{
		APIToken: strings.TrimSpace(apiToken),
		RoomID:   strings.TrimSpace(roomID),
		BaseURL:  "https://api.chatwork.com/v2",
	}
}

func (c *ChatworkAdapter) WithBaseURL(u string) *ChatworkAdapter {
	c.BaseURL = strings.TrimRight(u, "/")
	return c
}
func (c *ChatworkAdapter) WithHTTPClient(hc *http.Client) *ChatworkAdapter {
	c.HTTPClient = hc
	return c
}
func (c *ChatworkAdapter) Name() string { return "chatwork" }

func (c *ChatworkAdapter) Send(ctx context.Context, msg ExternalMessage) error {
	if c.APIToken == "" || c.RoomID == "" {
		return errors.New("chatwork apiToken and roomID are required")
	}
	base := c.BaseURL
	if base == "" {
		base = "https://api.chatwork.com/v2"
	}
	endpoint := fmt.Sprintf("%s/rooms/%s/messages", strings.TrimRight(base, "/"), url.PathEscape(c.RoomID))

	var body strings.Builder
	body.WriteString("[info]")
	if msg.Title != "" {
		fmt.Fprintf(&body, "[title]%s[/title]", msg.Title)
	}
	if msg.Body != "" {
		body.WriteString(msg.Body)
	}
	for _, kv := range sortedMessageFields(msg.Fields) {
		body.WriteString("\n")
		fmt.Fprintf(&body, "%s: %s", kv[0], kv[1])
	}
	if msg.URL != "" {
		body.WriteString("\n")
		body.WriteString(msg.URL)
	}
	body.WriteString("[/info]")

	form := url.Values{"body": {body.String()}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-ChatWorkToken", c.APIToken)
	client := c.HTTPClient
	if client == nil {
		client = defaultExternalHTTPClient()
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("chatwork returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

// --- LINE Messaging API (Push) ---

type LineAdapter struct {
	ChannelAccessToken string
	To                 string // userId, groupId, or roomId
	Endpoint           string // defaults to https://api.line.me/v2/bot/message/push
	HTTPClient         *http.Client
}

// LineMessagingNotifier returns an ExternalNotifier pushing text messages via
// the LINE Messaging API.
func LineMessagingNotifier(channelAccessToken, to string) *LineAdapter {
	return &LineAdapter{
		ChannelAccessToken: strings.TrimSpace(channelAccessToken),
		To:                 strings.TrimSpace(to),
		Endpoint:           "https://api.line.me/v2/bot/message/push",
	}
}

func (l *LineAdapter) WithEndpoint(u string) *LineAdapter {
	l.Endpoint = strings.TrimSpace(u)
	return l
}
func (l *LineAdapter) WithHTTPClient(hc *http.Client) *LineAdapter { l.HTTPClient = hc; return l }
func (l *LineAdapter) Name() string                                { return "line" }

func (l *LineAdapter) Send(ctx context.Context, msg ExternalMessage) error {
	if l.ChannelAccessToken == "" || l.To == "" {
		return errors.New("line channelAccessToken and target 'to' are required")
	}
	endpoint := l.Endpoint
	if endpoint == "" {
		endpoint = "https://api.line.me/v2/bot/message/push"
	}
	var text strings.Builder
	if msg.Title != "" {
		fmt.Fprintf(&text, "【%s】", msg.Title)
	}
	if msg.Body != "" {
		if text.Len() > 0 {
			text.WriteString("\n")
		}
		text.WriteString(msg.Body)
	}
	for _, kv := range sortedMessageFields(msg.Fields) {
		text.WriteString("\n")
		fmt.Fprintf(&text, "%s: %s", kv[0], kv[1])
	}
	if msg.URL != "" {
		text.WriteString("\n")
		text.WriteString(msg.URL)
	}
	payload := map[string]any{
		"to": l.To,
		"messages": []map[string]any{
			{
				"type": "text",
				"text": text.String(),
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+l.ChannelAccessToken)
	client := l.HTTPClient
	if client == nil {
		client = defaultExternalHTTPClient()
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("line returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}
