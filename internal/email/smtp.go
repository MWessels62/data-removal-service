package email

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"fmt"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/oauth"
)

type SMTPSender struct {
	config config.SMTPConfig
	from   string
}

func NewSMTPSender(cfg config.SMTPConfig, from string) *SMTPSender {
	return &SMTPSender{config: cfg, from: from}
}

func (s *SMTPSender) Send(ctx context.Context, msg Message) Result {
	if err := validateMessage(msg); err != nil {
		return Result{Success: false, Error: err}
	}
	// Reject headers with CRLF to prevent injection
	if strings.ContainsAny(msg.Subject, "\r\n") || strings.ContainsAny(msg.ReplyTo, "\r\n") {
		return Result{Success: false, Error: fmt.Errorf("subject contains invalid characters")}
	}

	addr := fmt.Sprintf("%s:%d", s.config.Host, s.config.Port)

	// Our own Message-ID, so the one recorded in history is the one the
	// broker actually receives (and quotes back in In-Reply-To).
	domain := "localhost"
	if from, err := mail.ParseAddress(msg.From); err == nil {
		domain = from.Address[strings.LastIndex(from.Address, "@")+1:]
	}
	messageID := "<" + rand.Text() + "@" + domain + ">"

	var message strings.Builder
	fmt.Fprintf(&message, "Message-ID: %s\r\n", messageID)
	fmt.Fprintf(&message, "From: %s\r\n", msg.From)
	fmt.Fprintf(&message, "To: %s\r\n", msg.To)
	if msg.ReplyTo != "" {
		fmt.Fprintf(&message, "Reply-To: %s\r\n", msg.ReplyTo)
	}
	fmt.Fprintf(&message, "Subject: %s\r\n", msg.Subject)
	message.WriteString("MIME-Version: 1.0\r\n")
	if msg.HTML == "" {
		message.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
		message.WriteString("\r\n")
		message.WriteString(msg.Body)
	} else if err := writeAlternative(&message, msg.Body, msg.HTML); err != nil {
		return Result{Success: false, Error: err}
	}

	var auth smtp.Auth
	if s.config.TLS() {
		password, err := config.Reveal(s.config.Password)
		if err != nil {
			return Result{Success: false, Error: err}
		}
		if s.config.Auth == config.AuthOAuth2 {
			token, err := oauth.AccessFor(ctx, config.OAuthClientID(s.config.ClientID), password)
			if err != nil {
				return Result{Success: false, Error: err}
			}
			auth = oauth.SMTPAuth(s.config.Username, token)
		} else {
			auth = smtp.PlainAuth("", s.config.Username, password, s.config.Host)
		}
	} else if s.config.Username != "" {
		return Result{Success: false, Error: fmt.Errorf("SMTP auth requires TLS")}
	}

	var err error
	if s.config.TLS() {
		err = s.send(ctx, addr, auth, msg.From, msg.To, []byte(message.String()), true)
	} else {
		err = s.send(ctx, addr, nil, msg.From, msg.To, []byte(message.String()), false)
	}
	if err != nil {
		return Result{Success: false, Error: sanitizeSMTPError(err)}
	}

	return Result{
		Success:   true,
		MessageID: messageID,
	}
}

// writeAlternative writes a multipart/alternative body: the plain text
// first, then the HTML that mail apps prefer when they can show it. Both are
// quoted-printable, which keeps long HTML lines inside SMTP's line limit.
func writeAlternative(w *strings.Builder, text, html string) error {
	mw := multipart.NewWriter(w)
	fmt.Fprintf(w, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", mw.Boundary())
	for _, part := range []struct{ kind, body string }{{"text/plain", text}, {"text/html", html}} {
		pw, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.kind + "; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return err
		}
		qp := quotedprintable.NewWriter(pw)
		if _, err := qp.Write([]byte(part.body)); err != nil {
			return err
		}
		if err := qp.Close(); err != nil {
			return err
		}
	}
	return mw.Close()
}

