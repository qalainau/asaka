package asaka

import (
	"encoding/base64"
	"path/filepath"
	"strings"
)

type contractFile struct {
	Name   string `json:"name"`
	MIME   string `json:"mime"`
	Base64 string `json:"base64"`
}

func contractUploadFile(f Field) *contractFile {
	candidates := []contractFile{
		{"contract.png", "image/png", "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGNgYGD4DwABBAEAX+XDSwAAAABJRU5ErkJggg=="},
		{"contract.txt", "text/plain", base64.StdEncoding.EncodeToString([]byte("Example\n"))},
		{"contract.csv", "text/csv", base64.StdEncoding.EncodeToString([]byte("name\nExample\n"))},
		{"contract.pdf", "application/pdf", "JVBERi0xLjQKMSAwIG9iago8PCAvVHlwZSAvQ2F0YWxvZyAvUGFnZXMgMiAwIFIgPj4KZW5kb2JqCjIgMCBvYmoKPDwgL1R5cGUgL1BhZ2VzIC9LaWRzIFszIDAgUl0gL0NvdW50IDEgPj4KZW5kb2JqCjMgMCBvYmoKPDwgL1R5cGUgL1BhZ2UgL1BhcmVudCAyIDAgUiAvTWVkaWFCb3ggWzAgMCAxIDFdID4+CmVuZG9iagp4cmVmCjAgNAowMDAwMDAwMDAwIDY1NTM1IGYgCjAwMDAwMDAwMDkgMDAwMDAgbiAKMDAwMDAwMDA1OCAwMDAwMCBuIAowMDAwMDAwMTE1IDAwMDAwIG4gCnRyYWlsZXIKPDwgL1NpemUgNCAvUm9vdCAxIDAgUiA+PgpzdGFydHhyZWYKMTgyCiUlRU9GCg=="},
	}
	for _, file := range candidates {
		matches := strings.TrimSpace(f.Accept) == ""
		for _, accept := range strings.Split(strings.ToLower(f.Accept), ",") {
			accept = strings.TrimSpace(accept)
			if accept == file.MIME || accept == filepath.Ext(file.Name) || accept == strings.SplitN(file.MIME, "/", 2)[0]+"/*" || accept == "*/*" {
				matches = true
			}
		}
		if matches {
			return &file
		}
	}
	return nil
}
