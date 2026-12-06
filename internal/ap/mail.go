package ap

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/jhillyerd/enmime/v2"
)

// AttachmentInput is an outbound attachment carried as base64 JSON.
type AttachmentInput struct {
	Filename      string `json:"filename"`
	ContentType   string `json:"content_type"`
	ContentBase64 string `json:"content_base64"`
}

// SendRequest is the body of POST /api/send and POST /api/messages/{id}/reply.
type SendRequest struct {
	To             []string          `json:"to"`
	Cc             []string          `json:"cc"`
	Bcc            []string          `json:"bcc"`
	Subject        string            `json:"subject"`
	Text           string            `json:"text"`
	HTML           string            `json:"html"`
	Attachments    []AttachmentInput `json:"attachments"`
	InReplyTo      string            `json:"in_reply_to"`
	ReplyAll       bool              `json:"reply_all"`
	IdempotencyKey string            `json:"idempotency_key"`
}

// AttachmentMeta describes one attachment without its bytes.
type AttachmentMeta struct {
	Index       int    `json:"index"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int    `json:"size"`
}

// MessageSummary is a list row.
type MessageSummary struct {
	ID             string   `json:"id"`
	MessageID      string   `json:"message_id"`
	ThreadID       string   `json:"thread_id"`
	From           string   `json:"from"`
	FromName       string   `json:"from_name"`
	To             []string `json:"to"`
	Cc             []string `json:"cc"`
	Subject        string   `json:"subject"`
	Date           string   `json:"date"`
	Read           bool     `json:"read"`
	Folder         string   `json:"folder"`
	HasAttachments bool     `json:"has_attachments"`
}

// MessageDetail is a full message.
type MessageDetail struct {
	MessageSummary
	Text        string           `json:"text"`
	HTML        string           `json:"html"`
	InReplyTo   string           `json:"in_reply_to"`
	References  string           `json:"references"`
	Attachments []AttachmentMeta `json:"attachments"`
}

// ListOptions filters a mailbox listing.
type ListOptions struct {
	Folder       string
	AccountEmail string
	Unread       bool
	Query        string
	Limit        int
	Offset       int
}

const (
	maxRecipients = 50
	maxHops       = 20
)

type storedMessage struct {
	ID          string
	MessageID   string
	ThreadID    string
	FromAddr    string
	FromName    string
	ToHdr       string
	CcHdr       string
	Subject     string
	References  string
	InReplyTo   string
	Text        string
	HTML        string
	Raw         []byte
	AttachCount int
	CreatedAt   string
}

func parseOneAddress(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("%w: empty address", ErrInvalid)
	}
	addr, err := mail.ParseAddress(raw)
	if err != nil {
		return "", fmt.Errorf("%w: invalid address %q", ErrInvalid, raw)
	}
	return strings.ToLower(addr.Address), nil
}

func parseAddressList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	list, err := mail.ParseAddressList(raw)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, a := range list {
		out = append(out, strings.ToLower(a.Address))
	}
	return out
}

func normalizeRecipients(to, cc, bcc []string) ([]string, []string, []string, []string, error) {
	var err error
	normalize := func(in []string) []string {
		seen := map[string]struct{}{}
		out := make([]string, 0, len(in))
		for _, raw := range in {
			for _, part := range strings.Split(raw, ",") {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				a, e := parseOneAddress(part)
				if e != nil {
					err = e
					return nil
				}
				if _, ok := seen[a]; ok {
					continue
				}
				seen[a] = struct{}{}
				out = append(out, a)
			}
		}
		return out
	}
	to = normalize(to)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	cc = normalize(cc)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	bcc = normalize(bcc)
	if err != nil {
		return nil, nil, nil, nil, err
	}

	// To wins over Cc, Cc over Bcc, across all three lists.
	seen := map[string]struct{}{}
	pick := func(in []string) []string {
		out := make([]string, 0, len(in))
		for _, a := range in {
			if _, ok := seen[a]; ok {
				continue
			}
			seen[a] = struct{}{}
			out = append(out, a)
		}
		return out
	}
	to = pick(to)
	cc = pick(cc)
	bcc = pick(bcc)

	all := make([]string, 0, len(to)+len(cc)+len(bcc))
	all = append(all, to...)
	all = append(all, cc...)
	all = append(all, bcc...)
	return to, cc, bcc, all, nil
}

func resolveActiveRecipients(tx *sql.Tx, addrs []string) (map[string]int64, error) {
	out := make(map[string]int64, len(addrs))
	if len(addrs) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(addrs))
	args := make([]any, len(addrs))
	for i, a := range addrs {
		placeholders[i] = "?"
		args[i] = a
	}
	rows, err := tx.Query(
		`SELECT id, email FROM ap_accounts WHERE disabled = 0 AND email IN (`+strings.Join(placeholders, ",")+`)`,
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var email string
		if err := rows.Scan(&id, &email); err != nil {
			return nil, err
		}
		out[email] = id
	}
	return out, rows.Err()
}

func requestHash(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hopCount(refs string) int { return strings.Count(refs, "<") }

func composeRaw(from Account, req SendRequest, msgID, inReply, refs, toHdr, ccHdr string) ([]byte, error) {
	b := enmime.Builder().
		From(from.DisplayName, from.Email).
		Subject(req.Subject).
		Header("Message-ID", "<"+msgID+">").
		Header("Date", time.Now().Format(time.RFC1123Z))
	if req.Text != "" {
		b = b.Text([]byte(req.Text))
	}
	if req.HTML != "" {
		b = b.HTML([]byte(req.HTML))
	}
	for _, a := range parseAddressList(toHdr) {
		b = b.To("", a)
	}
	for _, a := range parseAddressList(ccHdr) {
		b = b.CC("", a)
	}
	if inReply != "" {
		b = b.Header("In-Reply-To", inReply)
	}
	if refs != "" {
		b = b.Header("References", refs)
	}
	for _, att := range req.Attachments {
		data, err := base64.StdEncoding.DecodeString(att.ContentBase64)
		if err != nil {
			return nil, fmt.Errorf("%w: attachment %q is not valid base64", ErrInvalid, att.Filename)
		}
		ct := att.ContentType
		if strings.TrimSpace(ct) == "" {
			ct = "application/octet-stream"
		}
		fn := strings.TrimSpace(att.Filename)
		if fn == "" {
			fn = "attachment"
		}
		b = b.AddAttachment(data, ct, fn)
	}
	part, err := b.Build()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := part.Encode(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Send stores one message once and creates per-recipient mailbox records.
func (s *Store) Send(from Account, req SendRequest) (MessageSummary, error) {
	if from.Disabled {
		return MessageSummary{}, ErrForbidden
	}
	if !s.allowSend(from.ID) {
		return MessageSummary{}, ErrTooMany
	}

	to, cc, bcc, all, err := normalizeRecipients(req.To, req.Cc, req.Bcc)
	if err != nil {
		return MessageSummary{}, err
	}
	if len(to) == 0 {
		return MessageSummary{}, fmt.Errorf("%w: at least one To address is required", ErrInvalid)
	}
	if len(all) > maxRecipients {
		return MessageSummary{}, fmt.Errorf("%w: at most %d recipients", ErrInvalid, maxRecipients)
	}
	hash := requestHash(req)
	key := strings.TrimSpace(req.IdempotencyKey)

	s.sendMu.Lock()
	defer s.sendMu.Unlock()

	if key != "" {
		var h, mid string
		err := s.db.QueryRow(`SELECT request_hash, msg_id FROM ap_idempotency WHERE account_id = ? AND key = ?`, from.ID, key).Scan(&h, &mid)
		if err == nil {
			if h != hash {
				return MessageSummary{}, ErrConflict
			}
			return s.summaryByID(from, mid)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return MessageSummary{}, err
		}
	}

	var orig *storedMessage
	if strings.TrimSpace(req.InReplyTo) != "" {
		orig, err = s.getMessageForAccount(from, req.InReplyTo)
		if err != nil {
			return MessageSummary{}, err
		}
	}

	id, rfcID := newID()
	threadID := id
	inReply := ""
	refs := ""
	if orig != nil {
		threadID = orig.ThreadID
		inReply = "<" + orig.MessageID + ">"
		refs = strings.TrimSpace(orig.References + " " + inReply)
		if hopCount(refs) > maxHops {
			return MessageSummary{}, fmt.Errorf("%w: thread hop limit reached", ErrInvalid)
		}
	}

	toHdr := strings.Join(to, ", ")
	ccHdr := strings.Join(cc, ", ")
	raw, err := composeRaw(from, req, rfcID, inReply, refs, toHdr, ccHdr)
	if err != nil {
		return MessageSummary{}, err
	}

	text := req.Text
	html := req.HTML
	if env, perr := enmime.ReadEnvelope(bytes.NewReader(raw)); perr == nil {
		if text == "" {
			text = env.Text
		}
		if html == "" {
			html = env.HTML
		}
	}
	search := strings.ToLower(strings.Join([]string{req.Subject, from.Email, toHdr, ccHdr, text}, "\n"))
	created := now()

	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return MessageSummary{}, err
	}
	defer tx.Rollback()

	accounts, err := resolveActiveRecipients(tx, all)
	if err != nil {
		return MessageSummary{}, err
	}
	var unavailable []string
	for _, address := range all {
		if _, ok := accounts[address]; !ok {
			unavailable = append(unavailable, address)
		}
	}
	if len(unavailable) > 0 {
		return MessageSummary{}, fmt.Errorf("%w: unknown or disabled local recipients: %s", ErrInvalid, strings.Join(unavailable, ", "))
	}

	// One record per receiving account, To wins over Cc/Bcc.
	kindByAccount := make(map[int64]string)
	for _, a := range to {
		kindByAccount[accounts[a]] = "to"
	}
	for _, a := range cc {
		kindByAccount[accounts[a]] = "cc"
	}
	for _, a := range bcc {
		kindByAccount[accounts[a]] = "bcc"
	}

	if _, err := tx.Exec(
		`INSERT INTO ap_messages(id, message_id, thread_id, from_addr, from_name, to_hdr, cc_hdr, subject, raw, text_body, html_body, references_hdr, in_reply_to, search_text, size, attach_count, created_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, rfcID, threadID, from.Email, from.DisplayName, toHdr, ccHdr, req.Subject, raw, text, html, refs, inReply, search, len(raw), len(req.Attachments), created,
	); err != nil {
		return MessageSummary{}, err
	}
	for aid, kind := range kindByAccount {
		if _, err := tx.Exec(
			`INSERT INTO ap_recipients(msg_id, account_id, kind, folder, created_at) VALUES(?,?,?,?,?)`,
			id, aid, kind, "inbox", created,
		); err != nil {
			return MessageSummary{}, err
		}
	}
	if _, err := tx.Exec(
		`INSERT INTO ap_recipients(msg_id, account_id, kind, folder, created_at) VALUES(?,?,?,?,?)`,
		id, from.ID, "from", "sent", created,
	); err != nil {
		return MessageSummary{}, err
	}
	if key != "" {
		if _, err := tx.Exec(
			`INSERT INTO ap_idempotency(account_id, key, request_hash, msg_id, created_at) VALUES(?,?,?,?,?)`,
			from.ID, key, hash, id, created,
		); err != nil {
			return MessageSummary{}, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO ap_audit(ts, actor, action, detail) VALUES(?,?,?,?)`, created, from.Email, "message.send", id); err != nil {
		return MessageSummary{}, err
	}
	if err := tx.Commit(); err != nil {
		return MessageSummary{}, err
	}

	return s.summaryByID(from, id)
}

func (s *Store) getMessageForAccount(a Account, id string) (*storedMessage, error) {
	var m storedMessage
	err := s.db.QueryRow(
		`SELECT m.id, m.message_id, m.thread_id, m.from_addr, m.from_name, m.to_hdr, m.cc_hdr,
		        m.subject, m.references_hdr, m.in_reply_to, m.text_body, m.html_body, m.raw,
		        m.attach_count, m.created_at
		 FROM ap_messages m
		 JOIN ap_recipients r ON r.msg_id = m.id
		 WHERE m.id = ? AND r.account_id = ?
		 LIMIT 1`, id, a.ID,
	).Scan(&m.ID, &m.MessageID, &m.ThreadID, &m.FromAddr, &m.FromName, &m.ToHdr, &m.CcHdr,
		&m.Subject, &m.References, &m.InReplyTo, &m.Text, &m.HTML, &m.Raw, &m.AttachCount, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Store) summaryByID(a Account, id string) (MessageSummary, error) {
	m, err := s.getMessageForAccount(a, id)
	if err != nil {
		return MessageSummary{}, err
	}
	var readAt sql.NullString
	var folder string
	_ = s.db.QueryRow(`SELECT read_at, folder FROM ap_recipients WHERE msg_id = ? AND account_id = ? LIMIT 1`, id, a.ID).Scan(&readAt, &folder)
	return MessageSummary{
		ID:             m.ID,
		MessageID:      "<" + m.MessageID + ">",
		ThreadID:       m.ThreadID,
		From:           m.FromAddr,
		FromName:       m.FromName,
		To:             parseAddressList(m.ToHdr),
		Cc:             parseAddressList(m.CcHdr),
		Subject:        m.Subject,
		Date:           m.CreatedAt,
		Read:           readAt.Valid,
		Folder:         folder,
		HasAttachments: m.AttachCount > 0,
	}, nil
}

// Reply derives recipients from the original and sends in the same thread.
func (s *Store) Reply(a Account, id string, req SendRequest) (MessageSummary, error) {
	orig, err := s.getMessageForAccount(a, id)
	if err != nil {
		return MessageSummary{}, err
	}
	req.InReplyTo = id
	if len(req.To) == 0 {
		if orig.FromAddr != "" && orig.FromAddr != a.Email {
			req.To = []string{orig.FromAddr}
		}
		if req.ReplyAll {
			for _, addr := range append(parseAddressList(orig.ToHdr), parseAddressList(orig.CcHdr)...) {
				if addr != a.Email && addr != orig.FromAddr {
					req.Cc = append(req.Cc, addr)
				}
			}
		}
	}
	if len(req.To) == 0 {
		return MessageSummary{}, fmt.Errorf("%w: original has no reply address", ErrInvalid)
	}
	if req.Subject == "" {
		subj := orig.Subject
		if !strings.HasPrefix(strings.ToLower(subj), "re:") {
			subj = "Re: " + subj
		}
		req.Subject = subj
	}
	return s.Send(a, req)
}

// List returns a page of messages visible to a.
func (s *Store) List(a Account, opt ListOptions) ([]MessageSummary, int, error) {
	if opt.AccountEmail != "" && !strings.EqualFold(opt.AccountEmail, a.Email) {
		if a.Role != RoleAdmin {
			return nil, 0, ErrForbidden
		}
		target, err := s.GetAccountByEmail(opt.AccountEmail)
		if err != nil {
			return nil, 0, err
		}
		a = target
	}
	if opt.Limit <= 0 || opt.Limit > 200 {
		opt.Limit = 50
	}
	if opt.Offset < 0 {
		opt.Offset = 0
	}

	where := []string{"r.account_id = ?"}
	args := []any{a.ID}
	switch strings.ToLower(opt.Folder) {
	case "trash":
		where = append(where, "r.deleted_at IS NOT NULL")
	case "sent":
		where = append(where, "r.folder = 'sent'", "r.deleted_at IS NULL")
	default:
		where = append(where, "r.folder = 'inbox'", "r.deleted_at IS NULL")
	}
	if opt.Unread {
		where = append(where, "r.read_at IS NULL")
	}
	if q := strings.TrimSpace(opt.Query); q != "" {
		where = append(where, "m.search_text LIKE ?")
		args = append(args, "%"+strings.ToLower(q)+"%")
	}
	cond := strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRow(
		`SELECT COUNT(DISTINCT m.id) FROM ap_messages m JOIN ap_recipients r ON r.msg_id = m.id WHERE `+cond,
		args...,
	).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, opt.Limit, opt.Offset)
	rows, err := s.db.Query(
		`SELECT m.id, m.message_id, m.thread_id, m.from_addr, m.from_name, m.to_hdr, m.cc_hdr,
		        m.subject, m.created_at, m.attach_count, MAX(r.read_at), MAX(r.folder)
		 FROM ap_messages m JOIN ap_recipients r ON r.msg_id = m.id
		 WHERE `+cond+`
		 GROUP BY m.id
		 ORDER BY m.created_at DESC, m.id DESC
		 LIMIT ? OFFSET ?`, args...,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []MessageSummary
	for rows.Next() {
		m, err := scanMessageSummary(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, m)
	}
	return out, total, rows.Err()
}

func scanMessageSummary(rows *sql.Rows, extra ...any) (MessageSummary, error) {
	var m MessageSummary
	var readAt, folder sql.NullString
	var attach int
	var toHdr, ccHdr string
	dest := []any{&m.ID, &m.MessageID, &m.ThreadID, &m.From, &m.FromName, &toHdr, &ccHdr, &m.Subject, &m.Date, &attach, &readAt, &folder}
	if err := rows.Scan(append(dest, extra...)...); err != nil {
		return MessageSummary{}, err
	}
	m.MessageID = "<" + m.MessageID + ">"
	m.To = parseAddressList(toHdr)
	m.Cc = parseAddressList(ccHdr)
	m.Read = readAt.Valid
	m.Folder = folder.String
	m.HasAttachments = attach > 0
	return m, nil
}
