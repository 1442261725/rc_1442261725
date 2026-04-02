package common

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

type Envelope struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func NewEnvelope(code Code, message string, data any) Envelope {
	return Envelope{Code: string(code), Message: message, Data: data}
}

func Success(data any) Envelope {
	return NewEnvelope(CodeOK, "success", data)
}

func WriteJSON(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)

	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("encode json: %w", err)
	}
	return nil
}

func DecodeJSON(r *http.Request, dst any) error {
	const maxBodySize = 1 << 20

	dec := json.NewDecoder(io.LimitReader(r.Body, maxBodySize))
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return err
		}
		return fmt.Errorf("decode json: %w", err)
	}
	return nil
}

func WriteAppError(w http.ResponseWriter, err error) error {
	appErr, ok := AsAppError(err)
	if !ok {
		appErr = InternalServerError(err)
	}
	return WriteJSON(w, appErr.HTTPStatus, NewEnvelope(appErr.Code, appErr.Message, nil))
}
