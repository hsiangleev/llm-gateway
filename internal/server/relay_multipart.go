package server

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"strings"
)

type formPart struct {
	header  textproto.MIMEHeader
	data    []byte
	isModel bool
}

type multipartInput struct {
	parts []formPart
	model string
}

// parseMultipartInput reads an entire multipart request into memory. The body
// is bounded by the caller before this function is invoked. Uploaded parts are
// deliberately never written to request logs.
func parseMultipartInput(body []byte, contentType string) (*multipartInput, error) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.EqualFold(mediaType, "multipart/form-data") {
		return nil, errors.New("Content-Type must be multipart/form-data")
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil, errors.New("multipart request is missing its boundary")
	}
	reader := multipart.NewReader(bytes.NewReader(body), boundary)
	input := &multipartInput{}
	modelParts := 0
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("invalid multipart request: %w", err)
		}
		data, readErr := io.ReadAll(part)
		_ = part.Close()
		if readErr != nil {
			return nil, fmt.Errorf("failed to read multipart field: %w", readErr)
		}
		name := part.FormName()
		header := cloneMIMEHeader(part.Header)
		isModel := name == "model"
		if isModel {
			modelParts++
			if modelParts > 1 {
				return nil, errors.New("multiple model fields are not allowed")
			}
			model := strings.TrimSpace(string(data))
			if model == "" {
				return nil, errors.New("model field cannot be empty")
			}
			input.model = model
			input.parts = append(input.parts, formPart{header: header, data: data, isModel: true})
			continue
		}
		input.parts = append(input.parts, formPart{header: header, data: data})
	}
	if input.model == "" {
		return nil, errors.New("model field is required")
	}
	return input, nil
}

func cloneMIMEHeader(src textproto.MIMEHeader) textproto.MIMEHeader {
	out := make(textproto.MIMEHeader, len(src))
	for key, values := range src {
		out[key] = append([]string(nil), values...)
	}
	return out
}

// buildMultipartBody rebuilds the request for one upstream route, replacing
// only the model field. File content, field order, filenames and per-part
// content types are preserved.
func buildMultipartBody(input *multipartInput, upstreamModel string) ([]byte, string, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for _, part := range input.parts {
		header := cloneMIMEHeader(part.header)
		target, err := writer.CreatePart(header)
		if err != nil {
			return nil, "", err
		}
		if part.isModel {
			if _, err := target.Write([]byte(upstreamModel)); err != nil {
				return nil, "", err
			}
			continue
		}
		if _, err := target.Write(part.data); err != nil {
			return nil, "", err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), writer.FormDataContentType(), nil
}
