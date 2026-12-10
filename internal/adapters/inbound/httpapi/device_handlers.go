package httpapi

import (
	"errors"
	"net/http"
	"time"

	"amini/internal/application"
	"amini/internal/domain"
)

type registerDeviceKeyRequest struct {
	PublicKey string `json:"pubkey"`
}

type renameDeviceRequest struct {
	Name string `json:"name"`
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	authContext := currentAuth(r)
	devices, err := s.devices.ListDevices(r.Context(), authContext.User.ID)
	if err != nil {
		writeInternalError(w, r, s.logger, "list devices", err)
		return
	}
	items := make([]map[string]any, 0, len(devices))
	for _, device := range devices {
		items = append(items, toDeviceResponse(device, device.ID == authContext.Device.ID))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleRegisterDeviceKey(w http.ResponseWriter, r *http.Request) {
	var request registerDeviceKeyRequest
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}
	authContext := currentAuth(r)
	device, err := s.devices.RegisterDeviceKey(r.Context(), application.RegisterDeviceKeyInput{
		UserID:    authContext.User.ID,
		DeviceID:  authContext.Device.ID,
		PublicKey: request.PublicKey,
		Security:  securityContext(r, s.config.TrustProxyHeaders),
	})
	if err != nil {
		switch {
		case writeValidationError(w, r, err):
		case errors.Is(err, domain.ErrDeviceNotFound):
			writeError(w, r, http.StatusNotFound, "RESOURCE_NOT_FOUND", "device was not found")
		default:
			writeInternalError(w, r, s.logger, "register device key", err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"device_id":   device.ID,
		"fingerprint": device.Fingerprint,
	})
}

func (s *Server) handleRenameDevice(w http.ResponseWriter, r *http.Request) {
	var request renameDeviceRequest
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}
	authContext := currentAuth(r)
	device, err := s.devices.RenameDevice(r.Context(), authContext.User.ID, r.PathValue("deviceID"), request.Name, securityContext(r, s.config.TrustProxyHeaders))
	if err != nil {
		switch {
		case writeValidationError(w, r, err):
		case errors.Is(err, domain.ErrDeviceNotFound):
			writeError(w, r, http.StatusNotFound, "RESOURCE_NOT_FOUND", "device was not found")
		default:
			writeInternalError(w, r, s.logger, "rename device", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, toDeviceResponse(device, device.ID == authContext.Device.ID))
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

func toDeviceResponse(device domain.Device, current bool) map[string]any {
	return map[string]any{
		"device_id":    device.ID,
		"user_id":      device.UserID,
		"name":         device.Name,
		"pubkey":       device.PublicKey,
		"fingerprint":  device.Fingerprint,
		"created_at":   unixMillisHTTP(device.CreatedAt),
		"last_seen_at": optionalUnixMillisHTTP(device.LastSeenAt),
		"revoked_at":   optionalUnixMillisHTTP(device.RevokedAt),
		"current":      current,
	}
}

func optionalUnixMillisHTTP(value *time.Time) any {
	if value == nil {
		return nil
	}
	return unixMillisHTTP(*value)
}
