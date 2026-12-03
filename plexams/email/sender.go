package email

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/wneessen/go-mail"
)

// SMTPConfig holds everything the Sender needs: the SMTP server credentials, the dry-run
// and Cc/Reply-To addresses, and the planner identity used as From / fallback recipient.
type SMTPConfig struct {
	Server   string
	Port     int
	Username string
	Password string
	// Hostname is the fully-qualified name of the sending host, used for the SMTP HELO/EHLO
	// greeting and as the Message-ID domain. Without it go-mail derives both from
	// os.Hostname() (e.g. "docker-desktop" in a container), which strict mail servers reject
	// (554 5.7.1). Empty falls back to defaultMailHostname.
	Hostname string
	// TestMail receives all dry-run sends (run == false); falls back to PlanerEmail.
	TestMail string
	// CC is added to the Cc of every real send (a shared/filterable mailbox).
	CC string
	// ReplyMail is the Reply-To for mails answerable by email; falls back to PlanerEmail.
	ReplyMail string
	// NoreplyMail is the config-level Reply-To address for JIRA-only mails; when both it
	// and the planner override are empty, effectiveNoreplyMail falls back to
	// defaultNoreplyMail.
	NoreplyMail string
	// NoreplyName is the config-level display name for the JIRA-only Reply-To; when both it
	// and the planner override are empty, effectiveNoreplyName falls back to
	// defaultNoreplyName.
	NoreplyName string
	// FromAddress, when set, is the address used in the From header — the account mails are
	// sent AS. Use it when the SMTP server only allows sending as the authenticated account
	// (e.g. a shared noreply@hm.edu that lacks "Send-As" for the planner): the From address
	// becomes this account while the planner's NAME stays the From display name and the
	// planner's address becomes the Reply-To. Empty falls back to EnvelopeFrom, then the
	// planner email (legacy: From = planner).
	FromAddress string
	// EnvelopeFrom, when set, is the SMTP envelope sender (MAIL FROM / Return-Path). It is
	// usually the same shared account as FromAddress. Empty falls back to FromAddress; if
	// both are empty go-mail uses the From header as the envelope sender.
	EnvelopeFrom string
	PlanerName   string
	PlanerEmail  string
}

// Attachment is a library-neutral mail attachment, so callers do not depend on the
// concrete mail library (the go-mail dependency stays confined to this package).
type Attachment struct {
	Filename    string
	ContentType string
	Content     []byte
}

// Hard-coded fallbacks for the JIRA-only Reply-To when neither a planner override nor a
// config value is set.
const (
	defaultNoreplyMail = "noreply+plexams@hm.edu"
	defaultNoreplyName = "Prüfungsplanung FK07 (NOREPLY)"
	// systemFromName is the From display name for automated system mails (e.g. the nightly
	// auto-sync report). They are sent as "Plexams <noreply>" — not as the planner — and
	// carry no Reply-To, since the mailbox is unattended.
	systemFromName = "Plexams"
	// defaultMailHostname is the FQDN used for the HELO/EHLO greeting and the Message-ID
	// domain when SMTPConfig.Hostname is empty (this is the host plexams runs on).
	defaultMailHostname = "plexams.cs.hm.edu"
)

// Sender sends mails over SMTP and supports a dry-run collector that bundles a whole batch
// into one summary mail of .eml attachments.
type Sender struct {
	cfg       SMTPConfig
	collector *mailCollector
	// Planner-level overrides for the sender identity (set via SetPlaner, empty = use the
	// config value / derived default). Kept separate from cfg so the config values remain
	// the middle fallback tier below the planner override.
	planerTestMail    string
	planerCC          string
	planerNoreplyMail string
	planerNoreplyName string
	// dryRunOverride, when set, redirects dry-run sends for this session only (not
	// persisted); set/cleared from the Probeläufe page via SetDryRunOverride/ResetDryRunOverride.
	dryRunOverride string
	// dialContext replaces the network dial in tests; nil uses go-mail's own dialer.
	dialContext mail.DialContextFunc
}

