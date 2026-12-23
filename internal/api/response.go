package api

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
)

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	// A write error usually means the client disconnected; the HTTP server
	// cannot change the status after writing headers.
	_ = json.NewEncoder(w).Encode(value)
}

func data(w http.ResponseWriter, status int, value any) {
	writeJSON(w, status, struct {
		Data any `json:"data"`
	}{value})
}

func problem(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, struct {
		Error errorBody `json:"error"`
	}{errorBody{code, message}})
}

func readJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	return readJSONLimit(w, r, value, 4096)
}

func readJSONLimit(w http.ResponseWriter, r *http.Request, value any, limit int64) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		problem(w, http.StatusUnsupportedMediaType, "content_type", "Expected application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil {
		jsonProblem(w, err)
		return false
	}
	if err := d.Decode(new(any)); err != io.EOF {
		jsonProblem(w, err)
		return false
	}
	return true
}

func jsonProblem(w http.ResponseWriter, err error) {
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		problem(w, http.StatusRequestEntityTooLarge, "body_too_large", "Request body exceeds allowed size")
		return
	}
	problem(w, http.StatusBadRequest, "invalid_json", "Expected one valid JSON object with known fields")
}
