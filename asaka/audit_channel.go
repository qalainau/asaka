package asaka

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"go.laravel.com/web"
)

// AuditChannel constants identify how a record mutation entered Asaka.
const (
	AuditChannelUI        = "ui"
	AuditChannelAPI       = "api"
	AuditChannelMCP       = "mcp"
	AuditChannelCSVImport = "csv_import"
	AuditChannelJob       = "job"
	AuditChannelApproval  = "approval"
)

// AuditMeta captures actor and ingress-channel provenance for activity_logs and RecordHistory.
type AuditMeta struct {
	Channel      string `json:"channel"`
	SourceDetail string `json:"source_detail,omitempty"`
	RequestID    string `json:"request_id,omitempty"`
	ActorID      string `json:"actor_id,omitempty"`
	ActorName    string `json:"actor_name,omitempty"`
}

type auditMetaKey struct{}

// WithAuditMeta attaches channel/actor provenance to ctx for automatic recording in activity_logs.
func WithAuditMeta(ctx context.Context, meta AuditMeta) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, auditMetaKey{}, meta)
}

// AuditMetaFrom returns the AuditMeta stored on ctx, if any.
func AuditMetaFrom(ctx context.Context) (AuditMeta, bool) {
	if ctx == nil {
		return AuditMeta{}, false
	}
	m, ok := ctx.Value(auditMetaKey{}).(AuditMeta)
	return m, ok
}

func (p *Panel) resolveAuditMeta(ctx context.Context) AuditMeta {
	meta, hasExplicit := AuditMetaFrom(ctx)
	if !hasExplicit {
		meta = AuditMeta{Channel: AuditChannelUI}
	}
	if r, ok := ctx.(*web.Request); ok && r != nil {
		if meta.Channel == "" {
			if isAPI(r) {
				meta.Channel = AuditChannelAPI
			} else {
				meta.Channel = AuditChannelUI
			}
		} else if !hasExplicit && isAPI(r) {
			meta.Channel = AuditChannelAPI
		}
		if meta.RequestID == "" {
			if rid := strings.TrimSpace(r.Header.Get("X-Request-ID")); rid != "" {
				meta.RequestID = rid
			} else {
				meta.RequestID = newAuditRequestID()
			}
		}
		if meta.ActorID == "" || meta.ActorName == "" {
			if user := p.CurrentUser(r); user != nil {
				if meta.ActorID == "" {
					meta.ActorID = strconv.FormatInt(user.ID, 10)
				}
				if meta.ActorName == "" {
					meta.ActorName = user.Name
				}
			}
		}
	}
	if meta.Channel == "" {
		meta.Channel = AuditChannelUI
	}
	return meta
}

func newAuditRequestID() string {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return "req_" + hex.EncodeToString(buf[:])
}

func validAuditChannel(ch string) bool {
	switch ch {
	case AuditChannelUI, AuditChannelAPI, AuditChannelMCP, AuditChannelCSVImport, AuditChannelJob, AuditChannelApproval:
		return true
	default:
		return false
	}
}

func changesWithMetaJSON(changes []fieldChange, meta AuditMeta) string {
	out := make(map[string]any, len(changes)+1)
	for _, c := range changes {
		out[c.Column] = map[string]any{"old": c.Old, "new": c.New}
	}
	if meta.Channel != "" && (meta.Channel != AuditChannelUI || meta.SourceDetail != "" || meta.RequestID != "" || meta.ActorID != "" || meta.ActorName != "") {
		out["_meta"] = meta
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func extractAuditMetaFromChanges(raw string) AuditMeta {
	var parsed struct {
		Meta *AuditMeta `json:"_meta"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err == nil && parsed.Meta != nil {
		return *parsed.Meta
	}
	return AuditMeta{Channel: AuditChannelUI}
}
