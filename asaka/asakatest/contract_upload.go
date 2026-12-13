package asakatest

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"reflect"
)

type contractUploadFile struct{ Name, MIME, Base64 string }

func contractFieldAvailable(f contractField, state map[string]any) bool {
	if f.NotEditable || !f.Editable {
		return false
	}
	for _, c := range f.VisibleWhen {
		if c != nil && !c.Matches(state) {
			return false
		}
	}
	return f.DisabledWhen == nil || !f.DisabledWhen.Matches(state)
}

func contractRelations(t ContractTB, role string, route contractRoute, request contractRequest, sample map[string]any) {
	path, method := contractSubmit(route)
	for _, f := range route.Form.Fields {
		if f.Type != "belongs_to" || f.Sample == nil || !contractFieldAvailable(f, sample) {
			continue
		}
		payload := map[string]any{}
		for k, v := range sample {
			payload[k] = v
		}
		payload[f.Name] = 2147483000
		response := request(method, path, payload, false)
		if response.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s route %s field %s: nonexistent relation expected 422, got HTTP %d %s; request %s %s payload=%v", role, route.Name, f.Name, response.Code, response.Body.String(), method, path, payload)
		}
	}
}

func contractUploads(t ContractTB, role string, route contractRoute, send func(*http.Request) *httptest.ResponseRecorder) {
	state := contractSamples(route.Form)
	for i := range route.Form.Fields {
		f := &route.Form.Fields[i]
		if f.Type != "file_upload" || !contractFieldAvailable(*f, state) {
			continue
		}
		gap := f.UploadGap
		if gap == "" && f.UploadEndpoint == "" {
			gap = "upload_endpoint_unavailable"
		}
		if gap == "" && f.UploadFile == nil {
			gap = "file_upload_no_sample"
		}
		if gap != "" {
			t.Logf("%s route %s field %s: coverage gap: %s", role, route.Name, f.Name, gap)
			if gap == "file_upload_no_sample" && f.MaxSizeKB > 0 {
				sizeGap := "upload_max_size_no_sample"
				if f.MaxSizeKB > 1024 {
					sizeGap = "upload_max_size_too_large_to_probe"
				}
				t.Logf("%s route %s field %s: coverage gap: %s", role, route.Name, f.Name, sizeGap)
			}
			continue
		}
		url := contractUpload(t, role, route.Name, *f, f.UploadFile, f.MaxSizeKB, send, false)
		if url == "" {
			continue
		}
		f.Sample = url
		if f.Multiple {
			f.Sample = []string{url}
		}
	}
}

func contractUpload(t ContractTB, role, route string, f contractField, file *contractUploadFile, maxKB int, send func(*http.Request) *httptest.ResponseRecorder, optional bool) string {
	data, err := base64.StdEncoding.DecodeString(file.Base64)
	if err != nil {
		t.Errorf("%s route %s field %s: invalid upload sample: %v", role, route, f.Name, err)
		return ""
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, file.Name))
	header.Set("Content-Type", file.MIME)
	part, err := writer.CreatePart(header)
	if err == nil {
		_, err = part.Write(data)
	}
	if err == nil && maxKB > 0 {
		err = writer.WriteField("max_size_kb", fmt.Sprint(maxKB))
	}
	if err == nil {
		err = writer.Close()
	}
	if err != nil {
		t.Errorf("%s route %s field %s: encode upload: %v", role, route, f.Name, err)
		return ""
	}
	req := httptest.NewRequest(http.MethodPost, f.UploadEndpoint, &body)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", writer.FormDataContentType())
	response := send(req)
	var result struct{ URL, Path string }
	if optional && response.Code == http.StatusUnprocessableEntity {
		return ""
	}
	if response.Code < 200 || response.Code >= 300 || json.Unmarshal(response.Body.Bytes(), &result) != nil || (result.URL == "" && result.Path == "") {
		t.Errorf("%s route %s field %s: upload expected 2xx with URL/path, got HTTP %d %s", role, route, f.Name, response.Code, response.Body.String())
		return ""
	}
	url := result.URL
	if url == "" {
		url = result.Path
	}
	t.Logf("%s route %s field %s: uploaded %s (caller may clean up)", role, route, f.Name, url)

	return url
}

func contractUploadProbes(t ContractTB, role string, route contractRoute, request contractRequest, send func(*http.Request) *httptest.ResponseRecorder) {
	contractNestedUploads(t, role, route, request, send)
	sample := contractSamples(route.Form)
	path, method := contractSubmit(route)
	for _, f := range route.Form.Fields {
		if f.Type != "file_upload" || !contractFieldAvailable(f, sample) || f.UploadGap != "" || f.UploadEndpoint == "" || f.UploadFile == nil {
			continue
		}
		probes := []struct {
			name    string
			file    *contractUploadFile
			gap     string
			enabled bool
		}{
			{"accept", f.UploadRejectFile, "upload_accept_no_outside_sample", f.Accept != ""},
			{"max_size", f.UploadOversizeFile, "upload_max_size_no_sample", f.MaxSizeKB > 0 && f.MaxSizeKB <= 1024},
		}
		if f.MaxSizeKB > 1024 {
			t.Logf("%s route %s field %s: coverage gap: upload_max_size_too_large_to_probe", role, route.Name, f.Name)
		}
		for _, probe := range probes {
			if !probe.enabled {
				continue
			}
			if probe.file == nil {
				t.Logf("%s route %s field %s: coverage gap: %s", role, route.Name, f.Name, probe.gap)
				continue
			}
			url := contractUpload(t, role, route.Name, f, probe.file, 20480, send, probe.name == "accept")
			if url == "" {
				if probe.name == "accept" {
					t.Logf("%s route %s field %s: coverage gap: upload_accept_no_outside_sample", role, route.Name, f.Name)
				}
				continue
			}
			payload := map[string]any{}
			for name, value := range sample {
				payload[name] = value
			}
			payload[f.Name] = url
			if f.Multiple {
				payload[f.Name] = []string{url}
			}
			response := request(method, path, payload, false)
			if response.Code != http.StatusUnprocessableEntity {
				t.Errorf("%s route %s field %s: upload %s expected 422, got HTTP %d %s", role, route.Name, f.Name, probe.name, response.Code, response.Body.String())
			}
		}
	}
}

