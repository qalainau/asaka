package asaka

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/workflow"
)

// resumer is what a ResumeAction keeps of its token type, so that Action needs
// no type parameter.
type resumer interface {
	// waiting reports whether an unfinished run waits for the record's token.
	waiting(ctx context.Context, record map[string]any) (bool, error)
	// resume gives the record's token its value.
	resume(ctx context.Context, record map[string]any) (workflow.Resumed, error)
}

type tokenResumer[T any] struct {
	token func(record map[string]any) workflow.Token[T]
	value T
}

func (t tokenResumer[T]) waiting(ctx context.Context, record map[string]any) (bool, error) {
	_, found, err := workflow.WaitingFor(ctx, t.token(record))
	return found, err
}

func (t tokenResumer[T]) resume(ctx context.Context, record map[string]any) (workflow.Resumed, error) {
	return workflow.Resume(ctx, t.token(record), t.value)
}

// ResumeAction is a row action that resumes a Laravel for Go workflow waiting
// in run.WaitFor: it gives the record's token the value. The token is built on
// the server from the record, never taken from the browser.
//
// The button shows on the View and Edit pages only while a run waits for the
// token, and never on the index. Press it only on a record the user may
// update (Policy.CanUpdateRecord, then Action.Authorize), and only one record
// at a time: Register panics when it is a header or bulk action.
func ResumeAction[T any](name, label string, token func(record map[string]any) workflow.Token[T], value T) Action {
	a := NewAction(name, label)
	a.OnRecordPage = true
	a.resume = tokenResumer[T]{token: token, value: value}
	return a
}

// RecordInt reads an integer column of a record, such as its id, for building
// a token. It returns 0 for a value that is not a whole number.
func RecordInt(rec map[string]any, col string) int64 {
	switch v := rec[col].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n
	case []byte:
		n, _ := strconv.ParseInt(strings.TrimSpace(string(v)), 10, 64)
		return n
	}
	return 0
}

// resumeNotFound reports that no unfinished run owned the token any more: the
// record was decided between the check and the press.
func resumeNotFound(r workflow.Resumed) bool { return r == workflow.ResumeNotFound }

// resumeActionError reports a ResumeAction that is a header or bulk action: a
// decision is made on one record that the user has seen.
func (res *Resource) resumeActionError() error {
	for _, set := range []struct {
		where   string
		actions []Action
	}{{"HeaderActions", res.HeaderActions}, {"BulkActions", res.BulkActions}} {
		for _, a := range set.actions {
			if a.resume != nil {
				return fmt.Errorf("asaka: resource %q: the ResumeAction %q cannot be in %s; resume one record at a time with RowActions", res.Slug, a.Name, set.where)
			}
		}
	}
	return nil
}

// checkResumeActions is resumeActionError for Register, which panics.
func (res *Resource) checkResumeActions() {
	if err := res.resumeActionError(); err != nil {
		panic(err.Error())
	}
}

func (res *Resource) hasResumeAction() bool {
	for _, a := range res.RowActions {
		if a.resume != nil {
			return true
		}
	}
	return false
}
