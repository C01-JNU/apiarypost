package ap

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

func (s *Store) registerAgentAPI(mux *http.ServeMux, base string) {
	mux.HandleFunc("GET "+base+"/me", s.agentAuth("", s.handleAgentIdentity))
	mux.HandleFunc("GET "+base+"/inbox/sync", s.agentAuth("read", s.handleInboxSync))
	mux.HandleFunc("GET "+base+"/messages", s.agentAuth("read", s.handleList))
	mux.HandleFunc("GET "+base+"/messages/{id}", s.agentAuth("read", s.handleGet))
	mux.HandleFunc("GET "+base+"/messages/{id}/attachments/{index}", s.agentAuth("read", s.handleAttachment))
	mux.HandleFunc("GET "+base+"/threads/{thread}", s.agentAuth("read", s.handleThread))
	mux.HandleFunc("POST "+base+"/send", s.agentAuth("send", s.handleSend))
	mux.HandleFunc("POST "+base+"/messages/{id}/reply", s.agentAuth("read,send", s.handleReply))
	mux.HandleFunc("POST "+base+"/messages/{id}/read", s.agentAuth("send", s.handleRead))
	mux.HandleFunc("POST "+base+"/messages/{id}/unread", s.agentAuth("send", s.handleUnread))
	mux.HandleFunc("DELETE "+base+"/messages/{id}", s.agentAuth("send", s.handleAgentTrash))
	mux.HandleFunc("POST "+base+"/messages/{id}/restore", s.agentAuth("send", s.handleRestore))
}

func (s *Store) agentAuth(required string, next func(http.ResponseWriter, *http.Request, principal)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		authorization := strings.Fields(r.Header.Get("Authorization"))
		if len(authorization) != 2 || !strings.EqualFold(authorization[0], "Bearer") {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeErr(w, ErrUnauthorized)
			return
		}
		account, scopes, err := s.AuthenticateToken(authorization[1])
		if err != nil {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeErr(w, ErrUnauthorized)
			return
		}
		if account.Role != RoleAgent {
			writeErr(w, ErrForbidden)
			return
		}
		for _, scope := range strings.Split(required, ",") {
			if scope != "" && !hasScope(scopes, scope) {
				writeErr(w, ErrForbidden)
				return
			}
		}
		next(w, r, principal{Account: account, Scopes: scopes, Via: "token"})
	}
}

func (s *Store) handleAgentIdentity(w http.ResponseWriter, _ *http.Request, p principal) {
	scopes := make([]string, 0, 2)
	for _, scope := range []string{"read", "send"} {
		if hasScope(p.Scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": "v1", "account": p.Account, "scopes": scopes})
}

func (s *Store) handleAgentTrash(w http.ResponseWriter, r *http.Request, p principal) {
	if r.URL.Query().Has("purge") {
		writeErr(w, fmt.Errorf("%w: agent deletion only moves messages to trash", ErrInvalid))
		return
	}
	s.handleDelete(w, r, p)
}

type inboxSyncPage struct {
	Messages   []MessageSummary `json:"messages"`
	NextCursor string           `json:"next_cursor"`
	HasMore    bool             `json:"has_more"`
}

func (s *Store) handleInboxSync(w http.ResponseWriter, r *http.Request, p principal) {
	q := r.URL.Query()
	var cursor int64
	if raw := q.Get("cursor"); raw != "" {
		var err error
		cursor, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || cursor < 0 {
			writeErr(w, fmt.Errorf("%w: invalid inbox cursor", ErrInvalid))
			return
		}
	}
	limit := 50
	if raw := q.Get("limit"); raw != "" {
		var err error
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 200 {
			writeErr(w, fmt.Errorf("%w: limit must be between 1 and 200", ErrInvalid))
			return
		}
	}
	page, err := s.syncInbox(r.Context(), p.Account.ID, cursor, limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Store) syncInbox(ctx context.Context, accountID, after int64, limit int) (inboxSyncPage, error) {
	// The append-only send event is inserted in the same transaction as its
	// inbox rows. Its ID orders deliveries even when timestamps tie.
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.id, m.message_id, m.thread_id, m.from_addr, m.from_name, m.to_hdr, m.cc_hdr,
		       m.subject, m.created_at, m.attach_count, r.read_at, r.folder, a.id
		FROM ap_audit a
		JOIN ap_messages m ON m.id = a.detail
		JOIN ap_recipients r ON r.msg_id = m.id
		WHERE a.action = 'message.send' AND a.id > ? AND r.account_id = ?
		      AND r.folder = 'inbox' AND r.deleted_at IS NULL
		ORDER BY a.id
		LIMIT ?`, after, accountID, limit+1)
	if err != nil {
		return inboxSyncPage{}, err
	}
	defer rows.Close()

	page := inboxSyncPage{Messages: make([]MessageSummary, 0, limit), NextCursor: strconv.FormatInt(after, 10)}
	for rows.Next() {
		if len(page.Messages) == limit {
			page.HasMore = true
			break
		}
		var seq int64
		msg, err := scanMessageSummary(rows, &seq)
		if err != nil {
			return inboxSyncPage{}, err
		}
		page.Messages = append(page.Messages, msg)
		page.NextCursor = strconv.FormatInt(seq, 10)
	}
	return page, rows.Err()
}
