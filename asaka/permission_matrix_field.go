package asaka

import (
	"sort"

	"go.laravel.com/web"
)

// PermissionMatrixInput edits RBAC permissions without changing their JSON storage format.
func PermissionMatrixInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "permission_matrix", SpanFull: true}
}

func hasPermissionMatrix(fields []Field, nodes []SchemaNode) bool {
	for _, f := range fields {
		if f.Type == "permission_matrix" || hasPermissionMatrix(f.SubFields, nil) {
			return true
		}
	}
	for _, n := range nodes {
		if n.Field != nil && hasPermissionMatrix([]Field{*n.Field}, nil) || hasPermissionMatrix(nil, n.Children) {
			return true
		}
	}
	return false
}

func (p *Panel) permissionMatrixSchema(r *web.Request, s ResourceSchema) ResourceSchema {
	// Every resource page passes through here; only a matrix needs the rows.
	if !hasPermissionMatrix(s.Fields, s.FormSchema) {
		return s
	}
	resources := append([]*Resource(nil), p.Resources...)
	sort.SliceStable(resources, func(i, j int) bool { return resources[i].NavigationSort < resources[j].NavigationSort })
	options := make([]Option, 0, len(resources))
	t := p.tr(r)
	for _, res := range resources {
		options = append(options, Option{Value: res.Slug, Label: t.L(res.Label), Group: t.L(res.Group)})
	}
	if sp := p.systemPages; sp != nil {
		for _, row := range []struct {
			on          bool
			slug, label string
		}{{sp.Workflows, "system.workflows", "Workflows"}, {sp.FailedJobs, "system.jobs", "Failed jobs"}, {sp.Features, "system.features", "Feature flags"}} {
			if row.on {
				options = append(options, Option{Value: row.slug, Label: t.L(row.label), Group: t.L("System")})
			}
		}
	}
	if p.securityUpdates != nil {
		options = append(options, Option{Value: "system.security", Label: t.T("secTitle"), Group: t.L("System")})
	}
	var fields func([]Field) []Field
	fields = func(original []Field) []Field {
		out := append([]Field(nil), original...)
		for i := range out {
			if out[i].Type == "permission_matrix" {
				out[i].Options = options
			}
			out[i].SubFields = fields(out[i].SubFields)
		}
		return out
	}
	var nodes func([]SchemaNode) []SchemaNode
	nodes = func(original []SchemaNode) []SchemaNode {
		out := append([]SchemaNode(nil), original...)
		for i := range out {
			if out[i].Field != nil {
				f := fields([]Field{*out[i].Field})[0]
				out[i].Field = &f
			}
			out[i].Children = nodes(out[i].Children)
		}
		return out
	}
	var entries func([]InfolistNode) []InfolistNode
	entries = func(original []InfolistNode) []InfolistNode {
		out := append([]InfolistNode(nil), original...)
		for i := range out {
			if out[i].Entry != nil && out[i].Entry.Type == "permission_matrix" {
				entry := *out[i].Entry
				entry.Options = options
				out[i].Entry = &entry
			}
			out[i].Children = entries(out[i].Children)
		}
		return out
	}
	s.Fields = fields(s.Fields)
	s.FormSchema = nodes(s.FormSchema)
	s.InfolistSchema = entries(s.InfolistSchema)
	return s
}
