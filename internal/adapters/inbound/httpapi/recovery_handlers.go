package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"amini/internal/application"
	"amini/internal/domain"
)

func (s *Server) handleRecoveryPage(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var after int64
	var err error
	if raw := query.Get("after_seq"); raw != "" {
		after, err = strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeValidationFailure(w, r, domain.NewValidationError("after_seq", "must be an integer"))
			return
		}
	}
	limit := application.RecoveryPageSize
	if raw := query.Get("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil {
			writeValidationFailure(w, r, domain.NewValidationError("limit", "must be an integer"))
			return
		}
	}
	auth := currentAuth(r)
	source := query.Get("source_device_id")
	page, err := s.keyBackups.RecoveryPage(r.Context(), auth, source, after, limit)
	if err != nil {
		s.writeRecoveryError(w, r, err)
		return
	}
	more := len(page) > limit
	if more {
		page = page[:limit]
	}
	items := make([]map[string]any, 0, len(page))
	for _, m := range page {
		items = append(items, map[string]any{
			"message_id": m.MessageID, "chat_id": m.ChatID, "sender_device_id": m.SenderDeviceID,
			"client_msg_id": m.ClientMsgID, "type": m.Type, "data": m.Data, "iv": m.IV,
			"key": m.Key, "seq": m.Seq,
		})
		after = m.Seq
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"source_device_id": source, "target_device_id": auth.Device.ID, "target_fingerprint": auth.Device.Fingerprint,
		"items": items, "last_seq": after, "has_more": more,
	})
}

func (s *Server) handleRestoreKeys(w http.ResponseWriter, r *http.Request) {
	var request struct {
		SourceDeviceID    string `json:"source_device_id"`
		TargetFingerprint string `json:"target_fingerprint"`
		Keys              []struct {
			MessageID string `json:"message_id"`
			Key       string `json:"key"`
		} `json:"keys"`
	}
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}
	keys := make([]domain.RestoredKey, len(request.Keys))
	for i, k := range request.Keys {
		keys[i] = domain.RestoredKey{MessageID: k.MessageID, Key: k.Key}
	}
	if err := s.keyBackups.RestoreKeys(r.Context(), currentAuth(r), request.SourceDeviceID, request.TargetFingerprint, keys); err != nil {
		s.writeRecoveryError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accepted": len(keys)})
}

func (s *Server) writeRecoveryError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrKeyBackupNotFound), errors.Is(err, domain.ErrMessageNotFound):
		writeError(w, r, http.StatusNotFound, "RESOURCE_NOT_FOUND", "recovery source or message was not found")
	case errors.Is(err, domain.ErrKeyMismatch):
		writeError(w, r, http.StatusUnprocessableEntity, "KEY_MISMATCH", "target device key is missing or changed")
	case errors.Is(err, domain.ErrConflict):
		writeError(w, r, http.StatusConflict, "CONFLICT", "target envelope already exists with different content or origin")
	default:
		s.writeMessageError(w, r, err, "recover history")
	}
}
