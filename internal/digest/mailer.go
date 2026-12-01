package digest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wneessen/go-mail"
)

// SMTP describes the outgoing mail transport. It is deliberately plain: any
// server that speaks SMTP works, and no provider-specific option exists.
type SMTP struct {
	Host     string
	Port     int
	TLS      string // implicit | starttls | none
	Username string
	Password string
	From     string
	To       []string
	Timeout  time.Duration
}

// TLS modes.
const (
	TLSImplicit = "implicit"
	TLSStartTLS = "starttls"
	TLSNone     = "none"
)

// Mailer sends rendered messages.
type Mailer struct {
	cfg SMTP
}

// NewMailer validates the transport description and returns a sender.
func NewMailer(cfg SMTP) (*Mailer, error) {
	if cfg.Host == "" {
		return nil, errors.New("mailer: host is required")
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return nil, fmt.Errorf("mailer: port %d is out of range", cfg.Port)
	}
	switch cfg.TLS {
	case TLSImplicit, TLSStartTLS, TLSNone:
	default:
		return nil, fmt.Errorf("mailer: unknown tls mode %q", cfg.TLS)
	}
	if cfg.From == "" {
		return nil, errors.New("mailer: from is required")
	}
	if len(cfg.To) == 0 {
		return nil, errors.New("mailer: at least one recipient is required")
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	return &Mailer{cfg: cfg}, nil
}

// Send delivers one message. It returns only after the server accepted the
// message, which is what lets the caller mark events as delivered.
func (m *Mailer) Send(ctx context.Context, subject, html, text string) error {
	msg := mail.NewMsg()
	if err := msg.From(m.cfg.From); err != nil {
		return fmt.Errorf("mailer: sender %q: %w", m.cfg.From, err)
	}
	if err := msg.To(m.cfg.To...); err != nil {
		return fmt.Errorf("mailer: recipients: %w", err)
	}
	msg.Subject(subject)
	msg.SetBodyString(mail.TypeTextHTML, html)
	msg.AddAlternativeString(mail.TypeTextPlain, text)

	client, err := m.client()
	if err != nil {
		return err
	}
	defer client.Close()

	if err := client.DialAndSendWithContext(ctx, msg); err != nil {
		return fmt.Errorf("mailer: send: %w", err)
	}
	return nil
}

func (m *Mailer) client() (*mail.Client, error) {
	opts := []mail.Option{
		mail.WithPort(m.cfg.Port),
		mail.WithTimeout(m.cfg.Timeout),
	}

	switch m.cfg.TLS {
	case TLSImplicit:
		opts = append(opts, mail.WithSSL(), mail.WithSSLPort(true))
	case TLSStartTLS:
		opts = append(opts, mail.WithTLSPolicy(mail.TLSMandatory))
	case TLSNone:
		opts = append(opts, mail.WithTLSPolicy(mail.NoTLS))
	}

	if m.cfg.Username != "" {
		opts = append(opts,
			mail.WithSMTPAuth(mail.SMTPAuthPlain),
			mail.WithUsername(m.cfg.Username),
			mail.WithPassword(m.cfg.Password),
		)
	}

	client, err := mail.NewClient(m.cfg.Host, opts...)
	if err != nil {
		return nil, fmt.Errorf("mailer: client: %w", err)
	}
	return client, nil
}

// ParseRecipients splits a comma separated recipient list, dropping blanks. It
// exists so a config value and an environment variable behave the same way.
func ParseRecipients(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