// NewSender builds a Sender for the given SMTP configuration.
func NewSender(cfg SMTPConfig) *Sender { return &Sender{cfg: cfg} }

// SetPlaner updates the From identity and the planner-level sender overrides (dry-run
// recipient, Cc, noreply address/name). The Sender caches its own copy of the planner, so
// callers must call this whenever the running planner changes (read from the DB, edited in
// the GUI) — otherwise the From address stays stale/empty. Empty override values fall back
// to the config value and then the derived default (see the Effective* methods).
func (s *Sender) SetPlaner(name, email, testMail, cc, noreplyMail, noreplyName string) {
	s.cfg.PlanerName = name
	s.cfg.PlanerEmail = email
	s.planerTestMail = strings.TrimSpace(testMail)
	s.planerCC = strings.TrimSpace(cc)
	s.planerNoreplyMail = strings.TrimSpace(noreplyMail)
	s.planerNoreplyName = strings.TrimSpace(noreplyName)
}

// mailHostname is the FQDN used for the HELO/EHLO greeting and the Message-ID domain:
// the configured hostname, or defaultMailHostname.
func (s *Sender) mailHostname() string {
	return firstNonEmpty(s.cfg.Hostname, defaultMailHostname)
}

// fromAddress is the address in the From header: the configured send-as account, else the
// envelope sender, else the planner email (legacy From = planner).
func (s *Sender) fromAddress() string {
	return firstNonEmpty(s.cfg.FromAddress, s.cfg.EnvelopeFrom, s.cfg.PlanerEmail)
}

// envelopeSender is the SMTP envelope sender (MAIL FROM): the configured EnvelopeFrom, else
// the send-as account. Empty means let go-mail use the From header.
func (s *Sender) envelopeSender() string {
	return firstNonEmpty(s.cfg.EnvelopeFrom, s.cfg.FromAddress)
}

// DefaultMail is the derived default for the dry-run recipient and Cc: the planner email
// with a +plexams tag (oliver.braun@hm.edu → oliver.braun+plexams@hm.edu). Empty when no
// valid planner email is set.
func (s *Sender) DefaultMail() string { return plusPlexams(s.cfg.PlanerEmail) }

// EffectiveTestMail is the address dry-run sends go to: planner override → config → DefaultMail.
func (s *Sender) EffectiveTestMail() string {
	return firstNonEmpty(s.planerTestMail, s.cfg.TestMail, s.DefaultMail())
}

// EffectiveCc is the Cc added to every real send: planner override → config → DefaultMail.
func (s *Sender) EffectiveCc() string {
	return firstNonEmpty(s.planerCC, s.cfg.CC, s.DefaultMail())
}

// EffectiveNoreplyMail is the JIRA-only Reply-To address: planner override → config → default.
func (s *Sender) EffectiveNoreplyMail() string {
	return firstNonEmpty(s.planerNoreplyMail, s.cfg.NoreplyMail, defaultNoreplyMail)
}

// EffectiveNoreplyName is the JIRA-only Reply-To display name: planner override → config → default.
func (s *Sender) EffectiveNoreplyName() string {
	return firstNonEmpty(s.planerNoreplyName, s.cfg.NoreplyName, defaultNoreplyName)
}

// SetDryRunOverride redirects dry-run sends to email for this session only; an empty/blank
// email clears the override (same as ResetDryRunOverride).
func (s *Sender) SetDryRunOverride(email string) { s.dryRunOverride = strings.TrimSpace(email) }

// ResetDryRunOverride clears the session dry-run override, restoring the configured default.
func (s *Sender) ResetDryRunOverride() { s.dryRunOverride = "" }

// DryRunOverride returns the active session override and whether one is set.
func (s *Sender) DryRunOverride() (string, bool) {
	return s.dryRunOverride, s.dryRunOverride != ""
}

