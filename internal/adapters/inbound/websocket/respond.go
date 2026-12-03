package websocket

import (
	"encoding/json"
	"net/http"
)

type httpErrorResponse struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeHTTPError(w http.ResponseWriter, status int, code, message string) {
	var response httpErrorResponse
	response.Error.Code = code
	response.Error.Message = message
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(response)
}
