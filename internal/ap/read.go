package ap

import (
	"bytes"
	"database/sql"
	"errors"

	"github.com/jhillyerd/enmime/v2"
)

const messageCols = `m.id, m.message_id, m.thread_id, m.from_addr, m.from_name, m.to_hdr, m.cc_hdr,
	m.subject, m.references_hdr, m.in_reply_to, m.text_body, m.html_body, m.raw, m.attach_count, m.created_at,
	MAX(r.read_at), MAX(r.folder)`

func scanStored(scan func(dest ...any) error) (storedMessage, string, string, error) {
	var m storedMessage
	var readAt, folder sql.NullString
	err := scan(&m.ID, &m.MessageID, &m.ThreadID, &m.FromAddr, &m.FromName, &m.ToHdr, &m.CcHdr,
		&m.Subject, &m.References, &m.InReplyTo, &m.Text, &m.HTML, &m.Raw, &m.AttachCount, &m.CreatedAt,
		&readAt, &folder)
	return m, readAt.String, folder.String, err
}

// Get returns a message visible to a. Admins may read any account's message.
func (s *Store) Get(a Account, id string, admin bool) (*MessageDetail, error) {
	var row *sql.Row
	if admin {
		row = s.db.QueryRow(
			`SELECT `+messageCols+` FROM ap_messages m
			 LEFT JOIN ap_recipients r ON r.msg_id = m.id
			 WHERE m.id = ? GROUP BY m.id LIMIT 1`, id)
	} else {
		row = s.db.QueryRow(
			`SELECT `+messageCols+` FROM ap_messages m
			 JOIN ap_recipients r ON r.msg_id = m.id
			 WHERE m.id = ? AND r.account_id = ? GROUP BY m.id LIMIT 1`, id, a.ID)
	}
	m, readAt, folder, err := scanStored(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	d := &MessageDetail{
		MessageSummary: MessageSummary{
			ID:             m.ID,
			MessageID:      "<" + m.MessageID + ">",
			ThreadID:       m.ThreadID,
			From:           m.FromAddr,
			FromName:       m.FromName,
			To:             parseAddressList(m.ToHdr),
			Cc:             parseAddressList(m.CcHdr),
			Subject:        m.Subject,
			Date:           m.CreatedAt,
			Read:           readAt != "",
			Folder:         folder,
			HasAttachments: m.AttachCount > 0,
		},
		Text:       m.Text,
		HTML:       m.HTML,
		InReplyTo:  m.InReplyTo,
		References: m.References,
	}
	if admin {
		d.Folder = "admin"
	}
	if env, perr := enmime.ReadEnvelope(bytes.NewReader(m.Raw)); perr == nil {
		for i, p := range env.Attachments {
			d.Attachments = append(d.Attachments, AttachmentMeta{
				Index:       i,
				Filename:    p.FileName,
				ContentType: p.ContentType,
				Size:        len(p.Content),
			})
		}
		d.HasAttachments = len(d.Attachments) > 0
	}
	return d, nil
}

// SetRead marks a message read/unread for a, and only for a.
func (s *Store) SetRead(a Account, id string, read bool) error {
	var val any
	if read {
		val = now()
	}
	res, err := s.db.Exec(`UPDATE ap_recipients SET read_at = ? WHERE msg_id = ? AND account_id = ?`, val, id, a.ID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	action := "message.unread"
	if read {
		action = "message.read"
	}
	s.audit(a.Email, action, id)
	return nil
}

// Delete moves a message to trash, or purges this account's copy.
func (s *Store) Delete(a Account, id string, purge bool) error {
	if purge {
		res, err := s.db.Exec(`DELETE FROM ap_recipients WHERE msg_id = ? AND account_id = ?`, id, a.ID)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return ErrNotFound
		}
		var remaining int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM ap_recipients WHERE msg_id = ?`, id).Scan(&remaining); err != nil {
			return err
		}
		if remaining == 0 {
			_, _ = s.db.Exec(`DELETE FROM ap_messages WHERE id = ?`, id)
		}
		s.audit(a.Email, "message.purge", id)
		return nil
	}

	res, err := s.db.Exec(`UPDATE ap_recipients SET deleted_at = ? WHERE msg_id = ? AND account_id = ?`, now(), id, a.ID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	s.audit(a.Email, "message.trash", id)
	return nil
}

// Restore removes a message from trash.
func (s *Store) Restore(a Account, id string) error {
	res, err := s.db.Exec(`UPDATE ap_recipients SET deleted_at = NULL WHERE msg_id = ? AND account_id = ?`, id, a.ID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	s.audit(a.Email, "message.restore", id)
	return nil
}

// Thread returns every message in a thread visible to a, oldest first.
func (s *Store) Thread(a Account, threadID string) ([]MessageSummary, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if a.Role == RoleAdmin {
		rows, err = s.db.Query(
			`SELECT `+messageCols+` FROM ap_messages m
			 LEFT JOIN ap_recipients r ON r.msg_id = m.id
			 WHERE m.thread_id = ?
			 GROUP BY m.id
			 ORDER BY m.created_at ASC, m.id ASC`, threadID)
	} else {
		rows, err = s.db.Query(
			`SELECT `+messageCols+` FROM ap_messages m
			 JOIN ap_recipients r ON r.msg_id = m.id
			 WHERE r.account_id = ? AND m.thread_id = ?
			 GROUP BY m.id
			 ORDER BY m.created_at ASC, m.id ASC`, a.ID, threadID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MessageSummary
	for rows.Next() {
		m, readAt, folder, err := scanStored(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, MessageSummary{
			ID:             m.ID,
			MessageID:      "<" + m.MessageID + ">",
			ThreadID:       m.ThreadID,
			From:           m.FromAddr,
			FromName:       m.FromName,
			To:             parseAddressList(m.ToHdr),
			Cc:             parseAddressList(m.CcHdr),
			Subject:        m.Subject,
			Date:           m.CreatedAt,
			Read:           readAt != "",
			Folder:         folder,
			HasAttachments: m.AttachCount > 0,
		})
	}
	return out, rows.Err()
}

// Attachment returns one attachment's bytes after an access check.
func (s *Store) Attachment(a Account, id string, index int) (AttachmentMeta, []byte, error) {
	var raw []byte
	var err error
	if a.Role == RoleAdmin {
		err = s.db.QueryRow(`SELECT raw FROM ap_messages WHERE id = ?`, id).Scan(&raw)
	} else {
		err = s.db.QueryRow(
			`SELECT m.raw FROM ap_messages m JOIN ap_recipients r ON r.msg_id = m.id
			 WHERE m.id = ? AND r.account_id = ? LIMIT 1`, id, a.ID).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return AttachmentMeta{}, nil, ErrNotFound
	}
	if err != nil {
		return AttachmentMeta{}, nil, err
	}
	env, err := enmime.ReadEnvelope(bytes.NewReader(raw))
	if err != nil {
		return AttachmentMeta{}, nil, ErrNotFound
	}
	if index < 0 || index >= len(env.Attachments) {
		return AttachmentMeta{}, nil, ErrNotFound
	}
	p := env.Attachments[index]
	return AttachmentMeta{
		Index:       index,
		Filename:    p.FileName,
		ContentType: p.ContentType,
		Size:        len(p.Content),
	}, p.Content, nil
}