// newClient builds an SMTP client. STARTTLS is mandatory; the server certificate is not
// verified (internal/self-signed cert).
func (s *Sender) newClient() (*mail.Client, error) {
	opts := []mail.Option{
		mail.WithPort(s.cfg.Port),
		mail.WithHELO(s.mailHostname()),
		mail.WithSMTPAuth(mail.SMTPAuthPlain),
		mail.WithUsername(s.cfg.Username),
		mail.WithPassword(s.cfg.Password),
		mail.WithTLSPolicy(mail.TLSMandatory),
		mail.WithTLSConfig(&tls.Config{
			InsecureSkipVerify: true, //nolint:gosec // server uses a self-signed/internal cert
			ServerName:         s.cfg.Server,
		}),
	}
	if s.dialContext != nil {
		opts = append(opts, mail.WithDialContextFunc(s.dialContext))
	}
	return mail.NewClient(s.cfg.Server, opts...)
}

// buildMsg assembles a go-mail message. From = the send-as account (FromAddress →
// EnvelopeFrom → planner) with the planner's NAME as display name; the planner's address is
// the non-JIRA Reply-To. Envelope-From and Reply-To (JIRA vs. not) follow the config.
func (s *Sender) buildMsg(to, cc []string, subject string, text, html []byte, attachments []*Attachment, jira, system bool) (*mail.Msg, error) {
	msg := mail.NewMsg()
	if system {
		// Automated system mail: From "Plexams <noreply>", no planner required, no Reply-To
		// (set below). The unattended noreply mailbox is the sender identity.
		if err := msg.FromFormat(systemFromName, s.EffectiveNoreplyMail()); err != nil {
			return nil, fmt.Errorf("invalid system From %q <%s>: %w", systemFromName, s.EffectiveNoreplyMail(), err)
		}
	} else {
		if strings.TrimSpace(s.cfg.PlanerEmail) == "" {
			return nil, apierr.New(apierr.CodeInvalidInput, "Es ist kein Planer eingetragen, deshalb fehlt der Absender. "+
				"Unter „Semester-Konfiguration“ Name und E-Mail des Planers eintragen.")
		}
		// From is the send-as account with the planner's name; sending as a shared account (e.g.
		// noreply@hm.edu) is required by servers that forbid From ≠ authenticated user. The
		// planner stays reachable via Reply-To (set below).
		if err := msg.FromFormat(s.cfg.PlanerName, s.fromAddress()); err != nil {
			return nil, apierr.Newf(apierr.CodeInvalidInput, "Der Absender „%s <%s>“ ist keine gültige E-Mail-Adresse. Unter „Semester-Konfiguration“ die Angaben des Planers prüfen.", s.cfg.PlanerName, s.fromAddress())
		}
	}
	// Explicit envelope sender (MAIL FROM / Return-Path). go-mail's GetSender prefers
	// HeaderEnvelopeFrom and only falls back to From when it is unset.
	if env := s.envelopeSender(); env != "" {
		if err := msg.EnvelopeFrom(env); err != nil {
			return nil, fmt.Errorf("invalid Envelope-From address %q: %w", env, err)
		}
	}
	// Set the Message-ID with a real FQDN domain. Otherwise go-mail derives it from
	// os.Hostname() (e.g. "docker-desktop" in a container), which strict mail servers reject
	// with 554 5.7.1 ("does not meet our delivery requirements").
	msg.SetMessageIDWithValue(newMessageID(s.mailHostname()))
	if err := msg.To(to...); err != nil {
		return nil, apierr.Newf(apierr.CodeInvalidInput, "Unter den Empfängern ist keine gültige E-Mail-Adresse: %s. Die Adresse in den Stammdaten bzw. in der Semester-Konfiguration korrigieren.", strings.Join(to, ", "))
	}
	if len(cc) > 0 {
		if err := msg.Cc(cc...); err != nil {
			return nil, apierr.Newf(apierr.CodeInvalidInput, "Unter den Cc-Adressen ist keine gültige E-Mail-Adresse: %s. Unter „Semester-Konfiguration“ die Cc-Adresse prüfen.", strings.Join(cc, ", "))
		}
	}
	// System mails carry no Reply-To (unattended mailbox). Otherwise JIRA-answered mails get
	// the noreply address with its display name; other mails a plain Reply-To (planner/reply
	// address, no name).
	switch {
	case system:
		// no Reply-To
	case jira:
		if err := msg.ReplyToFormat(s.EffectiveNoreplyName(), s.EffectiveNoreplyMail()); err != nil {
			return nil, apierr.Newf(apierr.CodeInvalidInput, "Die Antwortadresse für Jira-Mails „%s <%s>“ ist ungültig. Unter „Semester-Konfiguration“ prüfen.", s.EffectiveNoreplyName(), s.EffectiveNoreplyMail())
		}
	default:
		if err := msg.ReplyTo(s.nonJiraReplyTo()); err != nil {
			return nil, apierr.New(apierr.CodeInvalidInput, "Die Antwortadresse ist keine gültige E-Mail-Adresse. Unter „Semester-Konfiguration“ die E-Mail des Planers prüfen.")
		}
	}
	msg.Subject(subject)
	msg.SetBodyString(mail.TypeTextPlain, string(text))
	if len(html) > 0 {
		msg.AddAlternativeString(mail.TypeTextHTML, string(html))
	}
	for _, a := range attachments {
		if a == nil {
			continue
		}
		opts := []mail.FileOption{mail.WithFileContentType(mail.ContentType(a.ContentType))}
		// A message/rfc822 part (a nested .eml) must NOT be base64-encoded (RFC 2046
		// §5.2.1); Apple Mail refuses to open it otherwise. Write it raw (8bit); the
		// message go-mail renders is already 7-bit clean, so 8bit is safe.
		if strings.HasPrefix(a.ContentType, "message/rfc822") {
			opts = append(opts, mail.WithFileEncoding(mail.NoEncoding))
		}
		if err := msg.AttachReader(a.Filename, bytes.NewReader(a.Content), opts...); err != nil {
			return nil, fmt.Errorf("Der Anhang „%s“ ließ sich nicht anfügen: %w", a.Filename, err)
		}
	}
	return msg, nil
}

