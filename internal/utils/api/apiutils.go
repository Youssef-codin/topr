// Package api holds the JSON response shapes shared by the HTTP handlers.
package api

import (
	"encoding/json"
	"net/http"
)

type errorResponse struct {
	Error string `json:"error"`
}

func Respond(w http.ResponseWriter, obj any, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(obj)
}

func Error(w http.ResponseWriter, msg string, status int) {
	Respond(w, errorResponse{Error: msg}, status)
}