func sanitizeSMTPError(err error) error {
	s := strings.ToLower(err.Error())
	if strings.Contains(s, "auth") {
		return fmt.Errorf("SMTP authentication failed")
	}
	if strings.Contains(s, "certificate") {
		return fmt.Errorf("TLS certificate error")
	}
	// "actively refused" is how Windows words the same error.
	if strings.Contains(s, "connection refused") || strings.Contains(s, "actively refused") {
		return fmt.Errorf("could not connect to the SMTP server (wrong host/port, or a local bridge like Proton Mail Bridge isn't running)")
	}
	if strings.Contains(s, "starttls") {
		return fmt.Errorf("SMTP server does not support STARTTLS on this port")
	}
	return fmt.Errorf("SMTP error: check your configuration")
}

// connect dials and secures the connection (TLS from the first byte on 465,
// else mandatory STARTTLS). net/smtp has no context support, so a silent
// server would hang forever and ignore timeouts and Cancel; closing the conn
// on ctx.Done unblocks its reads and writes. stop must be called when done.
func (s *SMTPSender) connect(ctx context.Context, addr string, useTLS bool) (client *smtp.Client, stop func(), err error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, fmt.Errorf("connection failed: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close() // unblocks any in-flight Read/Write below
		case <-done:
		}
	}()
	stop = func() { close(done) }

	// 465 is TLS from the first byte; any other port upgrades with STARTTLS.
	implicit := useTLS && config.ImplicitTLS(s.config.Port)
	smtpConn := conn
	if implicit {
		tlsConn := tls.Client(conn, config.TLSFor(s.config.Host))
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			stop()
			return nil, nil, fmt.Errorf("TLS handshake failed: %w", err)
		}
		smtpConn = tlsConn
	}

	client, err = smtp.NewClient(smtpConn, s.config.Host)
	if err != nil {
		_ = smtpConn.Close()
		stop()
		return nil, nil, fmt.Errorf("SMTP client creation failed: %w", err)
	}

	if useTLS && !implicit {
		// Required, never opportunistic: auth must not go out in plaintext.
		if ok, _ := client.Extension("STARTTLS"); !ok {
			_ = client.Close()
			stop()
			return nil, nil, fmt.Errorf("server does not offer STARTTLS on port %d", s.config.Port)
		}
		if err := client.StartTLS(config.TLSFor(s.config.Host)); err != nil {
			_ = client.Close()
			stop()
			return nil, nil, fmt.Errorf("STARTTLS failed: %w", err)
		}
	}
	return client, stop, nil
}

// VerifyLogin connects and authenticates without sending anything, so setup
// can tell a bad login from a working one. The error keeps the server's own
// words (unlike Send's sanitized one) because the caller shows it to the
// person who just set the account up.
func (s *SMTPSender) VerifyLogin(ctx context.Context) error {
	if !s.config.TLS() {
		return fmt.Errorf("SMTP login needs TLS")
	}
	password, err := config.Reveal(s.config.Password)
	if err != nil {
		return err
	}
	var auth smtp.Auth
	if s.config.Auth == config.AuthOAuth2 {
		token, err := oauth.AccessFor(ctx, config.OAuthClientID(s.config.ClientID), password)
		if err != nil {
			return err
		}
		auth = oauth.SMTPAuth(s.config.Username, token)
	} else {
		auth = smtp.PlainAuth("", s.config.Username, password, s.config.Host)
	}
	client, stop, err := s.connect(ctx, fmt.Sprintf("%s:%d", s.config.Host, s.config.Port), true)
	if err != nil {
		return err
	}
	defer stop()
	defer func() { _ = client.Close() }()
	if err := client.Auth(auth); err != nil {
		return err
	}
	return client.Quit()
}

// send runs the SMTP transaction under ctx.
func (s *SMTPSender) send(ctx context.Context, addr string, auth smtp.Auth, from, to string, msg []byte, useTLS bool) error {
	client, stop, err := s.connect(ctx, addr, useTLS)
	if err != nil {
		return err
	}
	defer stop()
	defer func() { _ = client.Close() }()

	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("authentication failed: %w", err)
		}
	}
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("sender rejected: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("recipient rejected: %w", err)
	}

	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("data command failed: %w", err)
	}
	if _, err = w.Write(msg); err != nil {
		return fmt.Errorf("message write failed: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("message finalization failed: %w", err)
	}
	return client.Quit()
}
