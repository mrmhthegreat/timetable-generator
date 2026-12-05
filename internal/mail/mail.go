// Package mail sends e-mail through any SMTP server (used for password reset links).
package mail

import (
	"crypto/tls"
	"fmt"
	"mime"
	"net"
	netmail "net/mail"
	"net/smtp"
	"os"
	"strconv"
	"strings"
	"time"
)

// Mailer sends plain-text messages.
type Mailer struct {
	Host, User, Pass, From string
	Port                   int
}

// FromEnv reads SMTP_HOST, SMTP_PORT (587), SMTP_USER, SMTP_PASS and SMTP_FROM.
// It returns nil, nil when SMTP_HOST is not set: e-mail is simply off.
func FromEnv() (*Mailer, error) {
	host := strings.TrimSpace(os.Getenv("SMTP_HOST"))
	if host == "" {
		return nil, nil
	}
	m := &Mailer{Host: host, Port: 587, User: os.Getenv("SMTP_USER"), Pass: os.Getenv("SMTP_PASS"), From: strings.TrimSpace(os.Getenv("SMTP_FROM"))}
	if p := strings.TrimSpace(os.Getenv("SMTP_PORT")); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n <= 0 || n > 65535 {
			return nil, fmt.Errorf("SMTP_PORT %q is not a valid port", p)
		}
		m.Port = n
	}
	if m.From == "" {
		return nil, fmt.Errorf("SMTP_FROM is required when SMTP_HOST is set, for example SMTP_FROM=\"Timetable <timetable@example.edu>\"")
	}
	if _, err := netmail.ParseAddress(m.From); err != nil {
		return nil, fmt.Errorf("SMTP_FROM %q is not a valid address", m.From)
	}
	return m, nil
}

// clean removes line breaks so a value can never add headers to the message.
func clean(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(strings.TrimSpace(s))
}

func buildMessage(from, to, subject, body string) []byte {
	var b strings.Builder
	b.WriteString("From: " + clean(from) + "\r\n")
	b.WriteString("To: " + clean(to) + "\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", clean(subject)) + "\r\n")
	b.WriteString("Date: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n")
	b.WriteString(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n"))
	return []byte(b.String())
}

// Send delivers one message. Port 465 uses TLS from the start; other ports
// upgrade with STARTTLS, which is required whenever a password is used.
func (m *Mailer) Send(to, subject, body string) error {
	fromAddr, err := netmail.ParseAddress(m.From)
	if err != nil {
		return err
	}
	toAddr, err := netmail.ParseAddress(to)
	if err != nil {
		return fmt.Errorf("bad recipient address")
	}
	addr := net.JoinHostPort(m.Host, strconv.Itoa(m.Port))
	d := &net.Dialer{Timeout: 15 * time.Second}
	tlsCfg := &tls.Config{ServerName: m.Host, MinVersion: tls.VersionTLS12}

	var c *smtp.Client
	if m.Port == 465 {
		conn, err := tls.DialWithDialer(d, "tcp", addr, tlsCfg)
		if err != nil {
			return err
		}
		if c, err = smtp.NewClient(conn, m.Host); err != nil {
			return err
		}
	} else {
		conn, err := d.Dial("tcp", addr)
		if err != nil {
			return err
		}
		if c, err = smtp.NewClient(conn, m.Host); err != nil {
			return err
		}
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(tlsCfg); err != nil {
				return err
			}
		} else if m.User != "" {
			return fmt.Errorf("the mail server does not offer STARTTLS, so the password would travel unprotected")
		}
	}
	defer c.Close()
	if m.User != "" {
		if err := c.Auth(smtp.PlainAuth("", m.User, m.Pass, m.Host)); err != nil {
			return err
		}
	}
	if err := c.Mail(fromAddr.Address); err != nil {
		return err
	}
	if err := c.Rcpt(toAddr.Address); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(buildMessage(m.From, toAddr.String(), subject, body)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