// SendTest sends a fixed test mail to the planner (SMTP smoke test).
func (s *Sender) SendTest() error {
	msg, err := s.buildMsg([]string{s.cfg.PlanerEmail}, nil, "Awesome Subject",
		[]byte("Text Body is, of course, supported!"),
		[]byte("<h1>Fancy HTML is supported, too!</h1>"), nil, false, false)
	if err != nil {
		return err
	}
	client, err := s.newClient()
	if err != nil {
		return err
	}
	return dialAndSend(context.Background(), client, interactiveDialRetryDelays, msg)
}

// DryRunRecipient is the address all dry-run mails go to: the session override (if set),
// otherwise the effective test mail (planner override → config → derived default).
func (s *Sender) DryRunRecipient() string {
	return firstNonEmpty(s.dryRunOverride, s.EffectiveTestMail())
}

// RecipientInfo describes a send for progress/log output; on a dry run it makes explicit
// that the mail went to the dry-run address only and lists who it would have reached.
func (s *Sender) RecipientInfo(run bool, recipients ...string) string {
	if run {
		return strings.Join(recipients, ", ")
	}
	return fmt.Sprintf("PROBEVERSAND an %s (echte Empfänger wären: %s)", s.DryRunRecipient(), strings.Join(recipients, ", "))
}

// nonJiraReplyTo is the Reply-To for mails answerable by email: the reply address, falling
// back to the planner.
func (s *Sender) nonJiraReplyTo() string {
	return firstNonEmpty(s.cfg.ReplyMail, s.cfg.PlanerEmail)
}

// Send sends one mail. jira == true marks a mail answered via JIRA (Reply-To = noreply).
// On a real send the configured Cc is added. With a dry run (run == false): if a collector
// is active the mail is captured as .eml, otherwise it goes to the dry-run address with the
// real recipients prefixed into the subject.
func (s *Sender) Send(run bool, to, cc []string, subject string, text, html []byte, attachments []*Attachment, jira bool) error {
	return s.send(run, to, cc, subject, text, html, attachments, jira, true, false)
}

