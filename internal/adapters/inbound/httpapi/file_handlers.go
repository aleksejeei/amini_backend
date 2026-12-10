package httpapi

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"

	"amini/internal/application"
	"amini/internal/domain"
)

func (s *Server) handleUploadFile(w http.ResponseWriter, r *http.Request) {
	authContext := currentAuth(r)
	r.Body = http.MaxBytesReader(w, r.Body, s.config.FileMaxBytes+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, r, http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", "encrypted file exceeds the size limit")
			return
		}
		writeValidationFailure(w, r, domain.NewValidationError("body", "must be a valid multipart form"))
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	chatID := r.FormValue("chat_id")
	declaredType := r.FormValue("declared_type")
	fileHeader := firstMultipartFile(r)
	if fileHeader == nil {
		writeValidationFailure(w, r, domain.NewValidationError("file", "is required"))
		return
	}
	reader, err := fileHeader.Open()
	if err != nil {
		writeInternalError(w, r, s.logger, "open uploaded file", err)
		return
	}
	defer reader.Close()

	file, err := s.files.Upload(r.Context(), application.UploadFileInput{
		UserID:       authContext.User.ID,
		ChatID:       chatID,
		DeclaredType: declaredType,
		Reader:       reader,
	})
	if err != nil {
		s.writeFileError(w, r, err, "upload file")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"file_id": file.ID, "size": file.Size})
}

func firstMultipartFile(r *http.Request) *multipart.FileHeader {
	if r.MultipartForm == nil {
		return nil
	}
	for _, files := range r.MultipartForm.File {
		if len(files) > 0 {
			return files[0]
		}
	}
	return nil
}

func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	file, reader, err := s.files.Download(r.Context(), currentAuth(r).User.ID, r.PathValue("fileID"))
	if err != nil {
		s.writeFileError(w, r, err, "download file")
		return
	}
	defer reader.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(file.Size, 10))
	w.Header().Set("Content-Disposition", `attachment; filename="encrypted-blob"`)
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, reader)
}

func (s *Server) writeFileError(w http.ResponseWriter, r *http.Request, err error, operation string) {
	switch {
	case writeValidationError(w, r, err):
	case errors.Is(err, domain.ErrFileTooLarge):
		writeError(w, r, http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", "encrypted file exceeds the size limit")
	case errors.Is(err, domain.ErrUnsupportedFileType):
		writeError(w, r, http.StatusUnsupportedMediaType, "UNSUPPORTED_FILE_TYPE", "declared file type is not allowed")
	case errors.Is(err, domain.ErrAccessDenied), errors.Is(err, domain.ErrNotChatMember):
		writeError(w, r, http.StatusForbidden, "ACCESS_DENIED", "file access is not allowed")
	case errors.Is(err, domain.ErrFileNotFound), errors.Is(err, domain.ErrChatNotFound):
		writeError(w, r, http.StatusNotFound, "RESOURCE_NOT_FOUND", "file was not found")
	default:
		writeInternalError(w, r, s.logger, operation, err)
	}
}
