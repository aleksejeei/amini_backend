package httpapi

import (
	"errors"
	"net/http"
	"time"

	"amini/internal/application"
	"amini/internal/domain"
)

type deviceResponse struct {
	ID             string     `json:"id"`
	UserID         string     `json:"user_id,omitempty"`
	Name           string     `json:"name"`
	PublicKey      string     `json:"public_key"`
	KeyAlgorithm   string     `json:"key_algorithm"`
	KeyFingerprint string     `json:"key_fingerprint"`
	CreatedAt      time.Time  `json:"created_at"`
	LastSeenAt     *time.Time `json:"last_seen_at,omitempty"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
	Current        bool       `json:"current,omitempty"`
}

type deviceKeyResponse struct {
	DeviceID     string `json:"device_id"`
	PublicKey    string `json:"public_key"`
	KeyAlgorithm string `json:"key_algorithm"`
	Fingerprint  string `json:"fingerprint"`
}

type rotateDeviceKeyRequest struct {
	Name         string `json:"name"`
	PublicKey    string `json:"public_key"`
	KeyAlgorithm string `json:"key_algorithm"`
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	authContext := currentAuth(r)
	devices, err := s.devices.ListDevices(r.Context(), authContext.User.ID)
	if err != nil {
		writeInternalError(w, r, s.logger, "list devices", err)
		return
	}
	items := make([]deviceResponse, 0, len(devices))
	for _, device := range devices {
		response := toDeviceResponse(device)
		response.Current = device.ID == authContext.Device.ID
		items = append(items, response)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleRotateCurrentDeviceKey(w http.ResponseWriter, r *http.Request) {
	var request rotateDeviceKeyRequest
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}
	authContext := currentAuth(r)
	device, err := s.devices.RotateCurrentDeviceKey(r.Context(), application.RotateDeviceKeyInput{
		UserID:       authContext.User.ID,
		DeviceID:     authContext.Device.ID,
		Name:         request.Name,
		PublicKey:    request.PublicKey,
		KeyAlgorithm: request.KeyAlgorithm,
		Security:     securityContext(r, s.config.TrustProxyHeaders),
	})
	if err != nil {
		switch {
		case writeValidationError(w, r, err):
		case errors.Is(err, domain.ErrDeviceNotFound):
			writeError(w, r, http.StatusNotFound, "RESOURCE_NOT_FOUND", "device was not found")
		default:
			writeInternalError(w, r, s.logger, "rotate device key", err)
		}
		return
	}
	response := toDeviceResponse(device)
	response.Current = true
	writeJSON(w, http.StatusOK, map[string]any{"device": response})
}

func (s *Server) handleRevokeDevice(w http.ResponseWriter, r *http.Request) {
	authContext := currentAuth(r)
	if err := s.devices.RevokeDevice(r.Context(), authContext.User.ID, r.PathValue("deviceID"), securityContext(r, s.config.TrustProxyHeaders)); err != nil {
		switch {
		case writeValidationError(w, r, err):
		case errors.Is(err, domain.ErrDeviceNotFound):
			writeError(w, r, http.StatusNotFound, "RESOURCE_NOT_FOUND", "device was not found")
		default:
			writeInternalError(w, r, s.logger, "revoke device", err)
		}
		return
	}
	if r.PathValue("deviceID") == authContext.Device.ID {
		s.clearRefreshCookie(w)
	}
	writeNoContent(w)
}

func toDeviceResponse(device domain.Device) deviceResponse {
	return deviceResponse{
		ID:             device.ID,
		UserID:         device.UserID,
		Name:           device.Name,
		PublicKey:      device.PublicKey,
		KeyAlgorithm:   device.KeyAlgorithm,
		KeyFingerprint: device.KeyFingerprint,
		CreatedAt:      device.CreatedAt,
		LastSeenAt:     device.LastSeenAt,
		RevokedAt:      device.RevokedAt,
	}
}
