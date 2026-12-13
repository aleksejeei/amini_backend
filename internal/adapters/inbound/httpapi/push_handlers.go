package httpapi

import (
	"errors"
	"net/http"

	"amini/internal/application"
	"amini/internal/domain"
)

type pushSubscribeRequest struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256DH string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

type pushConfigResponse struct {
	Enabled        bool    `json:"enabled"`
	VAPIDPublicKey *string `json:"vapid_public_key"`
}

func (s *Server) handlePushConfig(w http.ResponseWriter, _ *http.Request) {
	var publicKey *string
	if s.config.PushEnabled {
		value := s.config.VAPIDPublicKey
		publicKey = &value
	}
	writeJSON(w, http.StatusOK, pushConfigResponse{
		Enabled:        s.config.PushEnabled,
		VAPIDPublicKey: publicKey,
	})
}

func (s *Server) handlePushSubscribe(w http.ResponseWriter, r *http.Request) {
	var request pushSubscribeRequest
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}
	authContext := currentAuth(r)
	_, err := s.push.Subscribe(r.Context(), application.PushSubscribeInput{
		UserID: authContext.User.ID, DeviceID: authContext.Device.ID,
		Endpoint: request.Endpoint, P256DH: request.Keys.P256DH, Auth: request.Keys.Auth,
	})
	if err != nil {
		switch {
		case writeValidationError(w, r, err):
		case errors.Is(err, domain.ErrConflict):
			writeError(w, r, http.StatusConflict, "CONFLICT", "push endpoint is already registered")
		default:
			writeInternalError(w, r, s.logger, "subscribe push", err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"subscribed": true})
}

func (s *Server) handlePushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	if err := s.push.Unsubscribe(r.Context(), currentAuth(r).Device.ID); err != nil {
		writeInternalError(w, r, s.logger, "unsubscribe push", err)
		return
	}
	writeNoContent(w)
}
