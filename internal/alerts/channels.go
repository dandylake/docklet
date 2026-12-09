package alerts

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Channel kinds.
const (
	Ntfy    = "ntfy"
	Discord = "discord"
	Email   = "email"
	Webhook = "webhook"
)

// ChannelKinds are the channels, in the board's order.
var ChannelKinds = []string{Ntfy, Discord, Email, Webhook}

// HTTPClient sends channel requests; tests replace it.
var HTTPClient = &http.Client{Timeout: 15 * time.Second}

// Abs makes an alert's link absolute with the panel's public URL; empty when
// there's none.
type Abs func(path string) string

// CheckChannel validates a channel's settings before they're saved.
func CheckChannel(ch Channel) error {
	get := func(k string) string { return strings.TrimSpace(ch.Settings[k]) }
	switch ch.Kind {
	case Ntfy:
		return httpURL(get("url"), "the topic URL")
	case Discord:
		if ch.Secret == "" {
			return nil // keeping the saved webhook
		}
		u, err := url.Parse(ch.Secret)
		if err != nil || u.Scheme != "https" || !strings.Contains(u.Path, "/api/webhooks/") {
			return errors.New("paste the channel's webhook URL from Discord (Edit channel › Integrations › Webhooks)")
		}
	case Email:
		if get("host") == "" {
			return errors.New("the SMTP server is missing")
		}
		if p, err := strconv.Atoi(get("port")); err != nil || p < 1 || p > 65535 {
			return errors.New("the port should be a number like 587")
		}
		if _, err := mail.ParseAddress(get("from")); err != nil {
			return errors.New("the From address doesn't look like an email address")
		}
		for _, to := range strings.Split(get("to"), ",") {
			if _, err := mail.ParseAddress(strings.TrimSpace(to)); err != nil {
				return errors.New("the To address doesn't look like an email address")
			}
		}
	case Webhook:
		return httpURL(get("url"), "the URL")
	default:
		return errors.New("no such channel")
	}
	return nil
}

func httpURL(s, what string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s should start with https://", what)
	}
	return nil
}

// Summary is what the channel's card shows: ntfy.sh/docklet-homelab-7f3a.
func Summary(ch Channel) string {
	switch ch.Kind {
	case Ntfy, Webhook:
		u, err := url.Parse(ch.Settings["url"])
		if err != nil {
			return ""
		}
		return u.Host + u.Path
	case Discord:
		if n := ch.Settings["channel"]; n != "" {
			return "Webhook to #" + strings.TrimPrefix(n, "#")
		}
		return "Webhook to a channel"
	case Email:
		return "To " + ch.Settings["to"]
	}
	return ""
}

// SendChannel sends a message through a channel.
func SendChannel(ctx context.Context, ch Channel, m Message, abs Abs) error {
	link := ""
	if abs != nil && m.URL != "" {
		link = abs(m.URL)
	}
	switch ch.Kind {
	case Ntfy:
		return sendNtfy(ctx, ch, m, link)
	case Discord:
		return sendDiscord(ctx, ch, m, link)
	case Email:
		return sendEmail(ctx, ch, m, link)
	case Webhook:
		return sendWebhook(ctx, ch, m, link)
	}
	return errors.New("no such channel")
}

func post(ctx context.Context, u string, body []byte, header http.Header) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("User-Agent", "Docklet")
	res, err := HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		msg := strings.TrimSpace(string(b))
		if msg == "" {
			msg = res.Status
		}
		return fmt.Errorf("%s answered %d: %s", req.URL.Host, res.StatusCode, msg)
	}
	return nil
}

// ntfy priorities: 5 urgent, 3 default, 2 low.
var ntfyPriority = map[string]string{Critical: "5", Normal: "3", Digest: "2"}

func sendNtfy(ctx context.Context, ch Channel, m Message, link string) error {
	h := http.Header{}
	h.Set("Title", mime.QEncoding.Encode("utf-8", m.Title))
	h.Set("Priority", ntfyPriority[m.Priority])
	h.Set("Tags", map[string]string{Critical: "rotating_light", Normal: "warning", Digest: "package"}[m.Priority])
	if link != "" {
		h.Set("Click", link)
	}
	if ch.Secret != "" {
		h.Set("Authorization", "Bearer "+ch.Secret)
	}
	body := m.Body
	if body == "" {
		body = m.Title
	}
	return post(ctx, ch.Settings["url"], []byte(body), h)
}

var discordColor = map[string]int{Critical: 0xF0616D, Normal: 0xF5A524, Digest: 0x4C82FB}

func sendDiscord(ctx context.Context, ch Channel, m Message, link string) error {
	embed := map[string]any{"title": m.Title, "description": m.Body, "color": discordColor[m.Priority]}
	if link != "" {
		embed["url"] = link
	}
	b, _ := json.Marshal(map[string]any{"username": "Docklet", "embeds": []any{embed}})
	return post(ctx, ch.Secret, b, http.Header{"Content-Type": {"application/json"}})
}

func sendWebhook(ctx context.Context, ch Channel, m Message, link string) error {
	b, _ := json.Marshal(map[string]any{"title": m.Title, "body": m.Body, "priority": m.Priority, "url": link, "path": m.URL, "at": time.Now().UTC().Format(time.RFC3339)})
	h := http.Header{"Content-Type": {"application/json"}}
	if name := strings.TrimSpace(ch.Settings["header"]); name != "" && ch.Secret != "" {
		h.Set(name, ch.Secret)
	}
	return post(ctx, ch.Settings["url"], b, h)
}

func sendEmail(ctx context.Context, ch Channel, m Message, link string) error {
	host := strings.TrimSpace(ch.Settings["host"])
	port := strings.TrimSpace(ch.Settings["port"])
	from := strings.TrimSpace(ch.Settings["from"])
	var to []string
	for _, t := range strings.Split(ch.Settings["to"], ",") {
		if a, err := mail.ParseAddress(strings.TrimSpace(t)); err == nil {
			to = append(to, a.Address)
		}
	}
	fromAddr, err := mail.ParseAddress(from)
	if err != nil || len(to) == 0 {
		return errors.New("the email settings are incomplete")
	}
	body := m.Body
	if link != "" {
		body += "\r\n\r\n" + link
	}
	var msg bytes.Buffer
	fmt.Fprintf(&msg, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n%s\r\n",
		from, strings.Join(to, ", "), mime.QEncoding.Encode("utf-8", "[Docklet] "+m.Title), time.Now().Format(time.RFC1123Z), strings.ReplaceAll(body, "\n", "\r\n"))

	addr := net.JoinHostPort(host, port)
	d := net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	if port == "465" { // implicit TLS
		conn, err = tls.DialWithDialer(&d, "tcp", addr, &tls.Config{ServerName: host})
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if ok, _ := c.Extension("STARTTLS"); ok && port != "465" {
		if err := c.StartTLS(&tls.Config{ServerName: host}); err != nil {
			return err
		}
	}
	if user := strings.TrimSpace(ch.Settings["user"]); user != "" {
		if err := c.Auth(smtp.PlainAuth("", user, ch.Secret, host)); err != nil {
			return fmt.Errorf("the SMTP server refused the login: %w", err)
		}
	}
	if err := c.Mail(fromAddr.Address); err != nil {
		return err
	}
	for _, t := range to {
		if err := c.Rcpt(t); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg.Bytes()); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