func contractReactiveRequests(t ContractTB, role string, route contractRoute, request contractRequest) {
	if route.Form == nil {
		return
	}
	known := map[string]bool{}
	for _, f := range route.Form.Fields {
		known[f.Name] = true
	}
	for _, f := range route.Form.Fields {
		if f.SearchEndpoint != "" && f.SearchSample != nil {
			response := request(http.MethodGet, f.SearchEndpoint+"?q="+url.QueryEscape(f.SearchSample.Query), nil, false)
			var result struct{ Options []struct{ Value string } }
			found := false
			if response.Code == 200 && json.Unmarshal(response.Body.Bytes(), &result) == nil {
				for _, option := range result.Options {
					if option.Value == f.SearchSample.Value {
						found = true
					}
				}
			}
			if !found {
				t.Errorf("%s route %s field %s: search endpoint did not return sample %s: HTTP %d %s", role, route.Name, f.Name, f.SearchSample.Value, response.Code, response.Body.String())
			}
		}
	}
	if route.Form.LiveEndpoint == "" {
		return
	}
	check := func(changed string, state map[string]any) (map[string]json.RawMessage, bool) {
		response := request(http.MethodPost, route.Form.LiveEndpoint, map[string]any{"changed_field": changed, "state": state}, false)
		var result map[string]json.RawMessage
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result == nil {
			t.Errorf("%s route %s field %s: live endpoint expected 200 JSON, got HTTP %d %s", role, route.Name, changed, response.Code, response.Body.String())
			return nil, false
		}
		return result, true
	}
	resolved := false
	for _, f := range route.Form.Fields {
		if f.OptionsFrom == "resolver" && len(f.Options) > 0 {
			resolved = true
		}
	}
	if resolved {
		if result, ok := check("", route.Form.Initial); ok {
			var options map[string][]struct{ Value string }
			valid := json.Unmarshal(result["options"], &options) == nil && options != nil
			for _, f := range route.Form.Fields {
				if f.OptionsFrom != "resolver" || len(f.Options) == 0 {
					continue
				}
				values := []string{}
				for _, option := range options[f.Name] {
					values = append(values, option.Value)
				}
				if !valid || !reflect.DeepEqual(values, f.Options) {
					t.Errorf("%s route %s field %s: live options differ: got %v, want %v", role, route.Name, f.Name, values, f.Options)
				}
			}
		}
	}
	for _, f := range route.Form.Fields {
		if !f.LiveUpdate || f.Sample == nil {
			continue
		}
		state := map[string]any{}
		for k, v := range route.Form.Initial {
			state[k] = v
		}
		state[f.Name] = f.Sample
		if result, ok := check(f.Name, state); ok {
			var updates map[string]any
			if json.Unmarshal(result["updates"], &updates) != nil || updates == nil {
				t.Errorf("%s route %s field %s: live response needs an updates object", role, route.Name, f.Name)
				continue
			}
			for name := range updates {
				if !known[name] {
					t.Errorf("%s route %s field %s: sets a field the form does not have: %s", role, route.Name, f.Name, name)
				}
			}
		}
	}
}

func contractNestedUploads(t ContractTB, role string, route contractRoute, request contractRequest, send func(*http.Request) *httptest.ResponseRecorder) {
	path, method := contractSubmit(route)
	sample := contractSamples(route.Form)
	for _, parent := range route.Form.Fields {
		available := parent
		available.Editable = true
		if !contractFieldAvailable(available, sample) {
			continue
		}
		for _, child := range parent.Children {
			if child.UploadEndpoint == "" || child.UploadFile == nil {
				t.Logf("%s route %s field %s.%s: coverage gap: file_upload_no_sample", role, route.Name, parent.Name, child.Name)
				continue
			}
			for _, reject := range []bool{true, false} {
				file := child.UploadFile
				if reject {
					file = child.UploadRejectFile
				}
				if file == nil {
					if reject && child.Accept != "" {
						t.Logf("%s route %s field %s.%s: coverage gap: upload_accept_no_outside_sample", role, route.Name, parent.Name, child.Name)
					}
					continue
				}
				url := contractUpload(t, role, route.Name, child, file, 20480, send, reject)
				if url == "" {
					continue
				}
				row := map[string]any{}
				for k, v := range child.RowSample {
					row[k] = v
				}
				row[child.Name] = url
				if child.Multiple {
					row[child.Name] = []string{url}
				}
				var item any = row
				if child.BlockType != "" {
					item = map[string]any{"type": child.BlockType, "data": row}
				}
				payload := map[string]any{}
				for k, v := range sample {
					payload[k] = v
				}
				payload[parent.Name] = []any{item}
				response := request(method, path, payload, false)
				if reject {
					if response.Code != 422 {
						t.Errorf("%s route %s field %s.%s: nested upload accept expected 422, got HTTP %d", role, route.Name, parent.Name, child.Name, response.Code)
					}
				} else {
					contractWriteResult(t, role, route.Name, parent.Name+"."+child.Name, payload, response)
				}
			}
		}
	}
}