// SendSystem sends an automated system mail (e.g. the nightly auto-sync report): From is
// "Plexams <noreply>" (not the planner), there is no Reply-To (unattended mailbox), and the
// configured Cc is never added. Dry-run behaves like the other sends.
func (s *Sender) SendSystem(run bool, to []string, subject string, text, html []byte, attachments []*Attachment) error {
	return s.send(run, to, nil, subject, text, html, attachments, false, false, true)
}

func (s *Sender) send(run bool, to, cc []string, subject string, text, html []byte, attachments []*Attachment, jira bool, includeConfiguredCc, system bool) error {
	realCc := append([]string{}, cc...)
	if includeConfiguredCc {
		if effCc := s.EffectiveCc(); effCc != "" {
			realCc = append(realCc, effCc)
		}
	}

	if !run && s.collector != nil {
		msg, err := s.buildMsg(to, realCc, subject, text, html, attachments, jira, system)
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		if _, err := msg.WriteTo(&buf); err != nil {
			return fmt.Errorf("cannot render mail to .eml: %w", err)
		}
		s.collector.add(to, realCc, subject, buf.Bytes())
		return nil
	}

	actualTo, actualCc := to, realCc
	if !run {
		parts := make([]string, 0, 2)
		if len(to) > 0 {
			parts = append(parts, "An: "+strings.Join(to, ", "))
		}
		if len(realCc) > 0 {
			parts = append(parts, "Cc: "+strings.Join(realCc, ", "))
		}
		if len(parts) > 0 {
			subject = fmt.Sprintf("[Probeversand → %s] %s", strings.Join(parts, " | "), subject)
		} else {
			subject = fmt.Sprintf("[Probeversand] %s", subject)
		}
		actualTo = []string{s.DryRunRecipient()}
		actualCc = nil
	}

	msg, err := s.buildMsg(actualTo, actualCc, subject, text, html, attachments, jira, system)
	if err != nil {
		return err
	}
	client, err := s.newClient()
	if err != nil {
		return err
	}
	delays := interactiveDialRetryDelays
	if system {
		delays = systemDialRetryDelays
	}
	return dialAndSend(context.Background(), client, delays, msg)
}

// collectedMail is one mail captured during a bundled dry-run.
type collectedMail struct {
	to      []string
	cc      []string
	subject string
	eml     []byte
}

type mailCollector struct {
	mails []collectedMail
}

func (c *mailCollector) add(to, cc []string, subject string, eml []byte) {
	c.mails = append(c.mails, collectedMail{to: to, cc: cc, subject: subject, eml: eml})
}

// BeginCollection starts capturing dry-run mails (replacing any stale collector). Pair
// every call with FlushCollection.
func (s *Sender) BeginCollection() { s.collector = &mailCollector{} }

// Limits for one bundled dry-run mail. A single mail carrying a whole batch (100+ nested
// .eml, each with CSV attachments) is accepted by the SMTP server but never delivered, so
// the batch is split into several mails.
const (
	maxBundleMails = 20
	maxBundleBytes = 5 << 20 // 5 MiB of rendered .eml per bundle
)

// chunkMails splits mails into consecutive bundles of at most maxMails mails and, where
// possible, at most maxBytes of .eml content. A single mail larger than maxBytes gets a
// bundle of its own.
func chunkMails(mails []collectedMail, maxMails, maxBytes int) [][]collectedMail {
	var chunks [][]collectedMail
	var cur []collectedMail
	size := 0
	for _, m := range mails {
		if len(cur) > 0 && (len(cur) >= maxMails || size+len(m.eml) > maxBytes) {
			chunks = append(chunks, cur)
			cur, size = nil, 0
		}
		cur = append(cur, m)
		size += len(m.eml)
	}
	if len(cur) > 0 {
		chunks = append(chunks, cur)
	}
	return chunks
}

