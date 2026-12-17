package asaka

import (
	"encoding/json"
	"net/http"
	"path"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// liveValidation deliberately skips save hooks, numbering, sync callbacks and
// model events: application callbacks may have side effects. Final submits still
// run the ordinary save pipeline.
func (p *Panel) liveValidation(r *web.Request, res *Resource, edit bool) *web.Response {
	if (!edit && !res.Policy.AllowsCreate(r)) || (edit && !res.Policy.AllowsUpdate(r)) {
		return web.Abort(403)
	}
	var key any
	if edit {
		if res.Model != nil {
			var ok bool
			key, ok = res.Model.parseKey(r.PathValue("id"))
			if !ok {
				return web.Abort(404)
			}
		} else {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil {
				return web.Abort(404)
			}
			key = id
		}
		existing, err := p.fetchRecordByID(r, res, key, res.SoftDeletes)
		if err != nil {
			return web.Fail(err)
		}
		if existing == nil {
			return web.Abort(404)
		}
		if !res.Policy.AllowsUpdateRecord(r, existing) {
			return web.Abort(403)
		}
	}
	if res.DisableLiveValidation {
		return liveValidationResponse(r, nil)
	}
	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	takeSaveMeta(payload)
	op := "create"
	if edit {
		op = "edit"
		if resp := p.refuseNotEditable(r, res, key, payload); resp != nil {
			return filterLiveFailure(r, resp)
		}
	} else if resp := refuseNotEditableCreate(p.tr(r), res, payload); resp != nil {
		return filterLiveFailure(r, resp)
	}
	if len(res.FormSchema) > 0 && schemaHasReactiveRules(res.FormSchema) {
		var existing map[string]any
		if edit {
			existing, err = p.fetchRecordByID(r, res, key, res.SoftDeletes)
			if err != nil {
				return web.Fail(err)
			}
		}
		resolved, lockErr := ResolveSchemaLocks(res.FormSchema, payload, existing, res.hiddenFields, op)
		if lockErr != nil {
			return filterLiveFailure(r, lockErr.Response())
		}
		payload = resolved.SanitizedPayload
	}
	if edit {
		if resp := p.checkPeriodLockForRecord(r, res, key, nil, payload, "update"); resp != nil {
			return filterLiveFailure(r, resp)
		}
	} else if resp := p.checkPeriodLockForCreate(r, res, payload); resp != nil {
		return filterLiveFailure(r, resp)
	}
	// Flatten the resolved schema on a copy so file requirements can be removed
	// without mutating the resource shared by concurrent requests.
	check := *res
	check.Fields = append([]Field(nil), res.EffectiveFields()...)
	if len(res.FormSchema) > 0 {
		check.Fields = schemaValidationFields(res.FormSchema, payload)
	}
	check.FormSchema = nil
	check.Fields = liveValidationFields(check.Fields)
	for i := range check.Fields {
		if res.Numbering != nil && check.Fields[i].Name == res.Numbering.Field {
			check.Fields[i].Required = false
		}
	}
	check.HasManySyncs = append([]HasManySync(nil), res.HasManySyncs...)
	for i := range check.HasManySyncs {
		check.HasManySyncs[i].Fields = liveValidationFields(res.HasManySyncs[i].effectiveFields(&check))
	}

	cols, _, vals, errs := extractFieldValuesIn(p.tr(r), &check, payload, op)
	_, syncErrs, err := p.prepareHasManySyncs(r, &check, payload, op)
	if err != nil {
		return web.Fail(err)
	}
	for k, v := range syncErrs {
		errs[k] = v
	}
	unique, err := p.checkUniqueFields(r, db.From(r), &check, cols, vals, key)
	if err != nil {
		return web.Fail(err)
	}
	for k, v := range unique {
		errs[k] = v
	}
	return liveValidationResponse(r, errs)
}

func liveValidationResponse(r *web.Request, errs map[string]string) *web.Response {
	filtered := map[string]string{}
	only := r.Header.Values("Precognition-Validate-Only")
	for key, value := range errs {
		if len(only) == 0 {
			filtered[key] = value
			continue
		}
		for _, header := range only {
			for _, pattern := range strings.Split(header, ",") {
				patternParts := strings.Split(strings.TrimSpace(pattern), ".")
				keyParts := strings.Split(key, ".")
				matched := len(patternParts) == len(keyParts)
				if matched {
					for i, part := range patternParts {
						ok, _ := path.Match(part, keyParts[i])
						if !ok {
							matched = false
							break
						}
					}
				}
				if matched {
					filtered[key] = value
				}
			}
		}
	}
	if len(filtered) > 0 {
		return web.JSON(map[string]any{"errors": filtered}).WithStatus(http.StatusUnprocessableEntity)
	}
	resp := web.JSON(nil).WithStatus(http.StatusNoContent)
	resp.Header.Set("Precognition-Success", "true")
	return resp
}

func liveValidationFields(fields []Field) []Field {
	out := append([]Field(nil), fields...)
	for i := range out {
		if out[i].Type == "file_upload" {
			out[i].Required = false
			out[i].SkipSave = true
		}
		out[i].SubFields = liveValidationFields(out[i].SubFields)
	}
	return out
}

func filterLiveFailure(r *web.Request, resp *web.Response) *web.Response {
	if resp.Status != 422 {
		return resp
	}
	var body struct {
		Errors map[string]string `json:"errors"`
	}
	if json.Unmarshal(resp.Body, &body) != nil || body.Errors == nil {
		return resp
	}
	return liveValidationResponse(r, body.Errors)
}
