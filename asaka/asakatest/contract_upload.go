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
			continue
		}
		if f.Accept != "" {
			t.Logf("%s route %s field %s: coverage gap: upload_accept_not_enforced: route has no field binding", role, route.Name, f.Name)
		}
		if f.MaxSizeKB > 0 {
			t.Logf("%s route %s field %s: coverage gap: upload_max_size_not_enforced: max_size_kb is supplied by the client", role, route.Name, f.Name)
		}
		data, err := base64.StdEncoding.DecodeString(f.UploadFile.Base64)
		if err != nil {
			t.Errorf("%s route %s field %s: invalid upload sample: %v", role, route.Name, f.Name, err)
			continue
		}
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, f.UploadFile.Name))
		header.Set("Content-Type", f.UploadFile.MIME)
		part, err := writer.CreatePart(header)
		if err == nil {
			_, err = part.Write(data)
		}
		if err == nil && f.MaxSizeKB > 0 {
			err = writer.WriteField("max_size_kb", fmt.Sprint(f.MaxSizeKB))
		}
		if err == nil {
			err = writer.Close()
		}
		if err != nil {
			t.Errorf("%s route %s field %s: encode upload: %v", role, route.Name, f.Name, err)
			continue
		}
		req := httptest.NewRequest(http.MethodPost, f.UploadEndpoint, &body)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", writer.FormDataContentType())
		response := send(req)
		var result struct{ URL, Path string }
		if response.Code < 200 || response.Code >= 300 || json.Unmarshal(response.Body.Bytes(), &result) != nil || (result.URL == "" && result.Path == "") {
			t.Errorf("%s route %s field %s: upload expected 2xx with URL/path, got HTTP %d %s", role, route.Name, f.Name, response.Code, response.Body.String())
			continue
		}
		url := result.URL
		if url == "" {
			url = result.Path
		}
		t.Logf("%s route %s field %s: uploaded %s (caller may clean up)", role, route.Name, f.Name, url)
		f.Sample = url
		if f.Multiple {
			f.Sample = []string{url}
		}
	}
}
