package main

import (
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"candle/lang"
)

// emailSettings is the SMTP account alert mail is sent through. It stays on
// this machine: never exported, never synced.
type emailSettings struct {
	Enabled  bool   `json:",omitempty"`
	Host     string `json:",omitempty"`
	Port     int    `json:",omitempty"`
	User     string `json:",omitempty"`
	Password string `json:",omitempty"`
	From     string `json:",omitempty"`
	To       string `json:",omitempty"`
}

func (e emailSettings) configured() bool {
	return e.Enabled && strings.TrimSpace(e.Host) != "" && strings.TrimSpace(e.To) != ""
}

func (e emailSettings) from() string {
	if f := strings.TrimSpace(e.From); f != "" {
		return f
	}
	return strings.TrimSpace(e.User)
}

// emailMessage builds one plain-text message with UTF-8 headers.
func emailMessage(from, to, subject, body string) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\n", from)
	fmt.Fprintf(&b, "To: %s\r\n", to)
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("UTF-8", subject))
	fmt.Fprintf(&b, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	fmt.Fprintf(&b, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(&b, "Content-Type: text/plain; charset=UTF-8\r\n")
	fmt.Fprintf(&b, "Content-Transfer-Encoding: base64\r\n\r\n")
	enc := base64.StdEncoding.EncodeToString([]byte(body))
	for len(enc) > 76 {
		b.WriteString(enc[:76])
		b.WriteString("\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc)
	b.WriteString("\r\n")
	return []byte(b.String())
}

// sendMail sends subject and body through e's SMTP server: implicit TLS on
// port 465, STARTTLS on any other port.
func sendMail(e emailSettings, subject, body string) error {
	host := strings.TrimSpace(e.Host)
	port := e.Port
	if port <= 0 {
		port = 465
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	from := e.from()
	if from == "" {
		return fmt.Errorf("SMTP 发件人为空")
	}
	to := strings.TrimSpace(e.To)
	var rcpts []string
	for _, r := range strings.Split(to, ",") {
		if r = strings.TrimSpace(r); r != "" {
			rcpts = append(rcpts, r)
		}
	}
	if len(rcpts) == 0 {
		return fmt.Errorf("SMTP 收件人为空")
	}
	tlsConfig := &tls.Config{ServerName: host}
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	var err error
	if port == 465 {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsConfig)
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return err
	}
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if port != 465 {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err = c.StartTLS(tlsConfig); err != nil {
				return err
			}
		}
	}
	if strings.TrimSpace(e.User) != "" {
		if ok, _ := c.Extension("AUTH"); ok {
			auth := smtp.PlainAuth("", strings.TrimSpace(e.User), e.Password, host)
			if err = c.Auth(auth); err != nil {
				return err
			}
		}
	}
	if err = c.Mail(from); err != nil {
		return err
	}
	for _, r := range rcpts {
		if err = c.Rcpt(r); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err = w.Write(emailMessage(from, strings.Join(rcpts, ", "), subject, body)); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// sendAlertEmail mails an alert's message when the user turned alert mail on.
func (a *application) sendAlertEmail(subject, body string) {
	e := a.set.Email
	if !e.configured() {
		return
	}
	mail := a.mailer
	if mail == nil {
		mail = sendMail
	}
	a.spawn(func() {
		err := mail(e, subject, body)
		if err != nil {
			a.post(func() { a.notify(lang.F("警报邮件没发出去：%s", err), "") })
		}
	})
}
