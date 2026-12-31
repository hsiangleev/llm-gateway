package server

import (
	"database/sql"
	"errors"
	"net/http"

	"llm-gateway/internal/secure"
	"llm-gateway/internal/store"
)

type apiKeyResponse struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	Enabled    bool   `json:"enabled"`
	CreatedAt  int64  `json:"created_at"`
	UpdatedAt  int64  `json:"updated_at"`
	LastUsedAt *int64 `json:"last_used_at,omitempty"`
}

func keyResponse(k *store.APIKey) apiKeyResponse {
	return apiKeyResponse{ID: k.ID, Name: k.Name, Prefix: k.KeyPrefix, Enabled: k.Enabled,
		CreatedAt: k.CreatedAt, UpdatedAt: k.UpdatedAt, LastUsedAt: k.LastUsedAt}
}

func (s *Server) handleKeysList(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	keys, err := s.store.ListAPIKeys(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	items := make([]apiKeyResponse, 0, len(keys))
	for i := range keys {
		items = append(items, keyResponse(&keys[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleKeysCreate(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	var req struct {
		Name string `json:"name"`
	}
	if !readAdminJSON(w, r, &req) {
		return
	}
	name, err := validateDisplayName(req.Name, 80)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_name", err.Error())
		return
	}
	token, err := secure.RandomToken(32)
	if err != nil {
		writeServerError(w, err)
		return
	}
	secret := "sk-gw-" + token
	encrypted, err := s.cipher.Encrypt(secret)
	if err != nil {
		writeServerError(w, err)
		return
	}
	prefix := secret
	if len(prefix) > 14 {
		prefix = prefix[:14]
	}
	key, err := s.store.CreateAPIKey(r.Context(), name, secure.SHA256Hex(secret), encrypted, prefix)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"key": keyResponse(key), "secret": secret})
}

func (s *Server) handleKeysUpdate(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "无效的 ID")
		return
	}
	var req struct {
		Name    *string `json:"name"`
		Enabled *bool   `json:"enabled"`
	}
	if !readAdminJSON(w, r, &req) {
		return
	}
	key, err := s.store.GetAPIKey(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "API Key 不存在")
		} else {
			writeServerError(w, err)
		}
		return
	}
	if req.Name != nil {
		name, err := validateDisplayName(*req.Name, 80)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_name", err.Error())
			return
		}
		key.Name = name
	}
	if req.Enabled != nil {
		key.Enabled = *req.Enabled
	}
	if err := s.store.UpdateAPIKey(r.Context(), id, key.Name, key.Enabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "API Key 不存在")
		} else {
			writeServerError(w, err)
		}
		return
	}
	updated, err := s.store.GetAPIKey(r.Context(), id)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": keyResponse(updated)})
}

func (s *Server) handleKeysDelete(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "无效的 ID")
		return
	}
	if err := s.store.DeleteAPIKey(r.Context(), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "API Key 不存在")
		} else {
			writeServerError(w, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleKeysReveal(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "无效的 ID")
		return
	}
	key, err := s.store.GetAPIKey(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "API Key 不存在")
		} else {
			writeServerError(w, err)
		}
		return
	}
	secret, err := s.cipher.Decrypt(key.KeyEnc)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secret": secret})
}