// FlushCollection sends the captured dry-run mails to the dry-run address, bundled into
// mails of at most maxBundleMails .eml attachments each, then clears the collector. Returns
// the number of captured mails, the number of bundle mails sent and the recipient. A no-op
// (count 0) when no collector is active or nothing was captured.
func (s *Sender) FlushCollection() (int, int, string, error) {
	collector := s.collector
	s.collector = nil
	if collector == nil || len(collector.mails) == 0 {
		return 0, 0, "", nil
	}

	recipient := s.DryRunRecipient()
	total := len(collector.mails)
	chunks := chunkMails(collector.mails, maxBundleMails, maxBundleBytes)
	offset := 0
	for part, chunk := range chunks {
		attachments := make([]*Attachment, 0, len(chunk))
		var list strings.Builder
		for j, m := range chunk {
			i := offset + j
			fmt.Fprintf(&list, "%3d. An: %s", i+1, strings.Join(m.to, ", "))
			if len(m.cc) > 0 {
				list.WriteString(" | Cc: " + strings.Join(m.cc, ", "))
			}
			list.WriteString("\n     " + m.subject + "\n")
			attachments = append(attachments, &Attachment{
				Filename:    fmt.Sprintf("%03d_%s.eml", i+1, sanitizeFilename(firstOr(m.to, "mail"))),
				ContentType: "message/rfc822",
				Content:     m.eml,
			})
		}

		subject := fmt.Sprintf("[Probeversand] %d E-Mails als .eml-Anhänge", total)
		if len(chunks) > 1 {
			subject = fmt.Sprintf("[Probeversand %d/%d] E-Mails %d–%d von %d als .eml-Anhänge",
				part+1, len(chunks), offset+1, offset+len(chunk), total)
		}
		text := fmt.Sprintf("Gebündelter Probeversand: %d von %d E-Mails sind hier als .eml angehängt "+
			"(je Anhang öffnet sich als echte E-Mail mit den tatsächlichen Empfängern).\n\n%s",
			len(chunk), total, list.String())

		msg, err := s.buildMsg([]string{recipient}, nil, subject, []byte(text), nil, attachments, false, false)
		if err != nil {
			return 0, part, "", err
		}
		client, err := s.newClient()
		if err != nil {
			return 0, part, "", err
		}
		if err := dialAndSend(context.Background(), client, interactiveDialRetryDelays, msg); err != nil {
			return 0, part, "", fmt.Errorf("cannot send bundled dry-run mail %d/%d: %w", part+1, len(chunks), err)
		}
		offset += len(chunk)
	}
	return total, len(chunks), recipient, nil
}

// firstNonEmpty returns the first argument that is non-empty after trimming, trimmed; or ""
// when all are blank. Used for the override → config → default fallback chains.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

// newMessageID builds an RFC 5322 Message-ID value ("<random@host>", without the angle
// brackets go-mail adds) using a cryptographically random local part and the given host.
func newMessageID(host string) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand.Read effectively never fails
	return hex.EncodeToString(b) + "@" + host
}

// plusPlexams inserts a +plexams tag into the local part of an email address
// (oliver.braun@hm.edu → oliver.braun+plexams@hm.edu). Any existing +tag is replaced. It
// returns the input unchanged when it is not a plausible addr (empty local part or domain).
func plusPlexams(email string) string {
	email = strings.TrimSpace(email)
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" || domain == "" {
		return email
	}
	if base, _, has := strings.Cut(local, "+"); has {
		local = base
	}
	return local + "+plexams@" + domain
}

// firstOr returns the first non-empty element of s, or def when there is none.
func firstOr(s []string, def string) string {
	if len(s) > 0 && s[0] != "" {
		return s[0]
	}
	return def
}

// sanitizeFilename keeps a string safe for use as a file name.
func sanitizeFilename(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.', r == '@':
			return r
		default:
			return '_'
		}
	}, s)
}
