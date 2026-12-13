package asaka

import (
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"path/filepath"
)

type contractFile struct {
	Name   string `json:"name"`
	MIME   string `json:"mime"`
	Base64 string `json:"base64"`
}

func contractUploadCandidates() []contractFile {
	return []contractFile{
		{"contract.png", "image/png", "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGNgYGD4DwABBAEAX+XDSwAAAABJRU5ErkJggg=="},
		{"contract.txt", "text/plain", base64.StdEncoding.EncodeToString([]byte("Example\n"))},
		{"contract.csv", "text/csv", base64.StdEncoding.EncodeToString([]byte("name\nExample\n"))},
		{"contract.pdf", "application/pdf", "JVBERi0xLjQKMSAwIG9iago8PCAvVHlwZSAvQ2F0YWxvZyAvUGFnZXMgMiAwIFIgPj4KZW5kb2JqCjIgMCBvYmoKPDwgL1R5cGUgL1BhZ2VzIC9LaWRzIFszIDAgUl0gL0NvdW50IDEgPj4KZW5kb2JqCjMgMCBvYmoKPDwgL1R5cGUgL1BhZ2UgL1BhcmVudCAyIDAgUiAvTWVkaWFCb3ggWzAgMCAxIDFdID4+CmVuZG9iagp4cmVmCjAgNAowMDAwMDAwMDAwIDY1NTM1IGYgCjAwMDAwMDAwMDkgMDAwMDAgbiAKMDAwMDAwMDA1OCAwMDAwMCBuIAowMDAwMDAwMTE1IDAwMDAwIG4gCnRyYWlsZXIKPDwgL1NpemUgNCAvUm9vdCAxIDAgUiA+PgpzdGFydHhyZWYKMTgyCiUlRU9GCg=="},
	}
}

func contractUploadFile(f Field) *contractFile {
	for _, file := range contractUploadCandidates() {
		if uploadAccepts(f.Accept, file.Name) {
			return &file
		}
	}
	return nil
}

func contractUploadRejectFile(f Field) *contractFile {
	for _, file := range contractUploadCandidates() {
		if !uploadAccepts(f.Accept, file.Name) {
			return &file
		}
	}
	return nil
}

func contractUploadOversizeFile(f Field) *contractFile {
	if f.MaxSizeKB <= 0 || f.MaxSizeKB > 1024 {
		return nil
	}
	file := contractUploadFile(f)
	if file == nil {
		return nil
	}
	data, err := base64.StdEncoding.DecodeString(file.Base64)
	if err != nil {
		return nil
	}
	target := (f.MaxSizeKB + 1) * 1024
	if file.MIME == "image/png" {
		chunk := make([]byte, target-len(data))
		binary.BigEndian.PutUint32(chunk, uint32(len(chunk)-12))
		copy(chunk[4:], "paDd")
		binary.BigEndian.PutUint32(chunk[len(chunk)-4:], crc32.ChecksumIEEE(chunk[4:len(chunk)-4]))
		data = append(append(append([]byte{}, data[:len(data)-12]...), chunk...), data[len(data)-12:]...)
	} else {
		for len(data) < target {
			data = append(data, '\n')
		}
	}
	if _, reason := validateUploadContent(filepath.Ext(file.Name), data); reason != "" {
		return nil
	}
	file.Base64 = base64.StdEncoding.EncodeToString(data)
	return file
}

func contractChildUploads(parent Field, requests []contractFormRequest) []contractContractField {
	var children []contractContractField
	add := func(fields []Field, block string) {
		row := map[string]any{}
		for _, f := range fields {
			row[f.Name] = contractSampleValue(f)
		}
		for _, f := range fields {
			if f.Type != "file_upload" || f.SkipSave || f.NotEditable {
				continue
			}
			child := contractContractField{Name: f.Name, Type: f.Type, BlockType: block, RowSample: row, Accept: f.Accept, MaxSizeKB: f.MaxSizeKB, Multiple: f.Multiple, UploadFile: contractUploadFile(f), UploadRejectFile: contractUploadRejectFile(f)}
			if len(requests) > 0 && !requests[0].panel.uploadsExempt {
				child.UploadEndpoint = requests[0].panel.Prefix + "/upload"
			}
			children = append(children, child)
		}
	}
	add(parent.SubFields, "")
	for _, block := range parent.Blocks {
		add(block.Fields, block.Type)
	}
	return children
}
