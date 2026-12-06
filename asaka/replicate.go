package asaka

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"go.laravel.com/web"
)

// This file holds Replicate (v0.27): a link to the create page filled from a
// row, and the save that remembers where the copy came from. The save is the
// ordinary create; nothing here writes a row.

// rowActions is RowActions, with the Replicate action at the end when the
// Resource has Replicate and did not place ReplicateAction itself.
func (res *Resource) rowActions() []Action {
	if res.Replicate == nil {
		return res.RowActions
	}
	for _, a := range res.RowActions {
		if a.replicate {
			return res.RowActions
		}
	}
	return append(slices.Clone(res.RowActions), ReplicateAction())
}

// replicateErrors lists the Resources that place ReplicateAction without Replicate.
func (p *Panel) replicateErrors() []error {
	var errs []error
	for _, res := range p.Resources {
		if res == nil || res.Replicate != nil {
			continue
		}
		for _, a := range res.RowActions {
			if a.replicate {
				errs = append(errs, fmt.Errorf("asaka: resource %q: RowActions has ReplicateAction but the Resource has no Replicate; set Replicate or remove the action", res.Slug))
				break
			}
		}
	}
	return errs
}

// hasOwnRowActions reports whether RowActions holds an action other than ReplicateAction.
func (res *Resource) hasOwnRowActions() bool {
	for _, a := range res.RowActions {
		if !a.replicate {
			return true
		}
	}
	return false
}

// canReplicate is whether the user of r may start a copy of a row that they
// may (canView) or may not read: the Resource has Replicate and they may create.
func (res *Resource) canReplicate(r *web.Request, canView bool) bool {
	return res.Replicate != nil && r != nil && canView && res.Policy.AllowsCreate(r)
}

// addReplicateURLs gives the Replicate action of a record its link, which
// needs the panel's prefix.
func (p *Panel) addReplicateURLs(res *Resource, meta map[string]any, record map[string]any) {
	actions, _ := meta["actions"].(map[string]map[string]any)
	for _, a := range res.rowActions() {
		if !a.replicate || actions[a.Name] == nil {
			continue
		}
		actions[a.Name]["url"] = fmt.Sprintf("%s/%s/create?replicate=%s", p.Prefix, res.Slug, url.QueryEscape(fmt.Sprint(record["id"])))
	}
}

// replicaSource reads the row that a copy starts from, as the page of that row
// would: under the tenant and the Scope, and what the record policy lets the
// user view and the ReplicateAction lets them copy. status is 0 when the row may be copied, else the answer to send.
func (p *Panel) replicaSource(r *web.Request, res *Resource, raw string) (key any, record map[string]any, status int, err error) {
	key, ok := res.routeKey(raw)
	if !ok {
		return nil, nil, http.StatusNotFound, nil
	}
	record, err = p.fetchRecordByID(r, res, key, res.SoftDeletes)
	if err != nil {
		return nil, nil, 0, err
	}
	if record == nil {
		return nil, nil, http.StatusNotFound, nil
	}
	if !res.Policy.AllowsViewRecord(r, record) {
		if deny, _ := record[policyDeny].(int); deny == http.StatusNotFound {
			return key, record, http.StatusNotFound, nil
		}
		return key, record, http.StatusForbidden, nil
	}
	// The button's Authorize and Visible bind the link and the save alike.
	shown := res.withoutPolicyColumns(record)
	for _, a := range res.rowActions() {
		if !a.replicate {
			continue
		}
		if (a.Visible != nil && !a.Visible(shown)) || (a.Authorize != nil && !a.Authorize(r, shown)) {
			return key, record, http.StatusForbidden, nil
		}
	}
	return key, record, 0, nil
}

// replicaValues are the values of record that the create form starts with: the
// fields that the user may see and edit, but not the key, the timestamps, the
// tenant column or what Replicate excludes. Mutate has the last word.
func (p *Panel) replicaValues(r *web.Request, res *Resource, record map[string]any) map[string]any {
	skip := map[string]bool{"id": true, "created_at": true, "updated_at": true, "deleted_at": true}
	if p.TenantColumn != "" {
		skip[p.TenantColumn] = true
	}
	for _, name := range res.Replicate.Exclude {
		skip[name] = true
	}
	res.stripPolicyColumns(record)
	if res.Hooks.BeforeFill != nil {
		record = res.Hooks.BeforeFill(r, record)
	}
	values := map[string]any{}
	for _, f := range res.EffectiveFields() {
		if skip[f.Name] || f.NotEditable || f.SkipSave || f.HiddenOn == "create" || f.Type == "password" {
			continue
		}
		if v, ok := record[f.Name]; ok {
			values[f.Name] = v
		}
	}
	if res.Replicate.Mutate != nil {
		res.Replicate.Mutate(r, values)
	}
	return values
}

// replicaOf is the source that a save of a copy names.
type replicaOf struct{ key any }

// relationsError is an error of Replicate.Relations, which fails the create.
type relationsError struct{ err error }

func (e *relationsError) Error() string { return e.err.Error() }
func (e *relationsError) Unwrap() error { return e.err }

// takeReplicaOf removes _replicate_of from the body of a create and, when it is
// there, reads the source again: a source that the user may not read refuses
// the save (403) before anything is created. A Resource without Replicate
// refuses it too (422).
func (p *Panel) takeReplicaOf(r *web.Request, res *Resource, payload map[string]any) (*replicaOf, *web.Response) {
	raw, sent := payload["_replicate_of"]
	delete(payload, "_replicate_of")
	if !sent || raw == nil {
		return nil, nil
	}
	if res.Replicate == nil {
		return nil, web.JSON(formErrors(p.tr(r).T("replicateRefused"))).WithStatus(http.StatusUnprocessableEntity)
	}
	var text string
	switch v := raw.(type) {
	case string:
		text = v
	case float64:
		text = strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return nil, web.Abort(http.StatusForbidden)
	}
	key, _, status, err := p.replicaSource(r, res, text)
	if err != nil {
		return nil, web.Fail(err)
	}
	if status != 0 {
		return nil, web.Abort(http.StatusForbidden)
	}
	return &replicaOf{key: key}, nil
}

// summary is the activity text of the copy.
func (o *replicaOf) summary(base string) string {
	if o == nil {
		return base
	}
	return fmt.Sprintf("%s (Replicated from #%v)", base, o.key)
}
