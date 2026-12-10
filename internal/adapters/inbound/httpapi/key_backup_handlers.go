package httpapi

import (
	"encoding/base64"
	"errors"
	"net/http"

	"amini/internal/domain"
)

type keyBackupRequest struct {
	EncryptedBlob string `json:"encrypted_blob"`
}

func (s *Server) handleListKeyBackups(w http.ResponseWriter, r *http.Request) {
	backups, err := s.keyBackups.List(r.Context(), currentAuth(r).User.ID)
	if err != nil {
		writeInternalError(w, r, s.logger, "list key backups", err)
		return
	}
	items := make([]map[string]any, 0, len(backups))
	for _, backup := range backups {
		items = append(items, keyBackupResponse(backup))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleUpsertKeyBackup(w http.ResponseWriter, r *http.Request) {
	var request keyBackupRequest
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}
	backup, err := s.keyBackups.Upsert(r.Context(), currentAuth(r).User.ID, r.PathValue("deviceID"), request.EncryptedBlob)
	if err != nil {
		switch {
		case writeValidationError(w, r, err):
		case errors.Is(err, domain.ErrDeviceNotFound):
			writeError(w, r, http.StatusNotFound, "RESOURCE_NOT_FOUND", "device was not found")
		default:
			writeInternalError(w, r, s.logger, "upsert key backup", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, keyBackupResponse(backup))
}

func (s *Server) handleDeleteKeyBackup(w http.ResponseWriter, r *http.Request) {
	if err := s.keyBackups.Delete(r.Context(), currentAuth(r).User.ID, r.PathValue("deviceID")); err != nil {
		switch {
		case writeValidationError(w, r, err):
		case errors.Is(err, domain.ErrKeyBackupNotFound):
			writeError(w, r, http.StatusNotFound, "RESOURCE_NOT_FOUND", "key backup was not found")
		default:
			writeInternalError(w, r, s.logger, "delete key backup", err)
		}
		return
	}
	writeNoContent(w)
}

func keyBackupResponse(backup domain.KeyBackup) map[string]any {
	return map[string]any{
		"device_id":      backup.DeviceID,
		"encrypted_blob": base64.StdEncoding.EncodeToString(backup.Blob),
		"created_at":     unixMillisHTTP(backup.CreatedAt),
		"updated_at":     unixMillisHTTP(backup.UpdatedAt),
	}
}
