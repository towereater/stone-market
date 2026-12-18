package server

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// New upload endpoint
func (api *API) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, api.cfg.MaxUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(api.cfg.MaxUploadBytes); err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "upload_too_large", "Upload exceeds the 10 MB limit.")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing_file", "Choose a file to upload.")
		return
	}
	defer file.Close()
	if header.Size < 1 || header.Size > api.cfg.MaxUploadBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "upload_too_large", "Upload exceeds the 10 MB limit.")
		return
	}

	content, err := io.ReadAll(io.LimitReader(file, api.cfg.MaxUploadBytes+1))
	if err != nil || int64(len(content)) > api.cfg.MaxUploadBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "upload_too_large", "Upload exceeds the 10 MB limit.")
		return
	}
	mimeType := http.DetectContentType(content)
	extension := ""
	switch mimeType {
	case "image/jpeg":
		extension = ".jpg"
	case "image/png":
		extension = ".png"
	case "image/webp":
		extension = ".webp"
	case "application/pdf":
		extension = ".pdf"
	default:
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_file_type", "Only JPG, PNG, WebP and PDF files are supported.")
		return
	}

	id, err := newID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to store uploaded file.")
		return
	}
	filename := id + extension
	if err := os.WriteFile(uploadPath(api.cfg, filename), content, 0o640); err != nil {
		api.logger.Error("store uploaded file", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to store uploaded file.")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"url":    uploadURL(api.cfg, filename),
		"name":   filepath.Base(header.Filename),
		"sizeKb": (len(content) + 1023) / 1024,
		"mime":   mimeType,
	})
}

// Serve uploaded files endpoint
func (api *API) serveUpload(w http.ResponseWriter, r *http.Request) {
	filename := r.PathValue("name")
	if filename == "" || filepath.Base(filename) != filename {
		http.NotFound(w, r)
		return
	}
	path := uploadPath(api.cfg, filename)
	if _, err := os.Stat(path); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeFile(w, r, path)
}

// Generate the public URL for an uploaded file
func uploadURL(cfg Config, filename string) string {
	path := "/uploads/" + url.PathEscape(filename)
	if cfg.PublicAPIURL != "" {
		return fmt.Sprintf("%s%s", strings.TrimRight(cfg.PublicAPIURL, "/"), path)
	}
	return path
}
